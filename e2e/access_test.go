//go:build e2e

package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// TestEveryRouteHasAnAccessRule reads the API's route table from the source and
// checks that every route has a line in accessRules, and every line a route.
func TestEveryRouteHasAnAccessRule(t *testing.T) {
	files, _ := filepath.Glob("../backend/internal/httpapi/*.go")
	if len(files) == 0 {
		t.Skip("API source not found next to the e2e folder")
	}
	re := regexp.MustCompile(`HandleFunc\("([A-Z]+ /v1/[^"]*)"`)
	routes := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range re.FindAllStringSubmatch(string(src), -1) {
			routes[m[1]] = true
		}
	}
	var missing, stale []string
	for r := range routes {
		if _, ok := accessRules[r]; !ok {
			missing = append(missing, r)
		}
	}
	for r := range accessRules {
		if !routes[r] {
			stale = append(stale, r)
		}
	}
	sort.Strings(missing)
	sort.Strings(stale)
	if len(missing) > 0 {
		t.Errorf("routes with no access rule in e2e/access_rules_test.go (add who may call them):\n  %s", strings.Join(missing, "\n  "))
	}
	if len(stale) > 0 {
		t.Errorf("access rules for routes that no longer exist:\n  %s", strings.Join(stale, "\n  "))
	}
}

const nopeID = "00000000-0000-4000-8000-00000000e2e0"

// concretePath fills a route pattern with harmless values that match nothing.
func concretePath(p string) string {
	p = strings.ReplaceAll(p, "{key...}", "e2e/nope.jpg")
	p = strings.ReplaceAll(p, "{name}", "E2E-NOPE")
	p = strings.ReplaceAll(p, "{token}", "e2e-nope-token")
	p = regexp.MustCompile(`\{[A-Za-z]+\}`).ReplaceAllString(p, nopeID)
	if strings.HasSuffix(p, "/") {
		p += "units"
	}
	return p
}

// A 403 for these reasons is about the data or a setting, not about the role.
var notARoleRefusal = []string{"is disabled for this tenant", "not available in the demo", "support access is not approved",
	"not your team", "only the office can change", "license company_id mismatch", "insufficient privilege", "demo is not available"}

func refusedForRole(r res) bool {
	if r.Status == 401 {
		return true
	}
	if r.Status != 403 {
		return false
	}
	msg := strings.ToLower(r.errMsg())
	for _, s := range notARoleRefusal {
		if strings.Contains(msg, strings.ToLower(s)) {
			return false
		}
	}
	return true
}

func isPlatformRole(role string) bool {
	return role == SA || role == PA || role == PS || role == PSL
}

type finding struct{ kind, route, who, got string }

// TestAccessRules calls every route as every kind of user and compares who got
// through with accessRules. Company roles are checked in company C, which the
// other tests do not use.
func TestAccessRules(t *testing.T) {
	keys := make([]string, 0, len(accessRules))
	for k := range accessRules {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var found, gaps []finding
	add := func(kind, route, who string, r res) {
		found = append(found, finding{kind, route, who, fmt.Sprintf("%d %s", r.Status, truncate(r.errMsg(), 70))})
	}
	tenantUsers := w.C.Users
	for _, key := range keys {
		rl := accessRules[key]
		method, pattern, _ := strings.Cut(key, " ")
		path := concretePath(pattern)
		body := any(nil)
		if method == "POST" || method == "PUT" || method == "PATCH" {
			body = map[string]any{}
		}
		anon, err := call(method, path, "", body)
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		switch rl.kind {
		case kindPublic:
			// Sign-in steps answer a bad code or passkey with 401; that is the page working.
			if anon.Status == 401 && !strings.HasPrefix(pattern, "/v1/auth/") {
				add("public page refuses visitors", key, "anonymous", anon)
			}
			continue
		case kindAgent:
			if anon.Status != 401 && anon.Status != 400 {
				add("connector route open without a key", key, "anonymous", anon)
			}
			for _, role := range []string{A, R} {
				r := tenantUsers[role].do(t, method, path, body, "X-Company-ID", w.C.CompanyID)
				if r.Status != 401 && r.Status != 403 && r.Status != 400 {
					add("connector route accepts a person's sign-in", key, role, r)
				}
			}
			continue
		}
		if anon.Status != 401 {
			add("open without signing in", key, "anonymous", anon)
		}
		platformRoute := strings.HasPrefix(pattern, "/v1/super-admin") || strings.HasPrefix(pattern, "/v1/platform") || strings.HasPrefix(pattern, "/v1/support")
		for _, role := range rl.who {
			if isPlatformRole(role) {
				platformRoute = true
			}
		}
		tenantRoute := !platformRoute
		for _, role := range rl.who {
			if !isPlatformRole(role) {
				tenantRoute = true
			}
		}
		var who []*user
		if tenantRoute {
			for _, role := range tenantRoles {
				who = append(who, tenantUsers[role])
			}
		}
		if platformRoute {
			for _, role := range []string{SA, PA, PS, PSL} {
				who = append(who, w.Platform[role])
			}
		}
		for _, usr := range who {
			allowed := contains(rl.who, usr.Role)
			if allowed && rl.sideEffects {
				continue
			}
			r := usr.do(t, method, path, body)
			switch {
			case r.Status >= 500:
				add("server error", key, usr.Role, r)
			case allowed && refusedForRole(r):
				add("refused but should be allowed", key, usr.Role, r)
			case !allowed && !refusedForRole(r) && rl.gap != "":
				gaps = append(gaps, finding{"known gap: " + rl.gap, key, usr.Role, fmt.Sprintf("%d", r.Status)})
			case !allowed && !refusedForRole(r):
				add("ALLOWED BUT SHOULD BE REFUSED", key, usr.Role, r)
			}
		}
	}
	if len(gaps) > 0 {
		var g strings.Builder
		fmt.Fprintf(&g, "%d known access gaps (not failing; decide, then tighten the API or the rule):\n", len(gaps))
		for _, f := range gaps {
			fmt.Fprintf(&g, "  %-45s %-14s %s\n", f.route, f.who, f.kind)
		}
		t.Log(g.String())
		writeReport("access-gaps.txt", g.String())
	}
	if len(found) == 0 {
		writeReport("access-report.txt", "no access findings\n")
		return
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].kind != found[j].kind {
			return found[i].kind < found[j].kind
		}
		return found[i].route < found[j].route
	})
	var b strings.Builder
	fmt.Fprintf(&b, "%d access findings (rule: e2e/access_rules_test.go):\n", len(found))
	last := ""
	for _, f := range found {
		if f.kind != last {
			fmt.Fprintf(&b, "\n== %s\n", f.kind)
			last = f.kind
		}
		fmt.Fprintf(&b, "  %-55s %-16s -> %s\n", f.route, f.who, f.got)
	}
	writeReport("access-report.txt", b.String())
	t.Error(b.String())
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

// writeReport saves a report next to the verify logs, for sharing.
func writeReport(name, text string) {
	dir := envOr("E2E_REPORT_DIR", "../.verify")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644)
}

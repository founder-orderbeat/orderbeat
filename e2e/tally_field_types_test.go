//go:build e2e

package e2e

import (
	"fmt"
	"net/url"
	"strings"
	"testing"
)

// TestTallyFieldTypes: Tally's own fields found by the connector are read only,
// and a company's own fields can have a type and be required.
func TestTallyFieldTypes(t *testing.T) {
	tn := w.A
	admin := tn.admin()
	key := agentKey(t, tn)
	agent := func(method, path string, body any) res {
		t.Helper()
		r, err := call(method, path, key, body, "X-Company-ID", tn.CompanyID)
		if err != nil || r.Status != 200 {
			t.Fatalf("%s %s: %v %s", method, path, err, r)
		}
		return r
	}
	ok(t, admin, "POST", "/v1/tally/fields/discover", map[string]any{})
	cfg := agent("GET", "/v1/sync/agent/config?reads=2&company_id="+tn.CompanyID, nil).m(t)
	token := str(cfg["tally_fields"].(map[string]any), "discover")
	agent("POST", "/v1/sync/agent/fields", map[string]any{"company_id": tn.CompanyID, "discover": token, "found": []map[string]any{
		{"entity": "CUSTOMER", "name": "LEDGERFAX", "standard": true, "samples": []string{"080-1234"}},
		{"entity": "ITEM", "name": "DESCRIPTION", "standard": true, "samples": []string{"Assam"}}, // listed already
		{"entity": "ORDER", "name": "BASICSHIPDOCUMENTNO", "standard": true},
	}})
	var page struct {
		Fields []map[string]any `json:"fields"`
	}
	ok(t, admin, "GET", "/v1/tally/fields", nil).decode(t, &page)
	fax := findBy(page.Fields, "tally_name", "LEDGERFAX")
	if fax == nil || fax["native"] != true || fmt.Sprint(fax["modes"]) != "[OFF FROM_TALLY]" || findBy(page.Fields, "tally_name", "DESCRIPTION") != nil {
		t.Fatalf("Tally's own fields: %v", page.Fields)
	}
	t.Cleanup(func() { ok(t, admin, "PUT", "/v1/tally/fields/"+str(fax, "id"), map[string]any{"mode": "OFF"}) })
	admin.must(t, []int{400}, "PUT", "/v1/tally/fields/"+str(fax, "id"), map[string]any{"mode": "BOTH"})
	ok(t, admin, "PUT", "/v1/tally/fields/"+str(fax, "id"), map[string]any{"mode": "FROM_TALLY"})
	read := false
	for _, f := range listOf(agent("GET", "/v1/sync/agent/config?company_id="+tn.CompanyID, nil).m(t)["tally_fields"].(map[string]any)["fields"]) {
		read = read || (str(f, "fetch") == "LEDGERFAX" && f["custom"] == false)
	}
	if !read {
		t.Error("the connector is not told to read the fax number as one of Tally's own fields")
	}

	// A company's own field, as a required list.
	name := "Visit Day " + strings.ReplaceAll(w.Run, "-", "")
	ok(t, admin, "POST", "/v1/tally/fields", map[string]any{"entity": "CUSTOMER", "tally_name": name})
	ok(t, admin, "GET", "/v1/tally/fields", nil).decode(t, &page)
	id := str(findBy(page.Fields, "tally_name", name), "id")
	t.Cleanup(func() {
		ok(t, admin, "PUT", "/v1/tally/fields/"+id, map[string]any{"mode": "OFF", "required": false, "kind": "TEXT"})
	})
	field := "/v1/tally/fields/" + id
	ok(t, admin, "PUT", field, map[string]any{"mode": "FROM_TALLY"})
	admin.must(t, []int{400}, "PUT", field, map[string]any{"kind": "LIST"})
	admin.must(t, []int{400}, "PUT", field, map[string]any{"kind": "COLOUR"})
	ok(t, admin, "PUT", field, map[string]any{"kind": "LIST", "options": []string{"Mon", " Tue ", "Mon", ""}, "required": true})
	admin.must(t, []int{400}, "PUT", field, map[string]any{"target": "email"}) // email has its own rules

	shop := "E2E Typed " + w.Run
	party := str(ok(t, admin, "POST", "/v1/parties", map[string]any{"name": shop, "city_name": "Pune", "area_name": "Camp", "state_code": "29"}).m(t), "id")
	shown := findBy(listOf(findBy(items(t, ok(t, admin, "GET", "/v1/parties?q="+url.QueryEscape(shop), nil)), "name", shop)["extra_fields"]), "id", id)
	if str(shown, "kind") != "LIST" || shown["required"] != true || fmt.Sprint(shown["options"]) != "[Mon Tue]" {
		t.Errorf("shown as %v", shown)
	}
	edit := func(want int, v string) {
		t.Helper()
		admin.must(t, []int{want}, "PATCH", "/v1/parties/"+party, map[string]any{"extra_fields": map[string]string{id: v}})
	}
	edit(400, "Wed")
	edit(400, "")
	edit(200, "Tue")
	ok(t, admin, "PUT", field, map[string]any{"kind": "NUMBER", "required": false})
	edit(400, "ten")
	edit(200, "")
}

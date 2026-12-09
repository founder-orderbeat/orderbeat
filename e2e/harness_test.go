//go:build e2e

package e2e

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

var (
	apiURL  = strings.TrimRight(envOr("E2E_API_URL", "http://127.0.0.1:18080"), "/")
	devOTP  = envOr("E2E_OTP", "849201")
	httpCli = &http.Client{Timeout: 60 * time.Second}
)

func envOr(k, d string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return d
}

// res is one HTTP answer.
type res struct {
	Method, Path string
	Status       int
	Body         []byte
}

func (r res) String() string {
	b := string(r.Body)
	if len(b) > 400 {
		b = b[:400] + "…"
	}
	return fmt.Sprintf("%s %s -> %d %s", r.Method, r.Path, r.Status, strings.TrimSpace(b))
}

// decode parses the JSON body into v.
func (r res) decode(t testing.TB, v any) {
	t.Helper()
	if err := json.Unmarshal(r.Body, v); err != nil {
		t.Fatalf("decode %s: %v", r, err)
	}
}

// m parses the JSON body as an object.
func (r res) m(t testing.TB) map[string]any {
	t.Helper()
	out := map[string]any{}
	r.decode(t, &out)
	return out
}

// errMsg is the "error" text of an error answer.
func (r res) errMsg() string {
	var e struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(r.Body, &e)
	if e.Error != "" {
		return e.Error
	}
	return e.Message
}

// call sends one request. body may be nil, a string (sent as is) or a value (sent as JSON).
func call(method, path, token string, body any, headers ...string) (res, error) {
	var rd io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(b)
	case []byte:
		rd = bytes.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			return res{}, err
		}
		rd = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, apiURL+path, rd)
	if err != nil {
		return res{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	resp, err := httpCli.Do(req)
	if err != nil {
		return res{}, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return res{Method: method, Path: path, Status: resp.StatusCode, Body: raw}, nil
}

// user is a signed-in person.
type user struct {
	Name, Role, Phone, Workspace string
	ID, CompanyID, Token         string
	Refresh                      string
}

func (u *user) do(t testing.TB, method, path string, body any, headers ...string) res {
	t.Helper()
	r, err := call(method, path, u.Token, body, headers...)
	if err != nil {
		t.Fatalf("%s %s as %s: %v", method, path, u.Role, err)
	}
	return r
}

// must sends a request and fails the test unless the status is one of want.
func (u *user) must(t testing.TB, want []int, method, path string, body any, headers ...string) res {
	t.Helper()
	r := u.do(t, method, path, body, headers...)
	for _, w := range want {
		if r.Status == w {
			return r
		}
	}
	t.Fatalf("as %s (%s): want %v, got %s", u.Name, u.Role, want, r)
	return r
}

func ok(t testing.TB, u *user, method, path string, body any) res {
	t.Helper()
	return u.must(t, []int{200, 201}, method, path, body)
}

// signIn requests a code and verifies it with the dev code (API in dev/test mode).
func signIn(workspace, phone string) (*user, error) {
	r, err := call("POST", "/v1/auth/otp/request", "", map[string]string{"phone_e164": phone})
	if err != nil {
		return nil, err
	}
	if r.Status != 200 {
		return nil, fmt.Errorf("otp request: %s", r)
	}
	r, err = call("POST", "/v1/auth/otp/verify", "", map[string]string{
		"workspace_code": workspace, "phone_e164": phone, "otp_code": devOTP,
		"device_fingerprint": "e2e-" + workspace + "-" + phone, "device_label": "E2E test",
	})
	if err != nil {
		return nil, err
	}
	if r.Status != 200 {
		return nil, fmt.Errorf("otp verify %s/%s: %s", workspace, phone, r)
	}
	var out struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		UserID       string `json:"user_id"`
		CompanyID    string `json:"company_id"`
		FullName     string `json:"full_name"`
		Role         string `json:"role"`
	}
	if err := json.Unmarshal(r.Body, &out); err != nil {
		return nil, err
	}
	return &user{Name: out.FullName, Role: out.Role, Phone: phone, Workspace: workspace,
		ID: out.UserID, CompanyID: out.CompanyID, Token: out.AccessToken, Refresh: out.RefreshToken}, nil
}

func waitForAPI() error {
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		if r, err := call("GET", "/readyz", "", nil); err == nil && r.Status == 200 {
			return nil
		}
		time.Sleep(time.Second)
	}
	return fmt.Errorf("API at %s not ready after 90s (set E2E_API_URL, or run ./scripts/e2e.sh)", apiURL)
}

// str reads a string field from a decoded object.
func str(m map[string]any, k string) string {
	if v, ok := m[k]; ok && v != nil {
		return fmt.Sprint(v)
	}
	return ""
}

func num(m map[string]any, k string) float64 {
	if v, ok := m[k].(float64); ok {
		return v
	}
	return 0
}

// items reads the "items" array of a list answer.
func items(t testing.TB, r res) []map[string]any {
	t.Helper()
	var out struct {
		Items []map[string]any `json:"items"`
	}
	r.decode(t, &out)
	return out.Items
}

func findBy(list []map[string]any, key, val string) map[string]any {
	for _, it := range list {
		if str(it, key) == val {
			return it
		}
	}
	return nil
}

// eventually retries check until it returns "" or the timeout passes.
func eventually(t testing.TB, timeout time.Duration, what string, check func() string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	last := ""
	for time.Now().Before(deadline) {
		if last = check(); last == "" {
			return
		}
		time.Sleep(time.Second)
	}
	t.Fatalf("%s: still not true after %s: %s", what, timeout, last)
}

func jsonUnmarshal(b []byte, v any) error { return json.Unmarshal(b, v) }

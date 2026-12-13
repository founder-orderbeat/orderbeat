package httpapi

import (
	"strings"
	"testing"
)

func TestWrongTallyCompany(t *testing.T) {
	const ts = "af7b5528-176d-427e-810a-d8c8fb904578"
	if r := wrongTallyCompany("", "METRO1", "any", "Saleson"); r != "" {
		t.Errorf("not linked yet must accept any company: %q", r)
	}
	if r := wrongTallyCompany(ts, "Test-Sync", strings.ToUpper(ts), "Test-Sync"); r != "" {
		t.Errorf("the linked company must sync: %q", r)
	}
	r := wrongTallyCompany(ts, "Test-Sync", "d0324796-4540-4894-b6d7-b7a994676736", "Saleson & Tally_integration")
	if !strings.Contains(r, `"Test-Sync"`) || !strings.Contains(r, "Saleson") {
		t.Errorf("another company must be refused, naming both: %q", r)
	}
	if r := wrongTallyCompany(ts, "Test-Sync", "", ""); r == "" {
		t.Error("a company that does not say which it is must be refused")
	}
}

package httpapi

import (
	"reflect"
	"testing"
	"time"
)

// Ledger groups as Test-Sync's TallyPrime reports them (a part).
var testSyncGroups = []tallyListItem{
	{Name: "Current Assets", Parent: ""},
	{Name: "Sundry Debtors", Parent: "Current Assets"},
	{Name: "Retail Customers", Parent: "Sundry Debtors"},
	{Name: "Bank Accounts", Parent: "Current Assets"},
	{Name: "Sales Accounts", Parent: ""},
}

func TestExpandSelection(t *testing.T) {
	got := expandSelection([]string{"Sundry Debtors"}, testSyncGroups)
	if want := []string{"Sundry Debtors", "Retail Customers"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Sundry Debtors: %v, want %v", got, want)
	}
	got = expandSelection([]string{"current assets", "Retail Customers", "Gone Group"}, testSyncGroups)
	if want := []string{"current assets", "Sundry Debtors", "Retail Customers", "Bank Accounts", "Gone Group"}; !reflect.DeepEqual(got, want) {
		t.Errorf("nested, repeated and unknown: %v, want %v", got, want)
	}
	if got := expandSelection(nil, testSyncGroups); len(got) != 0 {
		t.Errorf("nothing selected must stay nothing (all): %v", got)
	}
	// A loop in the parents (bad data) must not hang.
	loop := []tallyListItem{{Name: "A", Parent: "B"}, {Name: "B", Parent: "A"}}
	if got := expandSelection([]string{"A"}, loop); len(got) != 2 {
		t.Errorf("loop: %v", got)
	}
}

func TestTreeOrder(t *testing.T) {
	got := treeOrder(testSyncGroups)
	names := []string{}
	depths := []int{}
	for _, it := range got {
		names = append(names, it.Name)
		depths = append(depths, it.Depth)
	}
	if want := []string{"Current Assets", "Bank Accounts", "Sundry Debtors", "Retail Customers", "Sales Accounts"}; !reflect.DeepEqual(names, want) {
		t.Errorf("order %v, want %v", names, want)
	}
	if want := []int{0, 1, 1, 2, 0}; !reflect.DeepEqual(depths, want) {
		t.Errorf("depths %v, want %v", depths, want)
	}
}

func TestCleanTallyName(t *testing.T) {
	for in, want := range map[string]string{"\x04 Primary": "Primary", "&#4; Primary": "Primary", " Retail Customers ": "Retail Customers"} {
		if got := cleanTallyName(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestTallyReadPeriod(t *testing.T) {
	ist := time.FixedZone("IST", 5*3600+1800)
	for now, want := range map[time.Time][2]string{
		time.Date(2026, 12, 13, 10, 0, 0, 0, ist):     {"1-Apr-2025", "13-Dec-2026"},
		time.Date(2027, 2, 10, 10, 0, 0, 0, ist):      {"1-Apr-2025", "10-Feb-2027"},
		time.Date(2026, 4, 1, 0, 30, 0, 0, ist):       {"1-Apr-2025", "1-Apr-2026"},
		time.Date(2026, 3, 31, 20, 0, 0, 0, time.UTC): {"1-Apr-2025", "1-Apr-2026"}, // already 1 April in India
	} {
		if f, to := tallyReadPeriod(now); f != want[0] || to != want[1] {
			t.Errorf("%v: %s..%s, want %v", now, f, to, want)
		}
	}
}

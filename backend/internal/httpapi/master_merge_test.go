package httpapi

import (
	"reflect"
	"testing"
)

func TestMergeMasterFields(t *testing.T) {
	base := map[string]string{"name": "Sharma Stores", "phone": "1", "credit_limit": "50000.00", "gstin": "", "ledger_group": "Sundry Debtors"}
	app := map[string]string{"name": "Sharma Stores", "phone": "2", "credit_limit": "60000.00", "gstin": "", "ledger_group": "Sundry Debtors"}
	appChanged := map[string]bool{"phone": true, "credit_limit": true}

	// Tally renamed the shop, changed phone and credit limit too.
	tally := map[string]string{"name": "Sharma General Stores", "phone": "3", "credit_limit": "70000.00", "gstin": ""}
	res := mergeMasterFields(partySyncFields, base, app, tally, appChanged, false)
	if res.Values["name"] != "Sharma General Stores" {
		t.Errorf("Tally-only change should be taken, got %q", res.Values["name"])
	}
	if res.Values["phone"] != "2" {
		t.Errorf("everyday field changed on both sides keeps the OrderBeat edit, got %q", res.Values["phone"])
	}
	if !reflect.DeepEqual(res.Conflicts, []string{"credit_limit"}) || res.Values["credit_limit"] != "60000.00" {
		t.Errorf("money field changed on both sides must go to review: %+v", res)
	}
	if res.Values["ledger_group"] != "Sundry Debtors" {
		t.Error("fields Tally did not send stay as they are")
	}

	strict := mergeMasterFields(partySyncFields, base, app, tally, appChanged, true)
	if len(strict.Conflicts) != 2 {
		t.Errorf("strict policy sends every two-sided change to review: %v", strict.Conflicts)
	}

	// Tally unchanged: OrderBeat edits stand and nothing conflicts.
	same := mergeMasterFields(partySyncFields, base, app, map[string]string{"phone": "1", "credit_limit": "50000.00"}, appChanged, false)
	if len(same.Conflicts) != 0 || same.Values["phone"] != "2" {
		t.Errorf("unchanged Tally must not override: %+v", same)
	}
	// Both sides made the same change: no conflict.
	agree := mergeMasterFields(partySyncFields, base, app, map[string]string{"credit_limit": "60000.00"}, appChanged, false)
	if len(agree.Conflicts) != 0 {
		t.Errorf("identical change is not a conflict: %+v", agree)
	}
}

func TestNormField(t *testing.T) {
	if normField(partySyncFields[4], "50000") != "50000.00" || normField(partySyncFields[4], 12.5) != "12.50" {
		t.Fatal("numeric normalisation")
	}
	if normField(partySyncFields[0], "  A ") != "A" {
		t.Fatal("text normalisation")
	}
}

package httpapi

import "testing"

func TestStateCodeFor(t *testing.T) {
	for _, c := range []struct{ name, gstin, want string }{
		{"Maharashtra", "", "27"}, {" tamil nadu ", "", "33"}, {"Jammu and Kashmir", "", "01"},
		{"", "29ABCDE1234F1Z5", "29"}, {"Maharashtra", "29ABCDE1234F1Z5", "27"}, {"", "", ""}, {"Nowhere", "XX", ""},
	} {
		if got := stateCodeFor(c.name, c.gstin); got != c.want {
			t.Errorf("stateCodeFor(%q, %q) = %q, want %q", c.name, c.gstin, got, c.want)
		}
	}
}

func TestMayBill(t *testing.T) {
	here, _ := findInvoicePlace("ORDERBEAT")
	tally, _ := findInvoicePlace("TALLY")
	for _, c := range []struct {
		inv  invoicing
		role string
		want bool
	}{
		{invoicing{Place: tally, Direct: true}, RoleAdmin, false},
		{invoicing{Place: here}, RoleAccountant, true},
		{invoicing{Place: here}, RoleFieldRep, false},
		{invoicing{Place: here, Direct: true}, RoleFieldRep, true},
		{invoicing{Place: here, Direct: true}, RoleDeliveryExec, false},
	} {
		if got := c.inv.mayBill(c.role); got != c.want {
			t.Errorf("mayBill(%s) with %+v = %v", c.role, c.inv, got)
		}
	}
}

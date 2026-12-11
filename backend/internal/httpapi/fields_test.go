package httpapi

import "testing"

func TestFieldChecks(t *testing.T) {
	for _, c := range []struct {
		fn   func(string) (string, error)
		in   string
		want string
		ok   bool
	}{
		{cleanPincode, "411 038", "411038", true},
		{cleanPincode, "", "", true},
		{cleanPincode, "011038", "", false},
		{cleanPincode, "41103", "", false},
		{cleanPAN, "abcde1234f", "ABCDE1234F", true},
		{cleanPAN, "ABCD1234F", "", false},
		{cleanEmail, " Shop@Example.IN ", "shop@example.in", true},
		{cleanEmail, "shop@", "", false},
		{cleanBarcode, "8901234567890", "8901234567890", true},
		{cleanBarcode, "12AB", "", false},
	} {
		got, err := c.fn(c.in)
		if (err == nil) != c.ok || (c.ok && got != c.want) {
			t.Errorf("%q: got %q, %v; want %q ok=%v", c.in, got, err, c.want, c.ok)
		}
	}
	if v, err := cleanGSTIN("27abcde1234f1z5", "27"); err != nil || v != "27ABCDE1234F1Z5" {
		t.Errorf("valid GSTIN refused: %v %v", v, err)
	}
	if _, err := cleanGSTIN("27ABCDE1234F1Z5", "29"); err == nil {
		t.Error("GSTIN from another state accepted")
	}
	if _, err := cleanGSTIN("27ABCDE1234", "27"); err == nil {
		t.Error("short GSTIN accepted")
	}
	if _, err := cleanDate("delivery date", "12/12/2026"); err == nil {
		t.Error("non-ISO date accepted")
	}
	n := voucherNarration("PO-88", "2026-12-12", "Back entrance", "", "", "", "")
	if n != "PO PO-88 · Deliver by 12 Dec 2026 · Back entrance" {
		t.Errorf("order narration: %q", n)
	}
	n = voucherNarration("", "", "", "004512", "2026-12-15", "HDFC Bank", "")
	if n != "Cheque 004512 dated 15 Dec 2026, HDFC Bank" {
		t.Errorf("cheque narration: %q", n)
	}
	if v, err := cleanRegType("", "27ABCDE1234F1Z5"); err != nil || v != "REGULAR" {
		t.Errorf("default reg type with GSTIN: %v %v", v, err)
	}
	if _, err := cleanRegType("composition", ""); err == nil {
		t.Error("composition without GSTIN accepted")
	}
	if v, _ := cleanRegType("", ""); v != "UNREGISTERED" {
		t.Error("default reg type without GSTIN")
	}
	if _, err := cleanHSN("09021"); err == nil {
		t.Error("5-digit HSN accepted")
	}
	if v, err := cleanHSN("0902 10"); err != nil || v != "090210" {
		t.Errorf("6-digit HSN: %v %v", v, err)
	}
	if checkGSTRate(0) != nil || checkGSTRate(41) == nil {
		t.Error("GST rate range")
	}
	if clip("  abcdef ", 3) != "abc" {
		t.Error("clip")
	}
}

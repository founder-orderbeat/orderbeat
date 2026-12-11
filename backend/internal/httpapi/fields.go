package httpapi

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Checks for the fields people type on customers, items, orders and payments.
// Each returns the cleaned value, or an error that names the field in words a
// person can act on. Empty input is always allowed: the fields are optional.

var (
	rePincode = regexp.MustCompile(`^[1-9][0-9]{5}$`)
	rePAN     = regexp.MustCompile(`^[A-Z]{5}[0-9]{4}[A-Z]$`)
	reGSTIN   = regexp.MustCompile(`^[0-9]{2}[A-Z]{5}[0-9]{4}[A-Z][1-9A-Z]Z[0-9A-Z]$`)
	reEmail   = regexp.MustCompile(`^[^\s@]+@[^\s@]+\.[^\s@]{2,}$`)
	reBarcode = regexp.MustCompile(`^[0-9]{8,14}$`)
)

// inputError is a mistake in what the person typed: the handler answers 400
// with its message as is.
type inputError struct{ msg string }

func (e inputError) Error() string { return e.msg }

// cleanPartyChanges checks and tidies the customer fields in a PATCH body.
// The GSTIN's state is checked later, against the state the customer ends up with.
func cleanPartyChanges(c map[string]string) error {
	type cleaner func(string) (string, error)
	gstinShape := func(v string) (string, error) { return cleanGSTIN(v, "") }
	for name, fn := range map[string]cleaner{"pincode": cleanPincode, "email": cleanEmail, "pan": cleanPAN, "gstin": gstinShape} {
		if v, ok := c[name]; ok {
			cv, err := fn(v)
			if err != nil {
				return inputError{err.Error()}
			}
			c[name] = cv
		}
	}
	for name, n := range map[string]int{"address_line1": 120, "address_line2": 120, "contact_person": 80, "name": 120} {
		if v, ok := c[name]; ok {
			c[name] = clip(v, n)
		}
	}
	if v, ok := c["gst_registration_type"]; ok {
		c["gst_registration_type"] = strings.ToUpper(strings.TrimSpace(v))
	}
	return nil
}

// itemExtras are the OrderBeat-only item fields (027): never sent to Tally.
type itemExtras struct {
	MRP          *float64 `json:"mrp"`
	CostRate     *float64 `json:"cost_rate"`
	Barcode      *string  `json:"barcode"`
	Brand        *string  `json:"brand"`
	ReorderLevel *float64 `json:"reorder_level"`
}

func (x *itemExtras) clean() error {
	for name, v := range map[string]*float64{"MRP": x.MRP, "cost price": x.CostRate, "reorder level": x.ReorderLevel} {
		if v != nil && (*v < 0 || *v > 1e9) {
			return inputError{name + " cannot be negative"}
		}
	}
	if x.Barcode != nil {
		b, err := cleanBarcode(*x.Barcode)
		if err != nil {
			return inputError{err.Error()}
		}
		x.Barcode = &b
	}
	if x.Brand != nil {
		b := clip(*x.Brand, 60)
		x.Brand = &b
	}
	return nil
}

// cleanItemChanges checks HSN and GST rate in an item PATCH body.
func cleanItemChanges(c map[string]string) error {
	if v, ok := c["hsn_code"]; ok {
		h, err := cleanHSN(v)
		if err != nil {
			return inputError{err.Error()}
		}
		c["hsn_code"] = h
	}
	if v, ok := c["gst_rate"]; ok {
		var r float64
		if _, err := fmt.Sscan(v, &r); err != nil {
			return inputError{"GST rate must be a number"}
		}
		if err := checkGSTRate(r); err != nil {
			return inputError{err.Error()}
		}
	}
	return nil
}

func cleanPincode(v string) (string, error) {
	v = strings.ReplaceAll(strings.TrimSpace(v), " ", "")
	if v == "" || rePincode.MatchString(v) {
		return v, nil
	}
	return "", fmt.Errorf("PIN code must be 6 digits")
}

func cleanPAN(v string) (string, error) {
	v = strings.ToUpper(strings.TrimSpace(v))
	if v == "" || rePAN.MatchString(v) {
		return v, nil
	}
	return "", fmt.Errorf("PAN must look like ABCDE1234F")
}

// cleanGSTIN checks the shape of a GSTIN and that it belongs to the customer's
// state (its first two digits are the GST state code).
func cleanGSTIN(v, stateCode string) (string, error) {
	v = strings.ToUpper(strings.TrimSpace(v))
	if v == "" {
		return "", nil
	}
	if !reGSTIN.MatchString(v) {
		return "", fmt.Errorf("GSTIN must be 15 characters, like 27ABCDE1234F1Z5")
	}
	if stateCode != "" && v[:2] != stateCode {
		return "", fmt.Errorf("GSTIN starts with %s but the customer's state code is %s", v[:2], stateCode)
	}
	return v, nil
}

// cleanRegType returns REGULAR, COMPOSITION or UNREGISTERED, defaulting from the GSTIN.
func cleanRegType(v, gstin string) (string, error) {
	v = strings.ToUpper(strings.TrimSpace(v))
	switch {
	case v == "" && gstin != "":
		return "REGULAR", nil
	case v == "":
		return "UNREGISTERED", nil
	case v == "REGULAR" || v == "COMPOSITION":
		if gstin == "" {
			return "", fmt.Errorf("a %s dealer needs a GSTIN", strings.ToLower(v))
		}
		return v, nil
	case v == "UNREGISTERED":
		if gstin != "" {
			return "", fmt.Errorf("a customer with a GSTIN is registered: choose regular or composition")
		}
		return v, nil
	}
	return "", fmt.Errorf("GST registration must be regular, composition or unregistered")
}

// cleanHSN accepts a 4, 6 or 8 digit HSN (or 6 digit SAC) code.
func cleanHSN(v string) (string, error) {
	v = strings.ReplaceAll(strings.TrimSpace(v), " ", "")
	if v == "" {
		return "", nil
	}
	if ok, _ := regexp.MatchString(`^([0-9]{4}|[0-9]{6}|[0-9]{8})$`, v); !ok {
		return "", fmt.Errorf("HSN code must be 4, 6 or 8 digits")
	}
	return v, nil
}

func checkGSTRate(r float64) error {
	if r < 0 || r > 40 {
		return fmt.Errorf("GST rate must be between 0 and 40%%")
	}
	return nil
}

func cleanEmail(v string) (string, error) {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "" || reEmail.MatchString(v) {
		return v, nil
	}
	return "", fmt.Errorf("email address is not valid")
}

func cleanBarcode(v string) (string, error) {
	v = strings.ReplaceAll(strings.TrimSpace(v), " ", "")
	if v == "" || reBarcode.MatchString(v) {
		return v, nil
	}
	return "", fmt.Errorf("barcode must be 8 to 14 digits")
}

// cleanDate accepts YYYY-MM-DD; "" stays "".
func cleanDate(field, v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", nil
	}
	if _, err := time.Parse("2006-01-02", v); err != nil {
		return "", fmt.Errorf("%s must be a date (YYYY-MM-DD)", field)
	}
	return v, nil
}

// clip trims text and cuts it to n characters so a pasted essay cannot fill a column.
func clip(v string, n int) string {
	v = strings.TrimSpace(v)
	if r := []rune(v); len(r) > n {
		return string(r[:n])
	}
	return v
}

// voucherNarration is the note sent to Tally with an order or payment, so the
// details people typed in OrderBeat show on the voucher there too.
func voucherNarration(customerPO, deliveryDate, deliveryNote, instrumentNo, instrumentDate, bank, paymentRef string) string {
	var parts []string
	if customerPO != "" {
		parts = append(parts, "PO "+customerPO)
	}
	if deliveryDate != "" {
		if t, err := time.Parse("2006-01-02", deliveryDate); err == nil {
			parts = append(parts, "Deliver by "+t.Format("2 Jan 2006"))
		}
	}
	if deliveryNote != "" {
		parts = append(parts, deliveryNote)
	}
	if instrumentNo != "" {
		s := "Cheque " + instrumentNo
		if instrumentDate != "" {
			if t, err := time.Parse("2006-01-02", instrumentDate); err == nil {
				s += " dated " + t.Format("2 Jan 2006")
			}
		}
		if bank != "" {
			s += ", " + bank
		}
		parts = append(parts, s)
	}
	if paymentRef != "" {
		parts = append(parts, "Ref "+paymentRef)
	}
	return strings.Join(parts, " · ")
}

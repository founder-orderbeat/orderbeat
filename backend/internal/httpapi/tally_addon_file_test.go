package httpapi

import (
	"strings"
	"testing"
)

func TestAddonFieldsFile(t *testing.T) {
	if addonFieldsFile([]tallyField{{ID: "x", Entity: "ITEM", Tally: "Rack", Mode: modeOff, Custom: true}}) != "" {
		t.Error("a field that is off needs no file")
	}
	f := addonFieldsFile([]tallyField{
		{ID: "id-1", Entity: "ITEM", Tally: "Printed Price", Mode: modeFrom, Custom: true},
		{ID: "id-2", Entity: "CUSTOMER", Tally: "Beat", Mode: modeFrom, Custom: true},
		{ID: "id-3", Entity: "CUSTOMER", Tally: `x" : Quit`, Mode: modeFrom, Custom: true}})
	for _, want := range []string{"Add : Fields : At End : OBIX 1, OBIX 2\n", `If ##OBInKind = "STOCK_ITEM" Then $$String:$PrintedPrice:StockItem:##OBInName`, `JSONTag : "c_id-2"`} {
		if !strings.Contains(f, want) {
			t.Errorf("missing %s in\n%s", want, f)
		}
	}
	if strings.Contains(f, "Quit") {
		t.Error("a name that is not a field name was written into the file")
	}
}

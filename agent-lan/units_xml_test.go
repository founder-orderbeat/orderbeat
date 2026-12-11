package main

import (
	"strings"
	"testing"
)

func TestTallyNumber(t *testing.T) {
	cases := map[string]float64{" 12": 12, "12 Pcs": 12, "1,000": 1000, "": 0, "Nos": 0, " 2.5 Box": 2.5}
	for in, want := range cases {
		if got := TallyNumber(in); got != want {
			t.Errorf("TallyNumber(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestLineTallyQtyUsesServerText(t *testing.T) {
	a, b, r := lineTallyQty(OutboxLine{TallyQty: "2.5 Case", TallyBilled: "2.25 Case", TallyRate: 1416, TallyRateUnit: "Case"})
	if a != "2.5 Case" || b != "2.25 Case" || r != "1416.00/Case" {
		t.Fatalf("got %q %q %q", a, b, r)
	}
	_, _, r = lineTallyQty(OutboxLine{TallyBilled: "18 Pcs", TallyRate: 118.3333, TallyRateUnit: "Pcs"})
	if r != "118.3333/Pcs" {
		t.Fatalf("rate %q", r)
	}
}

func TestLineTallyQtyLegacyBoxes(t *testing.T) {
	a, b, r := lineTallyQty(OutboxLine{Boxes: 10, FreeBoxes: 1, UnitRate: 1000})
	if a != "11 Box" || b != "10 Box" || r != "1000.00/Box" {
		t.Fatalf("got %q %q %q", a, b, r)
	}
}

func TestUnitExportParse(t *testing.T) {
	raw := `<ENVELOPE><BODY><DATA><COLLECTION>
<UNIT NAME="Case of 12 Box"><NAME>Case of 12 Box</NAME><ISSIMPLEUNIT>No</ISSIMPLEUNIT><BASEUNITS>Case</BASEUNITS><ADDITIONALUNITS>Box</ADDITIONALUNITS><CONVERSION> 12</CONVERSION></UNIT>
<UNIT NAME="Pcs"><NAME>Pcs</NAME><ISSIMPLEUNIT>Yes</ISSIMPLEUNIT></UNIT>
</COLLECTION></DATA></BODY></ENVELOPE>`
	us, err := ParseTallyUnitExportResponse([]byte(raw))
	if err != nil || len(us) != 2 {
		t.Fatalf("parse: %v %d", err, len(us))
	}
	if TallyYes(us[0].IsSimpleUnit) || TallyNumber(us[0].Conversion) != 12 || us[0].AdditionalUnits != "Box" {
		t.Fatalf("bad compound unit %+v", us[0])
	}
	if !strings.Contains(BuildExportStockItemDeltaXML(0, "X", ""), "DENOMINATOR") {
		t.Fatal("item export must fetch unit fields")
	}
}

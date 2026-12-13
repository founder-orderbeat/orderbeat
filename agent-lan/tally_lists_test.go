package main

import (
	"reflect"
	"testing"
)

// As TallyPrime answers (Test-Sync, trimmed).
const tallyGroupsXML = `<ENVELOPE><HEADER><VERSION>1</VERSION><STATUS>1</STATUS></HEADER><BODY><DESC></DESC><DATA><COLLECTION>
<GROUP NAME="Current Assets" RESERVEDNAME=""><PARENT TYPE="String">&#4; Primary</PARENT></GROUP>
<GROUP NAME="Duties &amp; Taxes" RESERVEDNAME=""><PARENT TYPE="String">Current Liabilities</PARENT></GROUP>
<GROUP NAME="Retail Customers" RESERVEDNAME=""><PARENT TYPE="String">Sundry Debtors</PARENT></GROUP>
</COLLECTION></DATA></BODY></ENVELOPE>`

func TestParseTallyList(t *testing.T) {
	got, err := parseTallyList([]byte(tallyGroupsXML), "GROUP")
	want := []tallyListItem{{"Current Assets", ""}, {"Duties & Taxes", "Current Liabilities"}, {"Retail Customers", "Sundry Debtors"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%v %v", got, err)
	}
	if got, _ := parseTallyList([]byte(tallyGroupsXML), "GODOWN"); len(got) != 0 {
		t.Errorf("other kinds must not be read as godowns: %v", got)
	}
}

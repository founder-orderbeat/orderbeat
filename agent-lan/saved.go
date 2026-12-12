package main

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"strings"
)

// savedVoucher asks Tally for the voucher it has just saved, by the master id
// its answer gave: Tally's own id, which its later exports carry, and the
// number it saved it under, which may not be OrderBeat's.
func savedVoucher(cfg Config, masterID int64) (guid, number string) {
	if masterID <= 0 {
		return "", ""
	}
	raw, err := queryTallyXML(cfg, buildSavedVoucherXML(cfg.CompanyName, masterID))
	if err != nil || CheckTallyExportError(raw) != "" {
		return "", ""
	}
	return parseSavedVoucher(raw)
}

func buildSavedVoucherXML(companyName string, masterID int64) string {
	return fmt.Sprintf(`<ENVELOPE>
  <HEADER><VERSION>1</VERSION><TALLYREQUEST>Export</TALLYREQUEST><TYPE>Collection</TYPE><ID>OrderBeatSaved</ID></HEADER>
  <BODY>
    <DESC>
      <STATICVARIABLES><SVCURRENTCOMPANY>%s</SVCURRENTCOMPANY><SVEXPORTFORMAT>$$SysName:XML</SVEXPORTFORMAT></STATICVARIABLES>
      <TDL><TDLMESSAGE><COLLECTION NAME="OrderBeatSaved"><TYPE>Voucher</TYPE><FETCH>GUID,VOUCHERNUMBER</FETCH><FILTER>OBSaved</FILTER></COLLECTION><SYSTEM TYPE="Formula" NAME="OBSaved">$MasterID = %d</SYSTEM></TDLMESSAGE></TDL>
    </DESC>
  </BODY>
</ENVELOPE>`, esc(companyName), masterID)
}

func parseSavedVoucher(raw []byte) (guid, number string) {
	var env struct {
		Vouchers []struct {
			GUID   string `xml:"GUID"`
			Number string `xml:"VOUCHERNUMBER"`
		} `xml:"BODY>DATA>COLLECTION>VOUCHER"`
	}
	if xml.Unmarshal(bytes.TrimSpace(cleanTallyXML(raw)), &env) != nil || len(env.Vouchers) != 1 {
		return "", ""
	}
	return strings.TrimSpace(env.Vouchers[0].GUID), strings.TrimSpace(env.Vouchers[0].Number)
}

package httpapi

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/orderbeat/backend-api/backend/internal/auth"
)

// The Tally add-on is one file for every company, so it cannot know a
// company's own custom fields by name. A company that wants them loads a small
// second file next to it, made here: plain TDL that adds those fields to what
// the add-on already sends. It only reads.

// addonFieldsFile is that file. Names have passed reTallyName.
func addonFieldsFile(fields []tallyField) string {
	var names, defs strings.Builder
	n := 0
	for _, f := range fields {
		if !f.Custom || !f.reads() || !reTallyName.MatchString(f.Tally) {
			continue
		}
		kind, object := "LEDGER", "Ledger"
		if f.Entity == "ITEM" {
			kind, object = "STOCK_ITEM", "StockItem"
		}
		n++
		if n > 1 {
			names.WriteString(", ")
		}
		fmt.Fprintf(&names, "OBIX %d", n)
		fmt.Fprintf(&defs, `
[Field: OBIX %d]
    Set as  : If ##OBInKind = "%s" Then $$String:$%s:%s:##OBInName Else ""
    JSONTag : "c_%s"
`, n, kind, strings.ReplaceAll(f.Tally, " ", ""), object, f.ID)
	}
	if n == 0 {
		return ""
	}
	return `;; OrderBeat: your own Tally fields.
;; Load this file in Tally next to the OrderBeat add-on (F1 Help > TDLs &
;; Add-ons). Download it again from OrderBeat whenever you switch a custom
;; field on or off. It only reads; it changes nothing in Tally.

[#Line: OBInboundPayloadLine]
    Add : Fields : At End : ` + names.String() + "\n" + defs.String()
}

// GET /v1/tally/fields/addon-file
func (s *Server) handleAddonFieldsFile(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var file string
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		all, err := loadTallyFields(r.Context(), tx)
		file = addonFieldsFile(all)
		return err
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if file == "" {
		writeError(w, http.StatusConflict, "switch at least one custom field to From Tally first")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="orderbeat_fields.tdl"`)
	_, _ = w.Write([]byte(strings.ReplaceAll(file, "\n", "\r\n")))
}

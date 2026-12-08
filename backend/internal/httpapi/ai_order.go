package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/ai"
	"github.com/orderbeat/backend-api/backend/internal/auth"
	"github.com/orderbeat/backend-api/backend/internal/money"
	"github.com/orderbeat/backend-api/backend/internal/orderparse"
	"github.com/orderbeat/backend-api/backend/internal/rules"
	"github.com/orderbeat/backend-api/backend/internal/units"
)

// AI fixes + voice ordering (roadmap item 22): orders are read against the
// company's real catalogue, customers and learned aliases. A language model is
// only used to tidy a message the rules could not read, its output is grounded
// by the same parser, and credits are charged only when a model actually ran.

// parseCatalogue loads what orderparse needs: items with units and aliases,
// customers with aliases, and the company's unit words.
func parseCatalogue(ctx context.Context, tx pgx.Tx, companyID string) ([]orderparse.Item, []orderparse.Customer, map[string]string, error) {
	itemAliases, err := itemAliasNames(ctx, tx)
	if err != nil {
		return nil, nil, nil, err
	}
	rows, err := tx.Query(ctx, `
		SELECT si.id::text, si.sku, si.name, si.box_qty, `+itemUnitColumnsSQL+`
		FROM stock_items si
	`)
	if err != nil {
		return nil, nil, nil, err
	}
	var items []orderparse.Item
	for rows.Next() {
		var it orderparse.Item
		var boxQty int
		var su scannedItemUnits
		if err := rows.Scan(append([]any{&it.ID, &it.SKU, &it.Name, &boxQty}, su.dest()...)...); err != nil {
			rows.Close()
			return nil, nil, nil, err
		}
		v := su.view(boxQty)
		var others []units.Unit
		for _, u := range v.Units {
			if u.Name != v.BaseUnit {
				others = append(others, u)
			}
		}
		it.Ladder, it.RateUnit = units.New(v.BaseUnit, others...), v.RateUnit
		it.Aliases = itemAliases[it.SKU]
		items = append(items, it)
	}
	rows.Close()
	cr, err := tx.Query(ctx, `
		SELECT p.id::text, p.name, COALESCE(array_agg(a.alias_name) FILTER (WHERE a.alias_name IS NOT NULL), '{}')
		FROM parties p LEFT JOIN master_aliases a ON a.entity_type = 'LEDGER_PARTY' AND a.canonical_code = p.party_code
		WHERE p.company_id = $1 AND p.is_active GROUP BY p.id, p.name
	`, companyID)
	if err != nil {
		return nil, nil, nil, err
	}
	var customers []orderparse.Customer
	for cr.Next() {
		var c orderparse.Customer
		if err := cr.Scan(&c.ID, &c.Name, &c.Aliases); err != nil {
			cr.Close()
			return nil, nil, nil, err
		}
		customers = append(customers, c)
	}
	cr.Close()
	aliases, err := loadUnitAliases(ctx, tx, companyID)
	return items, customers, aliases, err
}

// tidyWithModel asks the configured model to rewrite a messy message (Hindi
// script, run-on speech) as "qty unit product" lines. Only its text is used;
// the parser still matches everything against the catalogue.
func (s *Server) tidyWithModel(ctx context.Context, text string, items []orderparse.Item) (string, string, bool) {
	provider := s.AI.Provider()
	if provider == nil {
		return "", "", false
	}
	names := make([]string, 0, len(items))
	for _, it := range items {
		names = append(names, it.Name)
	}
	sort.Strings(names)
	if len(names) > 600 {
		names = names[:600]
	}
	system := `You rewrite Indian retail order messages (English, Hindi, Hinglish, any script) for a parser.
Output JSON {"shop":"<shop name if the message names one, else empty>","lines":["<quantity> <unit> <product name>", ...]}.
Use Roman script and digits. Use the product names from the catalogue when a product clearly matches; if unsure, copy the words as written.
Never add products or quantities that are not in the message. Units: Case, Box, Pcs, Dozen, Bag, Kg, Ltr, or the words used.
Catalogue: ` + strings.Join(names, "; ")
	raw, err := provider.CompleteJSON(ctx, system, text)
	if err != nil {
		return "", "", false
	}
	var out struct {
		Shop  string   `json:"shop"`
		Lines []string `json:"lines"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(raw)), &out) != nil || len(out.Lines) == 0 {
		return "", "", false
	}
	tidy := strings.Join(out.Lines, "\n")
	if out.Shop != "" {
		tidy = out.Shop + "\n" + tidy
	}
	return tidy, provider.Name(), true
}

// parsedOrder is the response for parse-order and AI drafts.
type parsedOrder struct {
	orderparse.Result
	ModelUsed      string       `json:"model_used"`
	AICreditsAfter int          `json:"ai_credits_after"`
	Priced         []pricedLine `json:"priced_lines"`
	Total          float64      `json:"est_total_incl_gst"`
	VoucherID      string       `json:"voucher_id,omitempty"`
	NeedsRep       bool         `json:"needs_rep"` // something must be picked before ordering
}

type pricedLine struct {
	SKU        string      `json:"sku"`
	ItemName   string      `json:"item_name"`
	Quantities []units.Qty `json:"quantities"`
	QtyText    string      `json:"qty_text"`
	Boxes      int         `json:"boxes"` // whole rate units, for older apps
	UnitRate   float64     `json:"unit_rate"`
	GSTRate    float64     `json:"gst_rate"`
	SchemeHint string      `json:"scheme_hint"`
	EstTotal   float64     `json:"est_total_incl_gst"`
}

// readOrder parses a message, using the model only when the rules left
// something unclear and a model is configured.
func (s *Server) readOrder(ctx context.Context, tx pgx.Tx, companyID, userID, partyID, text string, allowModel bool) (parsedOrder, error) {
	items, customers, aliases, err := parseCatalogue(ctx, tx, companyID)
	if err != nil {
		return parsedOrder{}, err
	}
	if partyID != "" {
		customers = nil // the rep is at the shop
	}
	out := parsedOrder{ModelUsed: ai.RuleBased}
	out.Result = orderparse.Parse(text, items, customers, aliases)
	unclear := len(out.Lines) == 0 || out.PartyUnclear
	for _, l := range out.Lines {
		unclear = unclear || l.Unclear
	}
	if unclear && allowModel {
		if tidy, model, ok := s.tidyWithModel(ctx, text, items); ok {
			second := orderparse.Parse(tidy, items, customers, aliases)
			if betterParse(second, out.Result) {
				out.Result, out.ModelUsed = second, model
			}
			// Charged because the model ran, whether or not its reading was used.
			bal, err := ai.ChargeModelUse(ctx, tx, companyID, userID, "AI_ORDER_READ", model, 1)
			if err != nil {
				return out, err
			}
			out.AICreditsAfter = bal
		}
	}
	if out.ModelUsed == ai.RuleBased {
		out.AICreditsAfter = ai.CreditBalance(ctx, tx, companyID)
	}
	if partyID != "" {
		out.PartyID = partyID
	}
	out.NeedsRep = out.PartyUnclear || out.PartyID == "" || len(out.Lines) == 0
	for _, l := range out.Lines {
		out.NeedsRep = out.NeedsRep || l.Unclear
	}
	return out, nil
}

// betterParse prefers the reading with more clear lines, then higher confidence.
func betterParse(a, b orderparse.Result) bool {
	clear := func(r orderparse.Result) int {
		n := 0
		for _, l := range r.Lines {
			if !l.Unclear {
				n++
			}
		}
		return n
	}
	if clear(a) != clear(b) {
		return clear(a) > clear(b)
	}
	return a.Confidence > b.Confidence
}

// priceLines estimates each clear line at the shop's price, for display only;
// the real order is priced by POST /v1/orders.
func priceLines(ctx context.Context, tx pgx.Tx, companyID string, po *parsedOrder) {
	var companyState, partyState, priceList string
	_ = tx.QueryRow(ctx, `SELECT COALESCE(state_code,'') FROM companies WHERE id = $1`, companyID).Scan(&companyState)
	if po.PartyID != "" {
		_ = tx.QueryRow(ctx, `SELECT state_code, COALESCE(price_list,'') FROM parties WHERE id = $1`, po.PartyID).Scan(&partyState, &priceList)
	}
	for _, l := range po.Lines {
		if l.Unclear {
			continue
		}
		var rate, gstRate float64
		if err := tx.QueryRow(ctx, `SELECT wholesale_rate::float8, gst_rate::float8 FROM stock_items WHERE id = $1`, l.ItemID).Scan(&rate, &gstRate); err != nil {
			continue
		}
		info, err := loadItemUnits(ctx, tx, l.ItemID)
		if err != nil {
			continue
		}
		price := priceFor(ctx, tx, priceList, l.ItemID, rate)
		taxable, err := info.Ladder.LinePrice(money.FromRupees(price.Rate), info.RateUnit, l.QtyBase)
		if err != nil {
			continue
		}
		taxable = applyDiscount(taxable, price.DiscountPct)
		gst := rules.ComputeGSTPaise(companyState, partyState, taxable, gstRate)
		boxes := 0
		if ru, ok := info.Ladder.Find(info.RateUnit); ok && ru.Factor > 0 {
			boxes = int(math.Floor(l.QtyBase/ru.Factor + 1e-9))
		}
		po.Priced = append(po.Priced, pricedLine{
			SKU: l.SKU, ItemName: l.ItemName, Quantities: l.Quantities, QtyText: info.Ladder.Format(l.QtyBase),
			Boxes: boxes, UnitRate: price.Rate, GSTRate: gstRate, EstTotal: gst.GrossTotal,
		})
		po.Total += gst.GrossTotal
	}
	po.Total = math.Round(po.Total*100) / 100
}

// handleParseOrder: POST /v1/ai/parse-order {text, party_id, use_model}.
// Free unless use_model is true and the rules could not read everything.
func (s *Server) handleParseOrder(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		Text     string `json:"text"`
		PartyID  string `json:"party_id"`
		UseModel bool   `json:"use_model"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || strings.TrimSpace(in.Text) == "" {
		writeError(w, http.StatusBadRequest, "text required")
		return
	}
	var out parsedOrder
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var err error
		if out, err = s.readOrder(r.Context(), tx, claims.CompanyID, claims.UserID, in.PartyID, in.Text, in.UseModel); err != nil {
			return err
		}
		priceLines(r.Context(), tx, claims.CompanyID, &out)
		return nil
	})
	writeParsed(w, r, s, out, err)
}

func writeParsed(w http.ResponseWriter, r *http.Request, s *Server, out parsedOrder, err error) {
	if errors.Is(err, ai.ErrInsufficientCredits) {
		s.clientError(w, r, http.StatusPaymentRequired, err)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleAIDraftOrderGrounded replaces the old single-line, fixed-confidence
// draft: several lines, real confidence, nothing guessed, model only if needed.
func (s *Server) handleAIDraftOrderGrounded(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		PartyID      string `json:"party_id"`
		PromptText   string `json:"prompt_text"`
		PersistDraft *bool  `json:"persist_draft"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || strings.TrimSpace(in.PromptText) == "" {
		writeError(w, http.StatusBadRequest, "prompt_text required")
		return
	}
	var out parsedOrder
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var err error
		if out, err = s.readOrder(r.Context(), tx, claims.CompanyID, claims.UserID, in.PartyID, in.PromptText, true); err != nil {
			return err
		}
		priceLines(r.Context(), tx, claims.CompanyID, &out)
		// A draft is kept only when everything is clear; otherwise the rep picks first.
		if in.PersistDraft != nil && *in.PersistDraft && !out.NeedsRep {
			out.VoucherID = uuid.NewString()
			prov, _ := json.Marshal(map[string]any{"source_prompt": in.PromptText, "model": out.ModelUsed, "confidence": out.Confidence})
			reasons, _ := json.Marshal([]string{"AI_DRAFT_REQUIRES_USER_CONFIRMATION"})
			_, err = tx.Exec(r.Context(), `
				INSERT INTO vouchers (id, company_id, app_sync_txn_id, voucher_type, voucher_number, voucher_date, party_id,
				                      workflow_state, sync_status, origin_mode, ai_provenance, rule_reason_codes,
				                      gross_amount, tax_amount, net_amount, created_by, source_prompt, confidence_score, ambiguity_flag)
				VALUES ($1,$2,$3,'SALES_ORDER',$4,CURRENT_DATE,$5,'DRAFT','LOCAL_ONLY','AI_DRAFT',$6::jsonb,$7::jsonb,0,0,$8,$9,$10,$11,FALSE)
			`, out.VoucherID, claims.CompanyID, "ai-draft-"+out.VoucherID[:8], "DRAFT/SO/"+strings.ToUpper(out.VoucherID[:6]),
				out.PartyID, string(prov), string(reasons), out.Total, claims.UserID, in.PromptText, out.Confidence)
		}
		return err
	})
	writeParsed(w, r, s, out, err)
}

// handleAICorrection: POST /v1/ai/corrections {text, item_id | party_id}.
// When a rep picks the right item or shop for words the parser did not know,
// the words are saved as an alias so the same wording works next time,
// without a model call.
func (s *Server) handleAICorrection(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		Text    string `json:"text"`
		ItemID  string `json:"item_id"`
		PartyID string `json:"party_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || (in.ItemID == "" && in.PartyID == "") {
		writeError(w, http.StatusBadRequest, "text and item_id or party_id required")
		return
	}
	alias := aliasWords(in.Text)
	if len([]rune(alias)) < 2 {
		writeError(w, http.StatusBadRequest, "nothing to learn from that text")
		return
	}
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		entity, code := "STOCK_ITEM", ""
		var err error
		if in.ItemID != "" {
			err = tx.QueryRow(r.Context(), `SELECT sku FROM stock_items WHERE id = $1`, in.ItemID).Scan(&code)
		} else {
			entity = "LEDGER_PARTY"
			err = tx.QueryRow(r.Context(), `SELECT party_code FROM parties WHERE id = $1`, in.PartyID).Scan(&code)
		}
		if err != nil {
			return fmt.Errorf("not found")
		}
		_, err = tx.Exec(r.Context(), `
			INSERT INTO master_aliases (company_id, entity_type, canonical_code, alias_name, source_system, confidence_score)
			VALUES ($1,$2,$3,$4,'REP_CORRECTION',1.0)
			ON CONFLICT (company_id, entity_type, alias_name) DO UPDATE SET canonical_code = EXCLUDED.canonical_code,
			       source_system = 'REP_CORRECTION', confidence_score = 1.0
		`, claims.CompanyID, entity, code, alias)
		return err
	})
	if err != nil {
		s.clientError(w, r, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"alias": alias, "status": "LEARNED"})
}

var aliasStrip = regexp.MustCompile(`[0-9.,]+`)

// aliasWords keeps the product/shop words of a phrase: no quantities, units
// or filler ("2 peti chai patti bhejo" -> "chai patti").
func aliasWords(text string) string {
	var keep []string
	for _, w := range strings.Fields(strings.ToLower(aliasStrip.ReplaceAllString(text, " "))) {
		if _, isUnit := units.DefaultAliases[w]; isUnit {
			continue
		}
		switch w {
		case "bhejo", "bhej", "dena", "de", "do", "chahiye", "please", "send", "ko", "ke", "liye", "for", "and", "aur", "x":
			continue
		}
		keep = append(keep, w)
	}
	return strings.Join(keep, " ")
}

// ------------------------------------------------- receipts and collections

var amountRE = regexp.MustCompile(`(?i)(?:rs\.?|₹|inr)?\s*([0-9][0-9,]*(?:\.[0-9]{1,2})?)\s*(k|hazar|hazaar|thousand|lakh|lac)?`)

// readAmount finds the amount in "Sharma se 12,500 cash mila" / "15k upi".
func readAmount(text string) float64 {
	best := 0.0
	for _, m := range amountRE.FindAllStringSubmatch(text, -1) {
		v, err := strconv.ParseFloat(strings.ReplaceAll(m[1], ",", ""), 64)
		if err != nil {
			continue
		}
		switch strings.ToLower(m[2]) {
		case "k", "hazar", "hazaar", "thousand":
			v *= 1000
		case "lakh", "lac":
			v *= 100000
		}
		if v > best {
			best = v
		}
	}
	return best
}

// openBill is an unpaid (or part-paid) bill of a shop.
type openBill struct {
	VoucherID   string  `json:"voucher_id"`
	Number      string  `json:"voucher_number"`
	Date        string  `json:"date"`
	Amount      float64 `json:"amount"`
	Balance     float64 `json:"balance"`
	DaysOverdue int     `json:"days_overdue"`
}

// openBills lists a shop's bills with money still due, oldest first.
func openBills(ctx context.Context, tx pgx.Tx, partyID string) ([]openBill, error) {
	rows, err := tx.Query(ctx, `
		SELECT v.id::text, v.voucher_number, v.voucher_date::text, v.net_amount::float8,
		       (v.net_amount - COALESCE((SELECT SUM(allocated_amount) FROM receipt_allocations ra WHERE ra.invoice_voucher_id = v.id), 0))::float8,
		       GREATEST(0, CURRENT_DATE - (v.voucher_date + p.credit_days))::int
		FROM vouchers v JOIN parties p ON p.id = v.party_id
		WHERE v.party_id = $1 AND v.voucher_type = 'SALES_INVOICE' AND v.workflow_state NOT IN ('CANCELLED','REJECTED')
		ORDER BY v.voucher_date ASC
	`, partyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []openBill
	for rows.Next() {
		var b openBill
		if err := rows.Scan(&b.VoucherID, &b.Number, &b.Date, &b.Amount, &b.Balance, &b.DaysOverdue); err != nil {
			return nil, err
		}
		if b.Balance > 0.5 {
			out = append(out, b)
		}
	}
	return out, rows.Err()
}

// matchBills says which bills a payment settles: a bill with exactly that
// balance first, else oldest first.
func matchBills(bills []openBill, amount float64) []openBill {
	for _, b := range bills {
		if math.Abs(b.Balance-amount) < 1 {
			return []openBill{b}
		}
	}
	var out []openBill
	left := amount
	for _, b := range bills {
		if left <= 0.5 {
			break
		}
		out = append(out, b)
		left -= b.Balance
	}
	return out
}

// handleAIDraftReceiptGrounded: POST /v1/ai/drafts/receipt {prompt_text, party_id}.
// Replaces the old draft that fell back to a default customer: the shop must
// be named (or given) and is never guessed; bills are matched by amount and age.
func (s *Server) handleAIDraftReceiptGrounded(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		PromptText string `json:"prompt_text"`
		PartyID    string `json:"party_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || strings.TrimSpace(in.PromptText) == "" {
		writeError(w, http.StatusBadRequest, "prompt_text required")
		return
	}
	lower := strings.ToLower(in.PromptText)
	mode := "CASH"
	for _, m := range []string{"upi", "neft", "rtgs", "cheque", "check", "bank", "gpay", "phonepe", "paytm"} {
		if strings.Contains(lower, m) {
			mode = strings.ToUpper(m)
			if m == "check" {
				mode = "CHEQUE"
			}
			if m == "gpay" || m == "phonepe" || m == "paytm" {
				mode = "UPI"
			}
		}
	}
	out := map[string]any{"workflow_state": "DRAFT", "payment_mode": mode, "amount": readAmount(in.PromptText), "model_used": ai.RuleBased}
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		partyID := in.PartyID
		if partyID == "" {
			_, customers, _, err := parseCatalogue(r.Context(), tx, claims.CompanyID)
			if err != nil {
				return err
			}
			best, cands, ok := orderparse.MatchCustomer(in.PromptText, customers)
			if !ok {
				out["party_unclear"] = true
				out["party_candidates"] = cands
				out["needs_rep"] = true
				return nil
			}
			partyID = best.ID
		}
		var name string
		if err := tx.QueryRow(r.Context(), `SELECT name FROM parties WHERE id = $1`, partyID).Scan(&name); err != nil {
			return err
		}
		bills, err := openBills(r.Context(), tx, partyID)
		if err != nil {
			return err
		}
		amt, _ := out["amount"].(float64)
		out["party_id"], out["party_name"] = partyID, name
		out["open_bills"] = bills
		out["matched_bills"] = matchBills(bills, amt)
		out["needs_rep"] = amt <= 0
		out["ai_credits_after"] = ai.CreditBalance(r.Context(), tx, claims.CompanyID)
		return nil
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// collectionAdvice is the ask for a visit (item 23): overdue bills first.
func collectionAdvice(bills []openBill, openDue float64) (float64, string) {
	if len(bills) == 0 {
		if openDue > 0 {
			return openDue, "Collect " + inr(openDue) + " (balance in Tally)"
		}
		return 0, ""
	}
	ask := 0.0
	for _, b := range bills {
		if b.DaysOverdue > 0 {
			ask += b.Balance
		}
	}
	oldest := bills[0]
	if ask == 0 {
		return 0, fmt.Sprintf("Next bill due: %s %s for %s", oldest.Number, oldest.Date, inr(oldest.Balance))
	}
	return ask, fmt.Sprintf("Collect %s: oldest bill %s from %s, %d days overdue", inr(ask), oldest.Number, oldest.Date, oldest.DaysOverdue)
}

// paymentRisk (item 20) looks at how late the shop paid its last bills.
func paymentRisk(ctx context.Context, tx pgx.Tx, partyID string) (string, []int) {
	rows, err := tx.Query(ctx, `
		SELECT GREATEST(0, (rv.voucher_date - (iv.voucher_date + p.credit_days)))::int
		FROM receipt_allocations ra
		JOIN vouchers iv ON iv.id = ra.invoice_voucher_id
		JOIN vouchers rv ON rv.id = ra.receipt_voucher_id
		JOIN parties p ON p.id = iv.party_id
		WHERE iv.party_id = $1
		ORDER BY rv.voucher_date DESC LIMIT 3
	`, partyID)
	if err != nil {
		return "", nil
	}
	defer rows.Close()
	var late []int
	for rows.Next() {
		var d int
		if rows.Scan(&d) == nil {
			late = append(late, d)
		}
	}
	if len(late) < 2 {
		return "", late
	}
	// newest first: slowing when each payment is later than the one before
	slowing := true
	for i := 0; i+1 < len(late); i++ {
		if late[i] <= late[i+1] {
			slowing = false
		}
	}
	avg := 0
	for _, d := range late {
		avg += d
	}
	avg /= len(late)
	if !slowing && avg < 10 {
		return "", late
	}
	parts := make([]string, len(late))
	for i := range late {
		parts[len(late)-1-i] = strconv.Itoa(late[i])
	}
	msg := fmt.Sprintf("Payments getting slower: last %d bills paid %s days late", len(late), strings.Join(parts, ", "))
	if !slowing {
		msg = fmt.Sprintf("Pays late: last %d bills paid %s days late", len(late), strings.Join(parts, ", "))
	}
	return msg + ". Ask for a part-payment before booking.", late
}


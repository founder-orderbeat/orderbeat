package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/orderbeat/backend-api/backend/internal/auth"
	"github.com/orderbeat/backend-api/backend/internal/db"
	"github.com/orderbeat/backend-api/backend/internal/qr"
)

// E-invoices: an IRN from the government's invoice portal for an invoice or
// credit note made in OrderBeat, and an e-way bill for its goods. They are got
// through a GST provider (einvoice_provider.go) on the company's own account.
// Without one, the same file can be downloaded and uploaded to the portal.

const (
	einvoiceOff  = "OFF"
	einvoiceTest = "TEST"
	einvoiceLive = "LIVE"
	irnWindow    = 24 * time.Hour // the portal cancels an IRN only this long
)

type einvoiceSettings struct {
	Mode    string
	token   string // sealed
	Address string
	Place   string
	Pincode string
}

func loadEinvoiceSettings(ctx context.Context, tx pgx.Tx) (einvoiceSettings, error) {
	out := einvoiceSettings{Mode: einvoiceOff}
	err := tx.QueryRow(ctx, `SELECT mode, token_sealed, seller_address, seller_place, seller_pincode FROM einvoice_settings`).
		Scan(&out.Mode, &out.token, &out.Address, &out.Place, &out.Pincode)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, nil
	}
	return out, err
}

// handleEinvoiceSettings: GET and PUT /v1/einvoice/settings. The token is never sent back.
func (s *Server) handleEinvoiceSettings(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in struct {
		Mode    *string `json:"mode"`
		Token   string  `json:"token"`
		Address *string `json:"seller_address"`
		Place   *string `json:"seller_place"`
		Pincode *string `json:"seller_pincode"`
	}
	put := r.Method == http.MethodPut
	if put {
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			writeError(w, http.StatusBadRequest, "invalid json")
			return
		}
	}
	var cur einvoiceSettings
	var gstin, name, address string
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		ctx := r.Context()
		var err error
		if err := tx.QueryRow(ctx, `SELECT legal_name, COALESCE(company_gstin,''), COALESCE(company_address,'') FROM companies WHERE id = $1`, claims.CompanyID).
			Scan(&name, &gstin, &address); err != nil {
			return err
		}
		if cur, err = loadEinvoiceSettings(ctx, tx); err != nil || !put {
			return err
		}
		if _, err := s.ensureWritableCompany(r, tx, claims.CompanyID); err != nil {
			return statusError{http.StatusForbidden, err.Error()}
		}
		before := cur.Mode
		if in.Mode != nil {
			cur.Mode = *in.Mode
		}
		if in.Address != nil {
			cur.Address = clip(*in.Address, 100)
		}
		if in.Place != nil {
			cur.Place = clip(*in.Place, 50)
		}
		if in.Pincode != nil {
			if cur.Pincode, err = cleanPincode(*in.Pincode); err != nil {
				return inputError{err.Error()}
			}
		}
		switch cur.Mode {
		case einvoiceOff, einvoiceTest, einvoiceLive:
		default:
			return inputError{"choose off, test or live"}
		}
		token := strings.TrimSpace(in.Token)
		if len(token) > 4000 || strings.ContainsAny(token, "\r\n") {
			return inputError{"that does not look like a token"}
		}
		if cur.Mode != einvoiceOff {
			// Test and live accounts have their own tokens: one never reaches the other.
			if token == "" && (cur.token == "" || cur.Mode != before) {
				return inputError{"enter the token from your GST provider"}
			}
			if msg := sellerProblem(gstin, cur); msg != "" {
				return inputError{msg}
			}
		}
		if token != "" {
			if s.Secrets == nil {
				return statusError{http.StatusServiceUnavailable, "this server cannot store tokens safely: SECRETS_ENCRYPTION_KEY is not set"}
			}
			if cur.token, err = s.Secrets.Seal(token); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO einvoice_settings (company_id, mode, token_sealed, seller_address, seller_place, seller_pincode) VALUES ($1,$2,$3,$4,$5,$6)
			ON CONFLICT (company_id) DO UPDATE SET mode = EXCLUDED.mode, token_sealed = EXCLUDED.token_sealed, seller_address = EXCLUDED.seller_address,
			    seller_place = EXCLUDED.seller_place, seller_pincode = EXCLUDED.seller_pincode, updated_at = NOW()
		`, claims.CompanyID, cur.Mode, cur.token, cur.Address, cur.Place, cur.Pincode); err != nil {
			return err
		}
		return db.LogAudit(ctx, tx, claims.CompanyID, claims.UserID, "EINVOICE_SETTINGS_CHANGED", "COMPANY", claims.CompanyID, map[string]any{"mode": cur.Mode, "token_changed": token != ""})
	})
	if err != nil {
		s.statusErr(w, r, err)
		return
	}
	if cur.Address == "" {
		cur.Address = clip(address, 100)
	}
	writeJSON(w, http.StatusOK, map[string]any{"mode": cur.Mode, "has_token": cur.token != "", "provider": einvoiceProviderName, "company_name": name, "gstin": gstin,
		"seller_address": cur.Address, "seller_place": cur.Place, "seller_pincode": cur.Pincode})
}

func sellerProblem(gstin string, st einvoiceSettings) string {
	switch {
	case !reGSTIN.MatchString(gstin):
		return "your company's GSTIN is missing or wrong: correct it in company settings"
	case len(st.Address) < 3:
		return "enter your address for e-invoices"
	case len(st.Place) < 3:
		return "enter your town or city for e-invoices"
	case st.Pincode == "":
		return "enter your PIN code for e-invoices"
	}
	return ""
}

// -------------------------------------------------------- the government file

type inv01Party struct {
	Gstin string `json:"Gstin"`
	LglNm string `json:"LglNm"`
	Pos   string `json:"Pos,omitempty"` // buyers: place of supply
	Addr1 string `json:"Addr1"`
	Addr2 string `json:"Addr2,omitempty"`
	Loc   string `json:"Loc"`
	Pin   int    `json:"Pin"`
	Stcd  string `json:"Stcd"`
}

type inv01Item struct {
	SlNo       string  `json:"SlNo"`
	PrdDesc    string  `json:"PrdDesc"`
	IsServc    string  `json:"IsServc"`
	HsnCd      string  `json:"HsnCd"`
	Qty        float64 `json:"Qty"`
	FreeQty    float64 `json:"FreeQty,omitempty"`
	Unit       string  `json:"Unit"`
	UnitPrice  float64 `json:"UnitPrice"`
	TotAmt     float64 `json:"TotAmt"`
	Discount   float64 `json:"Discount"`
	AssAmt     float64 `json:"AssAmt"`
	GstRt      float64 `json:"GstRt"`
	IgstAmt    float64 `json:"IgstAmt"`
	CgstAmt    float64 `json:"CgstAmt"`
	SgstAmt    float64 `json:"SgstAmt"`
	TotItemVal float64 `json:"TotItemVal"`
}

type inv01 struct {
	Version  string `json:"Version"`
	TranDtls struct {
		TaxSch string `json:"TaxSch"`
		SupTyp string `json:"SupTyp"`
		RegRev string `json:"RegRev"`
	} `json:"TranDtls"`
	DocDtls struct {
		Typ string `json:"Typ"`
		No  string `json:"No"`
		Dt  string `json:"Dt"`
	} `json:"DocDtls"`
	SellerDtls inv01Party  `json:"SellerDtls"`
	BuyerDtls  inv01Party  `json:"BuyerDtls"`
	ItemList   []inv01Item `json:"ItemList"`
	ValDtls    struct {
		AssVal    float64 `json:"AssVal"`
		CgstVal   float64 `json:"CgstVal"`
		SgstVal   float64 `json:"SgstVal"`
		IgstVal   float64 `json:"IgstVal"`
		RndOffAmt float64 `json:"RndOffAmt"`
		TotInvVal float64 `json:"TotInvVal"`
	} `json:"ValDtls"`
	RefDtls *inv01Ref `json:"RefDtls,omitempty"`
}

type inv01Prec struct {
	InvNo string `json:"InvNo"`
	InvDt string `json:"InvDt"`
}

type inv01Ref struct {
	PrecDocDtls []inv01Prec `json:"PrecDocDtls"`
}

var (
	reInvoiceNo = regexp.MustCompile(`^[a-zA-Z1-9][a-zA-Z0-9/-]{0,15}$`)
	reHSN       = regexp.MustCompile(`^([0-9]{4}|[0-9]{6}|[0-9]{8})$`)
)

// gstUnits are the government's codes for units, by how people write them.
var gstUnits = map[string]string{
	"pcs": "PCS", "pc": "PCS", "piece": "PCS", "pieces": "PCS", "nos": "NOS", "no": "NOS", "number": "NOS", "box": "BOX", "boxes": "BOX",
	"kg": "KGS", "kgs": "KGS", "gm": "GMS", "gms": "GMS", "gram": "GMS", "g": "GMS", "ltr": "LTR", "ltrs": "LTR", "litre": "LTR", "l": "LTR", "ml": "MLT",
	"doz": "DOZ", "dozen": "DOZ", "bag": "BAG", "bags": "BAG", "btl": "BTL", "bottle": "BTL", "can": "CAN", "ctn": "CTN", "carton": "CTN", "case": "CTN",
	"mtr": "MTR", "metre": "MTR", "m": "MTR", "pac": "PAC", "pack": "PAC", "packet": "PAC", "pkt": "PAC", "set": "SET", "pair": "PRS", "prs": "PRS",
	"tin": "TIN", "roll": "ROL", "bundle": "BDL", "qtl": "QTL", "ton": "TON", "tube": "TUB", "jar": "OTH",
}

func gstUnit(name string) string {
	if u, ok := gstUnits[strings.ToLower(strings.Trim(strings.TrimSpace(name), "."))]; ok {
		return u
	}
	return "OTH"
}

func paise(x float64) float64 { return math.Round(x*100) / 100 }

func gstDate(iso string) string {
	t, err := time.Parse("2006-01-02", iso)
	if err != nil {
		return ""
	}
	return t.Format("02/01/2006")
}

// priceLine sets the price, so that quantity x price less discount is the
// taxable value whatever the rounding.
func (it *inv01Item) priceLine(taxable float64) {
	it.AssAmt = paise(taxable)
	if it.Qty > 0 {
		it.UnitPrice = math.Ceil(it.AssAmt/it.Qty*1000-1e-6) / 1000
	}
	it.TotAmt = paise(it.Qty * it.UnitPrice)
	it.Discount = paise(it.TotAmt - it.AssAmt)
	if it.Discount < 0 {
		it.Discount, it.TotAmt = 0, it.AssAmt
	}
}

// buildINV01 makes the file for a voucher. problems are what to put right
// first, in words for the person at the desk.
func buildINV01(ctx context.Context, tx pgx.Tx, companyID, id string) (doc inv01, problems []string, err error) {
	st, err := loadEinvoiceSettings(ctx, tx)
	if err != nil {
		return doc, nil, err
	}
	var vType, state, date, srcNo, srcDate, pin, city, stateCode string
	var net float64
	b, se := &doc.BuyerDtls, &doc.SellerDtls
	err = tx.QueryRow(ctx, `
		SELECT v.voucher_type, v.workflow_state, v.voucher_number, v.voucher_date::text, v.net_amount::float8,
		       COALESCE(o.voucher_number,''), COALESCE(o.voucher_date::text,''),
		       COALESCE(p.gstin,''), COALESCE(p.name,''), COALESCE(p.address_line1,''), COALESCE(p.address_line2,''),
		       COALESCE(NULLIF(p.city_name,''), p.area_name, ''), COALESCE(p.pincode,''), COALESCE(p.state_code,''),
		       c.legal_name, COALESCE(c.company_gstin,'')
		FROM vouchers v JOIN companies c ON c.id = v.company_id
		LEFT JOIN vouchers o ON o.id = v.order_id
		LEFT JOIN parties p ON p.id = v.party_id
		WHERE v.id::text = $1 AND v.company_id = $2 AND v.voucher_type IN ('SALES_INVOICE','CREDIT_NOTE') AND `+madeHereSQL, id, companyID).
		Scan(&vType, &state, &doc.DocDtls.No, &date, &net, &srcNo, &srcDate, &b.Gstin, &b.LglNm, &b.Addr1, &b.Addr2, &city, &pin, &stateCode, &se.LglNm, &se.Gstin)
	if errors.Is(err, pgx.ErrNoRows) {
		return doc, nil, statusError{http.StatusNotFound, "only invoices and credit notes made in OrderBeat get an IRN here"}
	}
	if err != nil {
		return doc, nil, err
	}
	if state != "COMMITTED" {
		return doc, nil, statusError{http.StatusConflict, "it is cancelled"}
	}
	bad := func(f string, a ...any) { problems = append(problems, fmt.Sprintf(f, a...)) }
	doc.Version = "1.1"
	doc.TranDtls.TaxSch, doc.TranDtls.SupTyp, doc.TranDtls.RegRev = "GST", "B2B", "N"
	doc.DocDtls.Typ, doc.DocDtls.Dt = "INV", gstDate(date)
	if vType == "CREDIT_NOTE" {
		doc.DocDtls.Typ = "CRN"
		doc.RefDtls = &inv01Ref{PrecDocDtls: []inv01Prec{{InvNo: srcNo, InvDt: gstDate(srcDate)}}}
	}
	if !reInvoiceNo.MatchString(doc.DocDtls.No) {
		bad("the number %s is not allowed: at most 16 letters, digits, / and -", doc.DocDtls.No)
	}
	if msg := sellerProblem(se.Gstin, st); msg != "" {
		bad("%s", msg)
	} else {
		se.Stcd = se.Gstin[:2]
	}
	se.Addr1, se.Loc = st.Address, st.Place
	se.Pin, _ = strconv.Atoi(st.Pincode)
	who := b.LglNm
	if !reGSTIN.MatchString(b.Gstin) {
		if b.Gstin == "" {
			return doc, []string{who + " has no GSTIN. Only sales to GST-registered customers need an e-invoice"}, nil
		}
		bad("%s has a wrong GSTIN", who)
	} else {
		b.Stcd = b.Gstin[:2]
		if stateCode != "" && stateCode != b.Stcd {
			bad("%s's GSTIN is of another state than its address", who)
		}
		b.Pos = b.Stcd
	}
	b.LglNm, b.Addr1, b.Addr2, b.Loc = clip(b.LglNm, 100), clip(b.Addr1, 100), clip(b.Addr2, 100), clip(city, 100)
	if len(b.Addr2) < 3 {
		b.Addr2 = ""
	}
	if len(b.Addr1) < 3 {
		bad("%s has no address", who)
	}
	if len(b.Loc) < 3 {
		bad("%s has no town or city", who)
	}
	if b.Pin, _ = strconv.Atoi(pin); b.Pin < 100000 {
		bad("%s has no PIN code", who)
	}

	rows, err := tx.Query(ctx, `
		SELECT si.name, COALESCE(si.hsn_code,''), COALESCE(NULLIF(si.base_unit,''), 'Pcs'), `+lineQtySQL+`::float8, COALESCE(vl.free_qty_base,0)::float8, vl.gst_rate::float8,
		       vl.cgst_amount::float8, vl.sgst_amount::float8, vl.igst_amount::float8, vl.line_total::float8
		FROM voucher_lines vl JOIN stock_items si ON si.id = vl.item_id WHERE vl.voucher_id::text = $1 ORDER BY vl.line_no`, id)
	if err != nil {
		return doc, nil, err
	}
	defer rows.Close()
	val := &doc.ValDtls
	doc.ItemList = []inv01Item{}
	for rows.Next() {
		it := inv01Item{SlNo: strconv.Itoa(len(doc.ItemList) + 1), IsServc: "N"}
		var unit string
		var total float64
		if err := rows.Scan(&it.PrdDesc, &it.HsnCd, &unit, &it.Qty, &it.FreeQty, &it.GstRt, &it.CgstAmt, &it.SgstAmt, &it.IgstAmt, &total); err != nil {
			return doc, nil, err
		}
		if it.HsnCd = strings.ReplaceAll(it.HsnCd, " ", ""); !reHSN.MatchString(it.HsnCd) {
			bad("%s needs an HSN code of 4, 6 or 8 digits", it.PrdDesc)
		}
		it.Unit, it.TotItemVal = gstUnit(unit), paise(total)
		it.priceLine(total - it.CgstAmt - it.SgstAmt - it.IgstAmt)
		val.AssVal = paise(val.AssVal + it.AssAmt)
		val.CgstVal = paise(val.CgstVal + it.CgstAmt)
		val.SgstVal = paise(val.SgstVal + it.SgstAmt)
		val.IgstVal = paise(val.IgstVal + it.IgstAmt)
		doc.ItemList = append(doc.ItemList, it)
	}
	val.TotInvVal = paise(net)
	val.RndOffAmt = paise(net - val.AssVal - val.CgstVal - val.SgstVal - val.IgstVal)
	if len(doc.ItemList) == 0 {
		bad("it has no items")
	}
	return doc, problems, rows.Err()
}

func joinProblems(p []string) error {
	return statusError{http.StatusUnprocessableEntity, "Put this right first: " + strings.Join(p, "; ")}
}

// --------------------------------------------------------------------- calls

type irnRecord struct {
	IRN, Status, AckNo, AckDate, QR, EwbNo, EwbDate, EwbValid string
	Test                                                      bool
	At                                                        time.Time
}

func loadIRN(ctx context.Context, tx pgx.Tx, id string) (rec irnRecord, found bool, err error) {
	err = tx.QueryRow(ctx, `
		SELECT irn_hash, status, COALESCE(ack_no,''), ack_date, signed_qr, is_test, ewb_no, ewb_date, ewb_valid_till, generated_at
		FROM invoice_irn_records WHERE voucher_id::text = $1`, id).
		Scan(&rec.IRN, &rec.Status, &rec.AckNo, &rec.AckDate, &rec.QR, &rec.Test, &rec.EwbNo, &rec.EwbDate, &rec.EwbValid, &rec.At)
	if errors.Is(err, pgx.ErrNoRows) {
		return rec, false, nil
	}
	return rec, err == nil, err
}

// einvoiceView is what a voucher shows of its e-invoice; nil when it has none.
// The code to print comes as its rows of modules, packed into bits.
func einvoiceView(ctx context.Context, tx pgx.Tx, id string) (map[string]any, error) {
	rec, found, err := loadIRN(ctx, tx, id)
	if err != nil || !found {
		return nil, err
	}
	out := map[string]any{"irn": rec.IRN, "status": rec.Status, "ack_no": rec.AckNo, "ack_date": rec.AckDate, "test": rec.Test,
		"ewb_no": rec.EwbNo, "ewb_date": rec.EwbDate, "ewb_valid_till": rec.EwbValid,
		"can_cancel": rec.Status == "ACTIVE" && time.Since(rec.At) < irnWindow}
	if rec.QR != "" && rec.Status == "ACTIVE" {
		if m, err := qr.Encode([]byte(rec.QR)); err == nil {
			n := len(m)
			packed := make([]byte, (n*n+7)/8)
			for y, row := range m {
				for x, dark := range row {
					if dark {
						packed[(y*n+x)/8] |= 1 << (7 - (y*n+x)%8)
					}
				}
			}
			out["qr_size"], out["qr_bits"] = n, base64.StdEncoding.EncodeToString(packed)
		}
	}
	return out, nil
}

// einvoiceCall prepares a call to the provider.
func (s *Server) einvoiceCall(ctx context.Context, tx pgx.Tx, companyID string) (einvoiceProvider, einvoiceSettings, error) {
	st, err := loadEinvoiceSettings(ctx, tx)
	if err != nil {
		return nil, st, err
	}
	if st.Mode == einvoiceOff || st.token == "" {
		return nil, st, statusError{http.StatusConflict, "e-invoices are not connected: an admin can connect them under Invoice settings"}
	}
	if s.Secrets == nil {
		return nil, st, statusError{http.StatusServiceUnavailable, "this server cannot read the GST provider's token"}
	}
	token, err := s.Secrets.Open(st.token)
	if err != nil {
		return nil, st, err
	}
	var gstin string
	if err := tx.QueryRow(ctx, `SELECT COALESCE(company_gstin,'') FROM companies WHERE id = $1`, companyID).Scan(&gstin); err != nil {
		return nil, st, err
	}
	return newEinvoiceProvider(st.Mode, token, gstin), st, nil
}

// handleGenerateIRN: POST /v1/invoices/{id}/irn
func (s *Server) handleGenerateIRN(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	id := r.PathValue("id")
	var doc inv01
	var prov einvoiceProvider
	var st einvoiceSettings
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		if _, err := s.ensureWritableCompany(r, tx, claims.CompanyID); err != nil {
			return statusError{http.StatusForbidden, err.Error()}
		}
		var problems []string
		var err error
		if doc, problems, err = buildINV01(r.Context(), tx, claims.CompanyID, id); err != nil {
			return err
		}
		if prov, st, err = s.einvoiceCall(r.Context(), tx, claims.CompanyID); err != nil {
			return err
		}
		if len(problems) > 0 {
			return joinProblems(problems)
		}
		rec, found, err := loadIRN(r.Context(), tx, id)
		if err != nil {
			return err
		}
		// A test IRN gives way to a real one, and to another test.
		if found && !rec.Test {
			if rec.Status == "CANCELLED" {
				return statusError{http.StatusConflict, "its IRN was cancelled, and the portal never gives a number a second one: cancel the invoice and make it again"}
			}
			return statusError{http.StatusConflict, "it already has an IRN"}
		}
		if found && st.Mode == einvoiceTest && rec.Status == "ACTIVE" {
			return statusError{http.StatusConflict, "it already has a test IRN"}
		}
		return nil
	})
	if err != nil {
		s.statusErr(w, r, err)
		return
	}
	// The call is made outside the transaction; a repeat gives the same IRN.
	res, err := prov.Generate(r.Context(), doc)
	if err != nil {
		s.statusErr(w, r, err)
		return
	}
	var view map[string]any
	err = s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `
			INSERT INTO invoice_irn_records (company_id, voucher_id, irn_hash, ack_no, ack_date, signed_qr, is_test)
			VALUES ($1,$2,$3,$4,$5,$6,$7)
			ON CONFLICT (voucher_id) DO UPDATE SET irn_hash = EXCLUDED.irn_hash, ack_no = EXCLUDED.ack_no, ack_date = EXCLUDED.ack_date, signed_qr = EXCLUDED.signed_qr,
			    is_test = EXCLUDED.is_test, status = 'ACTIVE', generated_at = NOW(), cancelled_at = NULL, ewb_no = '', ewb_date = '', ewb_valid_till = ''
			WHERE invoice_irn_records.is_test
		`, claims.CompanyID, id, res.IRN, res.AckNo, res.AckDate, res.SignedQR, st.Mode == einvoiceTest); err != nil {
			return err
		}
		if err := db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "IRN_GENERATED", "VOUCHER", id, map[string]any{"irn": res.IRN, "test": st.Mode == einvoiceTest}); err != nil {
			return err
		}
		var err error
		view, err = einvoiceView(r.Context(), tx, id)
		return err
	})
	if err != nil {
		s.statusErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"einvoice": view})
}

// activeIRN is the standing IRN of a voucher and the provider it can be used
// with. One got in test mode is no use in live mode, nor the other way round.
func (s *Server) activeIRN(ctx context.Context, tx pgx.Tx, companyID, id string) (irnRecord, einvoiceProvider, error) {
	rec, found, err := loadIRN(ctx, tx, id)
	if err != nil {
		return rec, nil, err
	}
	if !found || rec.Status != "ACTIVE" {
		return rec, nil, statusError{http.StatusNotFound, "this invoice has no active IRN"}
	}
	prov, st, err := s.einvoiceCall(ctx, tx, companyID)
	if err != nil {
		return rec, nil, err
	}
	if rec.Test != (st.Mode == einvoiceTest) {
		return rec, nil, statusError{http.StatusConflict, "this IRN was made in " + map[bool]string{true: "test", false: "live"}[rec.Test] + " mode"}
	}
	return rec, prov, nil
}

// handleCancelIRN: POST /v1/invoices/{id}/irn-cancel {reason, remarks, ewb_cancelled}.
// The portal allows it for a day; after that a credit note takes the invoice back.
func (s *Server) handleCancelIRN(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	id := r.PathValue("id")
	var in struct {
		Reason       string `json:"reason"` // the portal's: 1 duplicate, 2 entry mistake, 3 order cancelled, 4 other
		Remarks      string `json:"remarks"`
		EwbCancelled bool   `json:"ewb_cancelled"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	if in.Reason == "" {
		in.Reason = "2"
	}
	if len(in.Reason) != 1 || !strings.Contains("1234", in.Reason) {
		writeError(w, http.StatusBadRequest, "choose why it is cancelled")
		return
	}
	if in.Remarks = clip(in.Remarks, 100); in.Remarks == "" {
		in.Remarks = "Cancelled"
	}
	var rec irnRecord
	var prov einvoiceProvider
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var err error
		if rec, prov, err = s.activeIRN(r.Context(), tx, claims.CompanyID, id); err != nil {
			return err
		}
		if time.Since(rec.At) >= irnWindow {
			return statusError{http.StatusConflict, "the portal cancels an IRN only within 24 hours: make a credit note instead"}
		}
		if rec.EwbNo != "" && !in.EwbCancelled {
			return statusError{http.StatusConflict, "cancel its e-way bill on the e-way bill portal first"}
		}
		return nil
	})
	if err == nil {
		err = prov.Cancel(r.Context(), rec.IRN, in.Reason, in.Remarks)
	}
	if err == nil {
		err = s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
			if _, err := tx.Exec(r.Context(), `UPDATE invoice_irn_records SET status = 'CANCELLED', cancelled_at = NOW() WHERE voucher_id::text = $1 AND irn_hash = $2`, id, rec.IRN); err != nil {
				return err
			}
			return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "IRN_CANCELLED", "VOUCHER", id, map[string]any{"irn": rec.IRN, "reason": in.Reason, "remarks": in.Remarks})
		})
	}
	if err != nil {
		s.statusErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"voucher_id": id, "irn_status": "CANCELLED"})
}

type ewayBillRequest struct {
	Distance      int    `json:"distance"` // km; 0 = the portal works it out
	Mode          string `json:"mode"`     // 1 road, 2 rail, 3 air, 4 ship
	Vehicle       string `json:"vehicle"`
	TransporterID string `json:"transporter_id"` // GSTIN, or the enrolment number
	Transporter   string `json:"transporter_name"`
	DocNo         string `json:"doc_no"`
	DocDate       string `json:"doc_date"` // YYYY-MM-DD
}

var reVehicle = regexp.MustCompile(`^[A-Z0-9]{4,20}$`)

func (e *ewayBillRequest) clean() error {
	e.Vehicle = strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(e.Vehicle))
	e.TransporterID = strings.ToUpper(strings.TrimSpace(e.TransporterID))
	e.Transporter, e.DocNo = clip(e.Transporter, 100), clip(e.DocNo, 15)
	if e.Mode == "" {
		e.Mode = "1"
	}
	switch {
	case len(e.Mode) != 1 || !strings.Contains("1234", e.Mode):
		return inputError{"choose how the goods travel"}
	case e.Distance < 0 || e.Distance > 4000:
		return inputError{"the distance must be between 0 and 4000 km"}
	case e.Vehicle != "" && !reVehicle.MatchString(e.Vehicle):
		return inputError{"check the vehicle number"}
	case e.TransporterID != "" && len(e.TransporterID) != 15:
		return inputError{"a transporter ID has 15 characters"}
	case e.Mode == "1" && e.Vehicle == "" && e.TransporterID == "":
		return inputError{"enter the vehicle number or the transporter's ID"}
	case e.Mode != "1" && e.DocNo == "":
		return inputError{"enter the transport document's number"}
	case e.DocDate != "" && gstDate(e.DocDate) == "":
		return inputError{"check the transport document's date"}
	}
	return nil
}

// handleEwayBill: POST /v1/invoices/{id}/eway-bill
func (s *Server) handleEwayBill(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	id := r.PathValue("id")
	var in ewayBillRequest
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	var rec irnRecord
	var prov einvoiceProvider
	err := in.clean()
	if err == nil {
		err = s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
			if _, err := s.ensureWritableCompany(r, tx, claims.CompanyID); err != nil {
				return statusError{http.StatusForbidden, err.Error()}
			}
			var vType string
			if err := tx.QueryRow(r.Context(), `SELECT voucher_type FROM vouchers WHERE id::text = $1`, id).Scan(&vType); err != nil {
				return statusError{http.StatusNotFound, "invoice not found"}
			}
			if vType != "SALES_INVOICE" {
				return statusError{http.StatusConflict, "only an invoice gets an e-way bill"}
			}
			var err error
			if rec, prov, err = s.activeIRN(r.Context(), tx, claims.CompanyID, id); err != nil {
				return err
			}
			if rec.EwbNo != "" {
				return statusError{http.StatusConflict, "it already has e-way bill " + rec.EwbNo}
			}
			return nil
		})
	}
	var res ewayBillResult
	if err == nil {
		res, err = prov.EwayBill(r.Context(), rec.IRN, in)
	}
	if err == nil {
		err = s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
			if _, err := tx.Exec(r.Context(), `UPDATE invoice_irn_records SET ewb_no = $2, ewb_date = $3, ewb_valid_till = $4 WHERE voucher_id::text = $1`, id, res.No, res.Date, res.ValidTill); err != nil {
				return err
			}
			return db.LogAudit(r.Context(), tx, claims.CompanyID, claims.UserID, "EWAY_BILL_MADE", "VOUCHER", id, map[string]any{"ewb_no": res.No})
		})
	}
	if err != nil {
		s.statusErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"ewb_no": res.No, "ewb_date": res.Date, "ewb_valid_till": res.ValidTill})
}

// handleEinvoiceFile: GET /v1/invoices/{id}/einvoice-file is the same file, to
// upload to the portal by hand.
func (s *Server) handleEinvoiceFile(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var doc inv01
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		var problems []string
		var err error
		if doc, problems, err = buildINV01(r.Context(), tx, claims.CompanyID, r.PathValue("id")); err != nil {
			return err
		}
		if len(problems) > 0 {
			return joinProblems(problems)
		}
		return nil
	})
	if err != nil {
		s.statusErr(w, r, err)
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="einvoice-`+strings.ReplaceAll(doc.DocDtls.No, "/", "-")+`.json"`)
	writeJSON(w, http.StatusOK, []inv01{doc})
}

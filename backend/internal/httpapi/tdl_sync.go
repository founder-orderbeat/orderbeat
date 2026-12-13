package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/auth"
	"github.com/orderbeat/backend-api/backend/internal/tdlplan"
	"github.com/orderbeat/backend-api/backend/internal/tdlver"
)

// Full sync through the TallyPrime add-on (tdl/orderbeat_sync.tdl), for Tally
// hosted where the LAN agent cannot be installed. Each run:
//
//  1. GET  /v1/tdl/sync/start          version gate, settings, new run + plan
//  2. GET  /v1/tdl/sync/runs/{run}/... units, groups, masters, vouchers, and
//     per voucher its lines and ledger entries (flat lists; TDL reads those well)
//  3. POST /v1/tdl/sync/runs/{run}/result   Tally's answer for each record
//  4. POST /v1/tdl/sync/runs/{run}/inbound  records changed in Tally
//  5. POST /v1/tdl/sync/runs/{run}/finish   summary
//
// Results and inbound records go through the same handlers the LAN agent
// uses (outbox ack, master ack, sync pull), so halts, the dead-letter queue
// and conflict rules behave the same for both.

const tdlVersionHeader = "X-OrderBeat-TDL-Version"

type tdlSettings struct {
	AutoSync           bool   `json:"auto_sync"`
	IntervalMinutes    int    `json:"interval_minutes"`
	PushToTally        bool   `json:"push_to_tally"`
	PullFromTally      bool   `json:"pull_from_tally"`
	OrderVoucherType   string `json:"order_voucher_type"`
	ReceiptVoucherType string `json:"receipt_voucher_type"`
	UpdatedAt          string `json:"updated_at,omitempty"`
}

func defaultTDLSettings() tdlSettings {
	return tdlSettings{AutoSync: true, IntervalMinutes: 5, PushToTally: true, PullFromTally: true,
		OrderVoucherType: "Sales Order", ReceiptVoucherType: "Receipt"}
}

func loadTDLSettings(ctx context.Context, q dbQuerier, companyID string) tdlSettings {
	st := defaultTDLSettings()
	_ = q.QueryRow(ctx, `
		SELECT auto_sync, interval_minutes, push_to_tally, pull_from_tally, order_voucher_type, receipt_voucher_type, updated_at::text
		FROM tdl_settings WHERE company_id = $1
	`, companyID).Scan(&st.AutoSync, &st.IntervalMinutes, &st.PushToTally, &st.PullFromTally, &st.OrderVoucherType, &st.ReceiptVoucherType, &st.UpdatedAt)
	return st
}

// tdlConfig is what the add-on applies locally. Text "Yes"/"No" rather than
// JSON booleans, which TDL reads unevenly across releases.
type tdlConfig struct {
	AutoSync             string `json:"auto_sync"`
	IntervalMinutes      int    `json:"interval_minutes"`
	PushToTally          string `json:"push_to_tally"`
	PullFromTally        string `json:"pull_from_tally"`
	OrderVoucherType     string `json:"order_voucher_type"`
	ReceiptVoucherType   string `json:"receipt_voucher_type"`
	IncludedVoucherTypes string `json:"included_voucher_types"`
	IncludedLedgerGroups string `json:"included_ledger_groups"`
	IncludedStockGroups  string `json:"included_stock_groups"`
}

func yesNo(b bool) string {
	if b {
		return "Yes"
	}
	return "No"
}

func (c tdlConfig) version() string {
	raw, _ := json.Marshal(c)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:6])
}

// captureWriter records a response from an internal dispatch.
type captureWriter struct {
	h    http.Header
	code int
	buf  bytes.Buffer
}

func (c *captureWriter) Header() http.Header {
	if c.h == nil {
		c.h = http.Header{}
	}
	return c.h
}
func (c *captureWriter) Write(b []byte) (int, error) {
	if c.code == 0 {
		c.code = http.StatusOK
	}
	return c.buf.Write(b)
}
func (c *captureWriter) WriteHeader(code int) { c.code = code }

// dispatchAgent calls one of the agent endpoints in-process with the add-on's
// own token, so its results take exactly the LAN agent's path.
func (s *Server) dispatchAgent(r *http.Request, companyID, method, path string, body any) (int, []byte) {
	var rd *bytes.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	} else {
		rd = bytes.NewReader(nil)
	}
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	req, err := http.NewRequestWithContext(r.Context(), method, path+sep+"company_id="+url.QueryEscape(companyID), rd)
	if err != nil {
		return http.StatusInternalServerError, nil
	}
	req.Header.Set("Authorization", r.Header.Get("Authorization"))
	req.Header.Set("X-Company-ID", companyID)
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = r.RemoteAddr
	cw := &captureWriter{}
	s.Mux.ServeHTTP(cw, req)
	if cw.code == 0 {
		cw.code = http.StatusOK
	}
	return cw.code, cw.buf.Bytes()
}

// latestTDLVersion is the newest add-on build assigned to the company, and the
// newest one marked required ("" if none): older add-ons wait for that one.
func (s *Server) latestTDLVersion(ctx context.Context, companyID string) (latest, required string) {
	channel := "STABLE"
	_ = s.Store.WithTenantTx(ctx, companyID, func(tx pgx.Tx) error {
		_ = tx.QueryRow(ctx, `SELECT ota_channel FROM tenant_licenses
			WHERE tenant_licenses.company_id = $1
			ORDER BY created_at DESC LIMIT 1`, companyID).Scan(&channel)
		return nil
	})
	rows, err := s.Store.Pool.Query(ctx, `SELECT `+tcpCols+` FROM tcp_builds WHERE channel <> 'REVOKED' ORDER BY created_at DESC LIMIT 50`)
	if err != nil {
		return "", ""
	}
	defer rows.Close()
	var builds []tcpBuildDTO
	for rows.Next() {
		var b tcpBuildDTO
		if scanTCP(rows, &b) == nil {
			builds = append(builds, b)
		}
	}
	if b := selectTCPBuildForTenant(companyID, channel, builds); b != nil {
		latest = b.Version
	}
	for _, b := range builds {
		if b.Required && selectTCPBuildForTenant(companyID, channel, []tcpBuildDTO{b}) != nil && (required == "" || tdlver.Compare(b.Version, required) > 0) {
			required = b.Version
		}
	}
	return latest, required
}

// tdlAgentCompany identifies the company from the workspace code people already
// use to sign in (X-Workspace-Code), or an explicit X-Company-ID, and checks
// the agent token against it.
func tdlAgentCompany(s *Server, w http.ResponseWriter, r *http.Request) (string, bool) {
	companyID := strings.TrimSpace(r.Header.Get("X-Company-ID"))
	if companyID == "" {
		if code := strings.TrimSpace(r.Header.Get("X-Workspace-Code")); code != "" {
			_ = s.Store.Pool.QueryRow(r.Context(), `
				SELECT id::text FROM companies WHERE UPPER(workspace_code) = UPPER($1) OR UPPER(code) = UPPER($1) LIMIT 1
			`, code).Scan(&companyID)
		}
	}
	if companyID == "" {
		writeError(w, http.StatusUnauthorized, "unknown workspace code")
		return "", false
	}
	companyID, ok := s.resolveAgentCompany(r, companyID)
	if !ok {
		writeError(w, http.StatusUnauthorized, "invalid agent token for this workspace")
	}
	return companyID, ok
}

// GET /v1/tdl/sync/start?trigger=&config_version=&alter_id=&check_only=
// Headers: X-Company-ID, X-OrderBeat-TDL-Version, X-Tally-Company, X-Tally-Company-GUID.
// check_only=1 refreshes the version gate and settings without opening a run;
// the add-on calls it every minute so config changes apply promptly.
// wrongTallyCompany says why a sync from this Tally company is refused, or "".
// A workspace not yet linked to a Tally company accepts any.
func wrongTallyCompany(boundGUID, boundName, gotGUID, gotName string) string {
	boundGUID, gotGUID = strings.TrimSpace(boundGUID), strings.TrimSpace(gotGUID)
	if boundGUID == "" || strings.EqualFold(boundGUID, gotGUID) {
		return ""
	}
	if gotName == "" {
		gotName = "this Tally company"
	}
	return fmt.Sprintf("OrderBeat is linked to the Tally company %q, not %q. Select %q in Tally (F3) and sync again, or change the link in OrderBeat: Settings > Companies & FY.", boundName, gotName, boundName)
}

// decodeTDLBody reads a record the add-on sent. TallyPrime builds a request
// body from a report and sends a line's fields only when the line repeats over
// objects, so the record arrives as {"data":{"rec":[{...}]}}; plain JSON (older
// add-ons, tests) is read as it is.
func decodeTDLBody(r *http.Request, v any) error {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return err
	}
	var wrapped struct {
		Data struct {
			Rec []json.RawMessage `json:"rec"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &wrapped) == nil && len(wrapped.Data.Rec) > 0 {
		raw = wrapped.Data.Rec[0]
	}
	return json.Unmarshal(raw, v)
}

func (s *Server) handleTDLSyncStart(w http.ResponseWriter, r *http.Request) {
	companyID, ok := tdlAgentCompany(s, w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	have := strings.TrimSpace(r.Header.Get(tdlVersionHeader))
	if have == "" {
		have = strings.TrimSpace(q.Get("tdl_version"))
	}
	trigger := strings.ToUpper(strings.TrimSpace(q.Get("trigger")))
	if trigger != "MANUAL" {
		trigger = "TIMER"
	}
	alterID, _ := strconv.ParseInt(strings.TrimSpace(q.Get("alter_id")), 10, 64)
	checkOnly := q.Get("check_only") == "1" || strings.EqualFold(q.Get("check_only"), "yes")
	tallyCompany := strings.TrimSpace(r.Header.Get("X-Tally-Company"))
	if tallyCompany == "" {
		tallyCompany = strings.TrimSpace(q.Get("tally_company"))
	}
	tallyGUID := strings.TrimSpace(r.Header.Get("X-Tally-Company-GUID"))
	if tallyGUID == "" {
		tallyGUID = strings.TrimSpace(q.Get("company_guid"))
	}
	latest, required := s.latestTDLVersion(r.Context(), companyID)
	blocked, reason := tdlver.Gate(have, required)

	var st tdlSettings
	_ = s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
		st = loadTDLSettings(r.Context(), tx, companyID)
		return nil
	})
	cfg := tdlConfig{AutoSync: yesNo(st.AutoSync), IntervalMinutes: st.IntervalMinutes, PushToTally: yesNo(st.PushToTally),
		PullFromTally: yesNo(st.PullFromTally), OrderVoucherType: st.OrderVoucherType, ReceiptVoucherType: st.ReceiptVoucherType}
	if code, raw := s.dispatchAgent(r, companyID, http.MethodGet, "/v1/sync/agent/config", nil); code == http.StatusOK {
		var ac struct {
			Vch    string `json:"included_voucher_types_csv"`
			Ledger string `json:"included_ledger_groups_csv"`
			Stock  string `json:"included_stock_groups_csv"`
		}
		if json.Unmarshal(raw, &ac) == nil {
			cfg.IncludedVoucherTypes, cfg.IncludedLedgerGroups, cfg.IncludedStockGroups = ac.Vch, ac.Ledger, ac.Stock
		}
	}
	cfgVersion := cfg.version()

	resp := map[string]any{
		"blocked": "No", "block_reason": "", "tdl_version": have, "required_version": latest,
		"config_version": cfgVersion, "config_changed": yesNo(cfgVersion != strings.TrimSpace(q.Get("config_version"))),
		"config": cfg, "run_id": "", "message": "",
		"units_count": 0, "groups_count": 0, "masters_count": 0, "vouchers_count": 0,
		"ledger_from": 0, "item_from": 0, "voucher_from": 0, "sync_halted": "No", "halt_reason": "",
	}
	// Every time, not only when the settings change: "to" is today.
	resp["read_from"], resp["read_to"] = tallyReadPeriod(time.Now())
	// Flatten config too: TDL reads top-level fields most simply.
	cfgFlat, _ := json.Marshal(cfg)
	var cfgMap map[string]any
	_ = json.Unmarshal(cfgFlat, &cfgMap)
	for k, v := range cfgMap {
		resp["cfg_"+k] = v
	}
	// Only the linked Tally company may sync: Tally can have several open, and
	// the add-on works in whichever one is selected.
	if !blocked {
		var boundGUID, boundName string
		_ = s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
			return tx.QueryRow(r.Context(), `SELECT COALESCE(tally_company_guid,''), legal_name FROM companies WHERE id = $1`, companyID).Scan(&boundGUID, &boundName)
		})
		if reason = wrongTallyCompany(boundGUID, boundName, tallyGUID, tallyCompany); reason != "" {
			blocked = true
		}
	}
	if blocked {
		resp["blocked"], resp["block_reason"] = "Yes", reason
	}

	var plan tdlplan.Plan
	var halted bool
	var haltReason string
	if !blocked && !checkOnly && st.PushToTally {
		if code, raw := s.dispatchAgent(r, companyID, http.MethodGet, "/v1/sync/outbox/pending", nil); code == http.StatusOK {
			var ob tdlplan.Outbox
			if err := json.Unmarshal(raw, &ob); err == nil {
				plan = tdlplan.Build(ob, tdlplan.Settings{OrderVoucherType: st.OrderVoucherType, ReceiptVoucherType: st.ReceiptVoucherType,
					Invoices: tdlver.Compare(have, tdlplan.InvoiceVersion) >= 0}, time.Now())
				halted, haltReason = ob.SyncHalted, ob.HaltReason
			}
		}
	}
	if plan.Lines == nil {
		plan = tdlplan.Build(tdlplan.Outbox{}, tdlplan.Settings{}, time.Now())
	}
	planRaw, _ := json.Marshal(plan)

	err := s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `
			INSERT INTO tdl_clients (company_id, tdl_version, tally_company, tally_company_guid, last_alter_id, config_version, blocked_reason, required_version, last_seen_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,NOW())
			ON CONFLICT (company_id) DO UPDATE SET tdl_version = EXCLUDED.tdl_version, tally_company = EXCLUDED.tally_company,
			    tally_company_guid = EXCLUDED.tally_company_guid, last_alter_id = GREATEST(tdl_clients.last_alter_id, EXCLUDED.last_alter_id),
			    config_version = EXCLUDED.config_version, blocked_reason = EXCLUDED.blocked_reason,
			    required_version = EXCLUDED.required_version, last_seen_at = NOW()
		`, companyID, have, tallyCompany, tallyGUID, alterID, cfgVersion, reason, latest); err != nil {
			return err
		}
		if blocked || checkOnly {
			return nil
		}
		// One Tally runs the add-on per company: an unfinished earlier run was cut short.
		if _, err := tx.Exec(r.Context(), `
			UPDATE tdl_sync_runs SET status = 'ABANDONED', finished_at = NOW(), message = 'Tally stopped before the run finished'
			WHERE company_id = $1 AND status = 'RUNNING'
		`, companyID); err != nil {
			return err
		}
		var runID string
		if err := tx.QueryRow(r.Context(), `
			INSERT INTO tdl_sync_runs (company_id, trigger, tdl_version, plan) VALUES ($1,$2,$3,$4) RETURNING id::text
		`, companyID, trigger, have, planRaw).Scan(&runID); err != nil {
			return err
		}
		resp["run_id"] = runID
		rows, err := tx.Query(r.Context(), `SELECT stream_name, last_alter_id FROM sync_stream_watermarks WHERE company_id = $1`, companyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var name string
			var v int64
			if err := rows.Scan(&name, &v); err != nil {
				return err
			}
			switch name {
			case "LEDGER_PARTY":
				resp["ledger_from"] = v
			case "STOCK_ITEM":
				resp["item_from"] = v
			case "VCH_SALES_ORDER":
				resp["voucher_from"] = v
			}
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	resp["units_count"], resp["groups_count"] = len(plan.Units), len(plan.Groups)
	resp["masters_count"], resp["vouchers_count"] = len(plan.Masters), len(plan.Vouchers)
	if halted {
		resp["sync_halted"], resp["halt_reason"] = "Yes", haltReason
	}
	writeJSON(w, http.StatusOK, resp)
}

var errTDLRunClosed = errors.New("this sync run is no longer open; start a new one")

// loadTDLRun reads an open run's plan.
func (s *Server) loadTDLRun(ctx context.Context, companyID, runID string) (tdlplan.Plan, error) {
	var plan tdlplan.Plan
	err := s.Store.WithTenantTx(ctx, companyID, func(tx pgx.Tx) error {
		var raw []byte
		var status string
		if err := tx.QueryRow(ctx, `SELECT plan, status FROM tdl_sync_runs WHERE id = $1 AND company_id = $2`, runID, companyID).Scan(&raw, &status); err != nil {
			return errTDLRunClosed
		}
		if status != "RUNNING" {
			return errTDLRunClosed
		}
		return json.Unmarshal(raw, &plan)
	})
	return plan, err
}

// GET /v1/tdl/sync/runs/{run}/{list} and /vouchers/{txn}/{lines|ledgers}
func (s *Server) handleTDLRunList(list string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		companyID, ok := tdlAgentCompany(s, w, r)
		if !ok {
			return
		}
		plan, err := s.loadTDLRun(r.Context(), companyID, r.PathValue("run"))
		if err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		var items any
		switch list {
		case "units":
			items = plan.Units
		case "groups":
			items = plan.Groups
		case "masters":
			items = plan.Masters
		case "vouchers":
			items = plan.Vouchers
		case "lines":
			items = plan.Lines[r.PathValue("txn")]
		case "ledgers":
			items = plan.Ledgers[r.PathValue("txn")]
		}
		if items == nil {
			items = []any{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	}
}

func (s *Server) recordTDLEvent(ctx context.Context, companyID, runID, kind, ref, name, status, errText string) {
	_ = s.Store.WithTenantTx(ctx, companyID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO tdl_sync_events (company_id, run_id, kind, ref, name, status, error) VALUES ($1,$2,$3,$4,$5,$6,$7)
		`, companyID, runID, kind, ref, name, status, errText); err != nil {
			return err
		}
		col := "ok_count"
		switch {
		case kind == "INBOUND" && status == "SYNCED":
			col = "inbound_count"
		case status == "FAILED":
			col = "failed_count"
		case status != "SYNCED":
			return nil
		}
		_, err := tx.Exec(ctx, `UPDATE tdl_sync_runs SET `+col+` = `+col+` + 1 WHERE id = $1`, runID)
		return err
	})
}

// POST /v1/tdl/sync/runs/{run}/result
// {kind, ref, name, status: SYNCED|FAILED|SKIPPED, error, error_code, remote_id, alter_id, changed_at}
func (s *Server) handleTDLResult(w http.ResponseWriter, r *http.Request) {
	companyID, ok := tdlAgentCompany(s, w, r)
	if !ok {
		return
	}
	runID := r.PathValue("run")
	var in struct {
		Kind      string `json:"kind"`
		Ref       string `json:"ref"`
		Name      string `json:"name"`
		Status    string `json:"status"`
		Error     string `json:"error"`
		ErrorCode string `json:"error_code"`
		RemoteID  string `json:"remote_id"`
		AlterID   string `json:"alter_id"`
		ChangedAt string `json:"changed_at"`
	}
	if err := decodeTDLBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if _, err := s.loadTDLRun(r.Context(), companyID, runID); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	kind := strings.ToUpper(strings.TrimSpace(in.Kind))
	status := strings.ToUpper(strings.TrimSpace(in.Status))
	if status != "SYNCED" && status != "SKIPPED" {
		status = "FAILED"
	}
	errText := strings.TrimSpace(in.Error)
	if status == "FAILED" && errText == "" {
		errText = "Tally did not accept this record"
	}
	alterID, _ := strconv.ParseInt(strings.TrimSpace(in.AlterID), 10, 64)
	stop := false
	message := ""
	switch kind {
	case "VOUCHER":
		ackStatus := "SYNCED"
		if status == "FAILED" {
			ackStatus = "FAILED_DLQ"
		}
		remote := strings.TrimSpace(in.RemoteID)
		if remote == "" {
			remote = in.Ref
		}
		if status != "SKIPPED" {
			code, raw := s.dispatchAgent(r, companyID, http.MethodPost, "/v1/sync/outbox/"+url.PathEscape(in.Ref)+"/ack", map[string]any{
				"company_id": companyID, "status": ackStatus, "remote_id": remote, "alter_id": alterID,
				"error_code": in.ErrorCode, "error_detail": errText,
			})
			var res struct {
				SyncHalted bool   `json:"sync_halted"`
				Error      string `json:"error"`
			}
			_ = json.Unmarshal(raw, &res)
			if code >= 400 {
				message = "OrderBeat could not record this voucher: " + res.Error
			}
			stop = res.SyncHalted
		}
	case "LEDGER", "STOCK_ITEM":
		if status != "SKIPPED" {
			code, raw := s.dispatchAgent(r, companyID, http.MethodPost, "/v1/sync/masters/ack", map[string]any{
				"company_id": companyID, "kind": kind, "id": in.Ref, "status": map[bool]string{true: "SYNCED", false: "FAILED"}[status == "SYNCED"],
				"remote_id": in.RemoteID, "error_detail": errText, "changed_at": in.ChangedAt,
			})
			if code >= 400 {
				var res struct {
					Error string `json:"error"`
				}
				_ = json.Unmarshal(raw, &res)
				message = "OrderBeat could not record this master: " + res.Error
			}
		}
	case "UNIT", "STOCK_GROUP":
		// Logged only: OrderBeat learns units back from Tally's next unit import.
	default:
		writeError(w, http.StatusBadRequest, "kind must be UNIT, STOCK_GROUP, LEDGER, STOCK_ITEM or VOUCHER")
		return
	}
	if status == "SYNCED" {
		errText = ""
	}
	s.recordTDLEvent(r.Context(), companyID, runID, kind, in.Ref, in.Name, status, errText)
	writeJSON(w, http.StatusOK, map[string]any{"ok": "Yes", "stop": yesNo(stop), "message": message})
}

// tdlNum reads a Tally number that may carry text ("5,000.00 Dr", "-12").
func tdlNum(s string) (float64, bool) {
	s = strings.TrimSpace(strings.ReplaceAll(s, ",", ""))
	neg := false
	if f := strings.Fields(s); len(f) > 1 {
		neg = strings.EqualFold(f[1], "Dr")
		s = f[0]
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	if neg {
		v = -v
	}
	return v, true
}

// POST /v1/tdl/sync/runs/{run}/inbound — one record changed in Tally, flat text fields.
func (s *Server) handleTDLInbound(w http.ResponseWriter, r *http.Request) {
	companyID, ok := tdlAgentCompany(s, w, r)
	if !ok {
		return
	}
	runID := r.PathValue("run")
	var in map[string]any
	if err := decodeTDLBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if _, err := s.loadTDLRun(r.Context(), companyID, runID); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	str := func(k string) string { return snapStr(in, k) }
	kind := strings.ToUpper(str("kind"))
	stream := tdlplan.InboundStream(kind, str("voucher_type"))
	if stream == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": "Yes", "stop": "No", "skipped": "Yes"})
		return
	}
	alterID, _ := strconv.ParseInt(str("alter_id"), 10, 64)
	snap := map[string]any{}
	for _, k := range []string{"name", "parent", "phone", "gstin", "state_name", "hsn_code", "base_units", "alt_units", "voucher_number", "party_name", "date"} {
		if v := str(k); v != "" {
			snap[k] = v
		}
	}
	if v := str("parent"); v != "" && kind == "STOCK_ITEM" {
		snap["stock_group"] = v
	}
	for _, k := range []string{"credit_limit", "closing_balance", "denominator", "conversion", "net_amount", "gst_rate"} {
		if v, ok := tdlNum(str(k)); ok && str(k) != "" {
			snap[k] = v
		}
	}
	// Tally's standard price reads "450.00/bag": the rate per base unit, as the
	// connector takes it. A blank must not wipe ours.
	if p, _, _ := strings.Cut(str("standard_price"), "/"); kind == "STOCK_ITEM" && strings.TrimSpace(p) != "" {
		if v, ok := tdlNum(p); ok {
			snap["wholesale_rate"] = v
		}
	}
	// Switchable standard fields: the add-on always sends what it has, and only
	// those the company switched on are kept (tally_fields.go).
	fields := map[string]any{}
	entity := map[string]string{"LEDGER": "CUSTOMER", "STOCK_ITEM": "ITEM"}[kind]
	for _, d := range stdTallyFields {
		if v := str("f_" + d.Key); v != "" && d.Entity == entity {
			fields["std."+d.Entity+"."+d.Key] = v
		}
	}
	// Custom fields, read through the company's own fields file (tally_addon_file.go).
	for k := range in {
		if id, ok := strings.CutPrefix(k, "c_"); ok && entity != "" {
			if v := str(k); v != "" {
				fields[id] = v
			}
		}
	}
	// Order fields, through the same file: o_<id>=value|~|...
	if kind == "VOUCHER" {
		for _, part := range strings.Split(str("extras"), "|~|") {
			if k, v, ok := strings.Cut(part, "="); ok && strings.HasPrefix(k, "o_") && strings.TrimSpace(v) != "" {
				fields[strings.TrimPrefix(k, "o_")] = strings.TrimSpace(v)
			}
		}
	}
	if len(fields) > 0 {
		snap["fields"] = fields
	}
	remote := str("txn_id")
	if remote == "" {
		remote = str("guid")
	}
	netAmt, _ := tdlNum(str("net_amount"))
	code, raw := s.dispatchAgent(r, companyID, http.MethodPost, "/v1/sync/pull", map[string]any{
		"company_id": companyID, "stream_name": stream, "tally_remote_id": remote, "tally_alter_id": alterID,
		"tally_net_amount": netAmt, "tally_snapshot": snap,
	})
	var res struct {
		SyncHalted bool   `json:"sync_halted"`
		HaltReason string `json:"halt_reason"`
		Error      string `json:"error"`
	}
	_ = json.Unmarshal(raw, &res)
	status, errText, stop := "SYNCED", "", false
	if code >= 400 || res.SyncHalted {
		status, stop = "FAILED", true
		errText = res.HaltReason
		if errText == "" {
			errText = res.Error
		}
	}
	s.recordTDLEvent(r.Context(), companyID, runID, "INBOUND", remote, stream+": "+snapStr(snap, "name", "voucher_number"), status, errText)
	// Every key always: TallyPrime cannot test a key the answer leaves out.
	writeJSON(w, http.StatusOK, map[string]any{"ok": yesNo(status == "SYNCED"), "stop": yesNo(stop), "skipped": "No", "message": errText})
}

// POST /v1/tdl/sync/runs/{run}/finish {message, alter_id}
func (s *Server) handleTDLFinish(w http.ResponseWriter, r *http.Request) {
	companyID, ok := tdlAgentCompany(s, w, r)
	if !ok {
		return
	}
	var in struct {
		Message string `json:"message"`
		AlterID string `json:"alter_id"`
	}
	_ = decodeTDLBody(r, &in)
	alterID, _ := strconv.ParseInt(strings.TrimSpace(in.AlterID), 10, 64)
	var status string
	var okN, failN, inN int
	err := s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
		if err := tx.QueryRow(r.Context(), `
			UPDATE tdl_sync_runs SET finished_at = NOW(), message = $3,
			    status = CASE WHEN failed_count > 0 AND (ok_count + inbound_count) > 0 THEN 'PARTIAL'
			                  WHEN failed_count > 0 THEN 'FAILED' ELSE 'OK' END
			WHERE id = $1 AND company_id = $2 AND status = 'RUNNING'
			RETURNING status, ok_count, failed_count, inbound_count
		`, r.PathValue("run"), companyID, strings.TrimSpace(in.Message)).Scan(&status, &okN, &failN, &inN); err != nil {
			return errTDLRunClosed
		}
		_, err := tx.Exec(r.Context(), `UPDATE tdl_clients SET last_alter_id = GREATEST(last_alter_id, $2), last_seen_at = NOW() WHERE company_id = $1`, companyID, alterID)
		return err
	})
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": status, "ok_count": okN, "failed_count": failN, "inbound_count": inN})
}

// ---- Back office: what the add-on is doing, and its settings ----

// GET /v1/tdl/overview
func (s *Server) handleTDLOverview(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	type runDTO struct {
		ID           string `json:"id"`
		Trigger      string `json:"trigger"`
		TDLVersion   string `json:"tdl_version"`
		Status       string `json:"status"`
		OKCount      int    `json:"ok_count"`
		FailedCount  int    `json:"failed_count"`
		InboundCount int    `json:"inbound_count"`
		Message      string `json:"message"`
		StartedAt    string `json:"started_at"`
		FinishedAt   string `json:"finished_at"`
	}
	type clientDTO struct {
		TDLVersion      string `json:"tdl_version"`
		TallyCompany    string `json:"tally_company"`
		LastAlterID     int64  `json:"last_alter_id"`
		ConfigVersion   string `json:"config_version"`
		BlockedReason   string `json:"blocked_reason"`
		RequiredVersion string `json:"required_version"`
		LastSeenAt      string `json:"last_seen_at"`
	}
	var client *clientDTO
	var st tdlSettings
	runs := []runDTO{}
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		st = loadTDLSettings(r.Context(), tx, claims.CompanyID)
		var c clientDTO
		if err := tx.QueryRow(r.Context(), `
			SELECT tdl_version, tally_company, last_alter_id, config_version, blocked_reason, required_version, last_seen_at::text
			FROM tdl_clients WHERE company_id = $1
		`, claims.CompanyID).Scan(&c.TDLVersion, &c.TallyCompany, &c.LastAlterID, &c.ConfigVersion, &c.BlockedReason, &c.RequiredVersion, &c.LastSeenAt); err == nil {
			client = &c
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		rows, err := tx.Query(r.Context(), `
			SELECT id::text, trigger, tdl_version, status, ok_count, failed_count, inbound_count, message, started_at::text, COALESCE(finished_at::text,'')
			FROM tdl_sync_runs WHERE company_id = $1 ORDER BY started_at DESC LIMIT 30
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var d runDTO
			if err := rows.Scan(&d.ID, &d.Trigger, &d.TDLVersion, &d.Status, &d.OKCount, &d.FailedCount, &d.InboundCount, &d.Message, &d.StartedAt, &d.FinishedAt); err != nil {
				return err
			}
			runs = append(runs, d)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	latest, _ := s.latestTDLVersion(r.Context(), claims.CompanyID)
	writeJSON(w, http.StatusOK, map[string]any{
		"client": client, "settings": st, "latest_version": latest, "runs": runs,
	})
}

// GET /v1/tdl/runs/{run}/events
func (s *Server) handleTDLRunEvents(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	type evDTO struct {
		Kind   string `json:"kind"`
		Ref    string `json:"ref"`
		Name   string `json:"name"`
		Status string `json:"status"`
		Error  string `json:"error"`
		At     string `json:"at"`
	}
	out := []evDTO{}
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT kind, ref, name, status, error, at::text FROM tdl_sync_events
			WHERE company_id = $1 AND run_id = $2 ORDER BY at LIMIT 1000
		`, claims.CompanyID, r.PathValue("run"))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e evDTO
			if err := rows.Scan(&e.Kind, &e.Ref, &e.Name, &e.Status, &e.Error, &e.At); err != nil {
				return err
			}
			out = append(out, e)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": out})
}

// PUT /v1/tdl/settings
func (s *Server) handleTDLSettingsPut(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var in tdlSettings
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	in.OrderVoucherType = strings.TrimSpace(in.OrderVoucherType)
	in.ReceiptVoucherType = strings.TrimSpace(in.ReceiptVoucherType)
	if in.IntervalMinutes < 1 || in.IntervalMinutes > 1440 {
		writeError(w, http.StatusBadRequest, "interval_minutes must be between 1 and 1440")
		return
	}
	if in.OrderVoucherType == "" || in.ReceiptVoucherType == "" {
		writeError(w, http.StatusBadRequest, "order and receipt voucher types are required")
		return
	}
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `
			INSERT INTO tdl_settings (company_id, auto_sync, interval_minutes, push_to_tally, pull_from_tally, order_voucher_type, receipt_voucher_type, updated_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,NOW())
			ON CONFLICT (company_id) DO UPDATE SET auto_sync = EXCLUDED.auto_sync, interval_minutes = EXCLUDED.interval_minutes,
			    push_to_tally = EXCLUDED.push_to_tally, pull_from_tally = EXCLUDED.pull_from_tally,
			    order_voucher_type = EXCLUDED.order_voucher_type, receipt_voucher_type = EXCLUDED.receipt_voucher_type, updated_at = NOW()
		`, claims.CompanyID, in.AutoSync, in.IntervalMinutes, in.PushToTally, in.PullFromTally, in.OrderVoucherType, in.ReceiptVoucherType)
		return err
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": in})
}

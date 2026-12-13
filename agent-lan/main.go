package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
)

type Config struct {
	TallyHTTPURL    string
	CloudBaseURL    string
	CompanyID       string
	CompanyName     string
	CompanyGUID     string
	AgentToken      string
	TDLDir          string
	TDLPublicKeyB64 string
	Dev             bool
	PollInterval    time.Duration
	HTTPClient      *http.Client
}

type OutboxLine struct {
	LineNo     int     `json:"line_no"`
	SKU        string  `json:"sku"`
	ItemName   string  `json:"item_name"`
	Boxes      int     `json:"boxes"`
	LoosePcs   int     `json:"loose_pcs"`
	FreeBoxes  int     `json:"free_boxes"`
	UnitRate   float64 `json:"unit_rate"`
	GSTRate    float64 `json:"gst_rate"`
	CGSTAmount float64 `json:"cgst_amount"`
	SGSTAmount float64 `json:"sgst_amount"`
	IGSTAmount float64 `json:"igst_amount"`
	LineTotal  float64 `json:"line_total"`
	// Set by servers that know item units; preferred over the box fields.
	TallyQty      string  `json:"tally_qty"`
	TallyBilled   string  `json:"tally_billed_qty"`
	TallyRate     float64 `json:"tally_rate"`
	TallyRateUnit string  `json:"tally_rate_unit"`
	// The godowns and batches the goods are from; none means Tally's main one.
	Batches []OutboxBatch `json:"batches"`
}

// OutboxBatch is the part of a line from one batch in one godown.
type OutboxBatch struct {
	Godown      string  `json:"godown"`
	Batch       string  `json:"batch"`
	TallyQty    string  `json:"tally_qty"`
	TallyBilled string  `json:"tally_billed_qty"`
	Amount      float64 `json:"amount"`
}

type OutboxVoucher struct {
	AppSyncTxnID  string        `json:"app_sync_txn_id"`
	VoucherType   string        `json:"voucher_type"`
	VoucherNumber string        `json:"voucher_number"`
	VoucherDate   string        `json:"voucher_date"`
	PartyName     string        `json:"party_name"`
	GrossAmount   float64       `json:"gross_amount"`
	TaxAmount     float64       `json:"tax_amount"`
	NetAmount     float64       `json:"net_amount"`
	CGSTTotal     float64       `json:"cgst_total"`
	SGSTTotal     float64       `json:"sgst_total"`
	IGSTTotal     float64       `json:"igst_total"`
	PaymentMode   string        `json:"payment_mode"`
	AgstRefNumber string        `json:"agst_ref_number"`
	Narration     string        `json:"narration"`
	TallyType     string        `json:"tally_voucher_type"` // invoices: the Sales voucher type to use
	OrderNumber   string        `json:"order_number"`
	InvoiceNumber string        `json:"invoice_number"` // credit notes: the invoice taken back
	OrderDate     string        `json:"order_date"`
	DueDate       string        `json:"due_date"`
	PartyGSTIN    string        `json:"party_gstin"`
	PartyState    string        `json:"party_state"`
	Godown        string        `json:"godown"` // the one the company usually sells from
	Fields        []OutboxField `json:"fields"` // the company's own order fields
	Lines         []OutboxLine  `json:"lines"`
}

// loadConfig reads the agent's settings. Outside AGENT_DEV=1 there are no demo
// defaults: a missing company, token or cloud URL stops the agent at start-up.
func loadConfig() Config {
	dev := os.Getenv("AGENT_DEV") == "1"
	def := func(key, devFallback string) string {
		if dev {
			return getenvDefault(key, devFallback)
		}
		return strings.TrimSpace(os.Getenv(key))
	}
	return Config{
		TallyHTTPURL:    getenvDefault("TALLY_HTTP_URL", "http://127.0.0.1:9000"),
		CloudBaseURL:    strings.TrimRight(def("CLOUD_API_URL", "http://127.0.0.1:8080"), "/"),
		CompanyID:       def("COMPANY_ID", "00000000-0000-0000-0000-000000000001"),
		CompanyName:     def("TALLY_COMPANY_NAME", "Acme Distribution Pvt Ltd"),
		CompanyGUID:     def("TALLY_COMPANY_GUID", "ACME-GUID-2627"),
		AgentToken:      def("AGENT_LAN_TOKEN", "dev-lan-token"),
		TDLDir:          getenvDefault("TDL_INSTALL_DIR", "./tdl-ota"),
		TDLPublicKeyB64: os.Getenv("TDL_PUBLIC_KEY_B64"),
		PollInterval:    10 * time.Second,
		HTTPClient:      &http.Client{Timeout: 15 * time.Second},
		Dev:             dev,
	}
}

// validateConfig reports settings that are missing or unsafe for a real install.
func validateConfig(c Config) error {
	var missing []string
	for name, v := range map[string]string{
		"CLOUD_API_URL": c.CloudBaseURL, "COMPANY_ID": c.CompanyID, "AGENT_LAN_TOKEN": c.AgentToken,
		"TALLY_COMPANY_NAME": c.CompanyName, "TALLY_COMPANY_GUID": c.CompanyGUID,
	} {
		if v == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return fmt.Errorf("missing required settings: %s", strings.Join(missing, ", "))
	}
	if !c.Dev {
		if !strings.HasPrefix(c.CloudBaseURL, "https://") {
			return errors.New("CLOUD_API_URL must use https:// (set AGENT_DEV=1 only for local testing)")
		}
		if c.AgentToken == "dev-lan-token" {
			return errors.New("AGENT_LAN_TOKEN is the dev token; generate a real agent key in Admin")
		}
	}
	return nil
}

func getenvDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func payloadHash(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:12]
}

func pingTally(cfg Config) error {
	req, err := http.NewRequest(http.MethodPost, cfg.TallyHTTPURL, bytes.NewBufferString(BuildCompanyInfoXML()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "text/xml")
	resp, err := cfg.HTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("tally unreachable at %s: %w", cfg.TallyHTTPURL, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return fmt.Errorf("tally returned HTTP %d", resp.StatusCode)
	}
	if mismatch := CheckCompanyInfo(raw, cfg.CompanyName, cfg.CompanyGUID); mismatch != "" {
		reportSyncHalt(cfg, "COMPANY_GUID_MISMATCH", mismatch, "COMPANY_GUID_MISMATCH")
		return fmt.Errorf("%s", mismatch)
	}
	return nil
}

func reportSyncHalt(cfg Config, code, detail, source string) {
	body, _ := json.Marshal(map[string]any{
		"company_id":   cfg.CompanyID,
		"error_code":   code,
		"error_detail": detail,
		"source":       source,
	})
	req, err := http.NewRequest(http.MethodPost, cfg.CloudBaseURL+"/v1/sync/halt", bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+cfg.AgentToken)
	req.Header.Set("X-Company-ID", cfg.CompanyID)
	if resp, err := cfg.HTTPClient.Do(req); err == nil {
		_ = resp.Body.Close()
	}
}

func sendHeartbeat(cfg Config, alterID int64) {
	bodyMap := map[string]any{
		"company_id":    cfg.CompanyID,
		"company_guid":  cfg.CompanyGUID,
		"last_alter_id": alterID,
		"timestamp":     time.Now().UTC().Format(time.RFC3339),
	}
	raw, _ := json.Marshal(bodyMap)
	req, err := http.NewRequest(http.MethodPost, cfg.CloudBaseURL+"/v1/sync/heartbeat", bytes.NewReader(raw))
	if err != nil {
		log.Printf("heartbeat build error: %v", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+cfg.AgentToken)
	req.Header.Set("X-Company-ID", cfg.CompanyID)
	req.Header.Set("X-Payload-Hash", payloadHash(raw))
	resp, err := cfg.HTTPClient.Do(req)
	if err != nil {
		log.Printf("heartbeat failed (will retry next cycle): %v", err)
		return
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
}

type outboxFetchResult struct {
	Items          []OutboxVoucher   `json:"items"`
	Masters        []OutboxMaster    `json:"masters"`
	LedgerMappings map[string]string `json:"ledger_mappings"`
	SyncHalted     bool              `json:"sync_halted"`
	HaltReason     string            `json:"halt_reason"`
	HaltSource     string            `json:"halt_source"`
}

func fetchPendingOutbox(cfg Config) (outboxFetchResult, error) {
	var res outboxFetchResult
	u := fmt.Sprintf("%s/v1/sync/outbox/pending?company_id=%s", cfg.CloudBaseURL, url.QueryEscape(cfg.CompanyID))
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return res, err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.AgentToken)
	req.Header.Set("X-Company-ID", cfg.CompanyID)
	resp, err := cfg.HTTPClient.Do(req)
	if err != nil {
		return res, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return res, fmt.Errorf("outbox fetch HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return res, err
	}
	return res, nil
}

type agentSyncConfig struct {
	IncludedGroups struct {
		SalesVch   []string `json:"salesVch"`
		ReceiptVch []string `json:"receiptVch"`
		Ledger     []string `json:"ledger"`
		Stock      []string `json:"stock"`
		Godown     []string `json:"godown"`
	} `json:"included_groups"`
	HistoryImport *historyImportReq `json:"history_import"`
	TallyFields   tallyFieldsConfig `json:"tally_fields"`
	TrackBatches  bool              `json:"track_batches"`
	// The period to ask Tally for, decided by OrderBeat (period.go).
	ReadFrom string `json:"read_from"`
	ReadTo   string `json:"read_to"`
}

func fetchSyncConfig(cfg Config) agentSyncConfig {
	var out agentSyncConfig
	u := fmt.Sprintf("%s/v1/sync/agent/config?reads=2&company_id=%s", cfg.CloudBaseURL, url.QueryEscape(cfg.CompanyID))
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return out
	}
	req.Header.Set("Authorization", "Bearer "+cfg.AgentToken)
	req.Header.Set("X-Company-ID", cfg.CompanyID)
	resp, err := cfg.HTTPClient.Do(req)
	if err != nil || resp.StatusCode >= 400 {
		if resp != nil {
			_ = resp.Body.Close()
		}
		return out
	}
	defer resp.Body.Close()
	_ = json.NewDecoder(resp.Body).Decode(&out)
	setServerPeriod(out.ReadFrom, out.ReadTo)
	return out
}

func matchesIncludedGroup(group string, allowed []string) bool {
	if len(allowed) == 0 || strings.TrimSpace(group) == "" {
		return true
	}
	for _, a := range allowed {
		if strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(group)) {
			return true
		}
	}
	return false
}

func fetchWatermarks(cfg Config) map[string]int64 {
	u := fmt.Sprintf("%s/v1/sync/agent/watermarks?company_id=%s", cfg.CloudBaseURL, url.QueryEscape(cfg.CompanyID))
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil
	}
	req.Header.Set("Authorization", "Bearer "+cfg.AgentToken)
	req.Header.Set("X-Company-ID", cfg.CompanyID)
	resp, err := cfg.HTTPClient.Do(req)
	if err != nil || resp.StatusCode >= 400 {
		if resp != nil {
			_ = resp.Body.Close()
		}
		return nil
	}
	defer resp.Body.Close()
	var res struct {
		Watermarks map[string]int64 `json:"watermarks"`
	}
	if json.NewDecoder(resp.Body).Decode(&res) != nil {
		return nil
	}
	return res.Watermarks
}

func pushVoucherToTally(cfg Config, v OutboxVoucher, mappings map[string]string, nextAlterID int64) (remoteID string, alterID int64, lineErr string, err error) {
	xmlPayload := BuildImportVoucherXML(v, cfg.CompanyName, mappings)
	req, err := http.NewRequest(http.MethodPost, cfg.TallyHTTPURL, bytes.NewBufferString(xmlPayload))
	if err != nil {
		return "", 0, "", err
	}
	req.Header.Set("Content-Type", "text/xml")
	resp, err := cfg.HTTPClient.Do(req)
	if err != nil {
		return "", 0, "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", 0, "", err
	}
	if resp.StatusCode >= 400 {
		return "", 0, "", fmt.Errorf("tally HTTP %d", resp.StatusCode)
	}
	return ParseTallyImportResponse(raw, v.AppSyncTxnID, nextAlterID)
}

func ackOutbox(cfg Config, txnID, status, remoteID string, alterID int64, errCode, errDetail string, tallyNumber ...string) error {
	body := map[string]any{
		"company_id":   cfg.CompanyID,
		"status":       status,
		"remote_id":    remoteID,
		"alter_id":     alterID,
		"error_code":   errCode,
		"error_detail": errDetail,
	}
	if len(tallyNumber) > 0 && tallyNumber[0] != "" {
		body["tally_number"] = tallyNumber[0]
	}
	raw, _ := json.Marshal(body)
	u := fmt.Sprintf("%s/v1/sync/outbox/%s/ack", cfg.CloudBaseURL, url.PathEscape(txnID))
	req, err := http.NewRequest(http.MethodPost, u, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+cfg.AgentToken)
	req.Header.Set("X-Company-ID", cfg.CompanyID)
	resp, err := cfg.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode >= 400 {
		return fmt.Errorf("ack HTTP %d", resp.StatusCode)
	}
	return nil
}

func runSyncCycle(cfg Config, alterID *int64) {
	if err := pingTally(cfg); err != nil {
		log.Printf("[AGENT_LAN] Tally poll skipped: %v", err)
		sendHeartbeat(cfg, *alterID)
		return
	}
	sendHeartbeat(cfg, *alterID)

	outboxRes, err := fetchPendingOutbox(cfg)
	if err != nil {
		log.Printf("[AGENT_LAN] Outbox fetch failed: %v", err)
		return
	}
	// Customers and items created in OrderBeat go first: orders that use them are
	// only released by the server once they exist in Tally.
	if len(outboxRes.Masters) > 0 && !pushMasters(cfg, outboxRes.Masters) {
		return
	}
	if outboxRes.SyncHalted {
		log.Printf("[AGENT_LAN] SYNC HALTED (%s): %s — Resolve in Sync Center UI before voucher sync can resume", outboxRes.HaltSource, outboxRes.HaltReason)
		// Only pull read-only master ledgers/items while halted so newly created Tally ledgers can self-heal
		watermarks := fetchWatermarks(cfg)
		pullTallyDeltas(cfg, watermarks, alterID, true)
		return
	}
	for _, v := range outboxRes.Items {
		*alterID += 1
		remoteID, resAlter, lineErr, pushErr := pushVoucherToTally(cfg, v, outboxRes.LedgerMappings, *alterID)
		if pushErr != nil {
			log.Printf("[AGENT_LAN] Tally push transient error for %s: %v — halting outbox batch", v.AppSyncTxnID, pushErr)
			return
		}
		if lineErr != "" {
			_ = ackOutbox(cfg, v.AppSyncTxnID, "FAILED_DLQ", "", 0, "TALLY_LINEERROR", lineErr)
			log.Printf("[AGENT_LAN] SYNC HALTED — Voucher %s rejected by Tally (%s). Customer must resolve in UI.", v.AppSyncTxnID, lineErr)
			return
		}
		// Tally's answer names no id, and may have numbered it itself.
		number := ""
		if guid, n := savedVoucher(cfg, resAlter); guid != "" {
			remoteID, number = guid, n
			if n != v.VoucherNumber {
				log.Printf("[AGENT_LAN] Voucher %s saved in Tally as number %s, not %s", v.AppSyncTxnID, n, v.VoucherNumber)
			}
		}
		if err := ackOutbox(cfg, v.AppSyncTxnID, "SYNCED", remoteID, resAlter, "", "", number); err != nil {
			log.Printf("[AGENT_LAN] Outbox ack error for %s: %v", v.AppSyncTxnID, err)
		} else {
			log.Printf("[AGENT_LAN] Voucher %s -> SYNCED remote_id=%s alter_id=%d", v.AppSyncTxnID, remoteID, resAlter)
		}
	}

	// Inbound Tally delta export (parties, items, vouchers) -> Cloud /v1/sync/pull
	watermarks := fetchWatermarks(cfg)
	pullTallyDeltas(cfg, watermarks, alterID, false)
}

func postSyncPullBatch(cfg Config, items []map[string]any) bool {
	halted, _ := postPull(cfg, items)
	return halted
}

// postPull sends records to OrderBeat. halted means sync must stop; err means
// these records did not go through.
func postPull(cfg Config, items []map[string]any) (halted bool, err error) {
	if len(items) == 0 {
		return false, nil
	}
	body, _ := json.Marshal(map[string]any{
		"company_id": cfg.CompanyID,
		"items":      items,
	})
	pReq, _ := http.NewRequest(http.MethodPost, cfg.CloudBaseURL+"/v1/sync/pull", bytes.NewReader(body))
	pReq.Header.Set("Content-Type", "application/json")
	pReq.Header.Set("Authorization", "Bearer "+cfg.AgentToken)
	pReq.Header.Set("X-Company-ID", cfg.CompanyID)
	pResp, pErr := cfg.HTTPClient.Do(pReq)
	if pErr != nil {
		return false, pErr
	}
	defer pResp.Body.Close()
	var res struct {
		SyncHalted bool   `json:"sync_halted"`
		HaltReason string `json:"halt_reason"`
	}
	_ = json.NewDecoder(pResp.Body).Decode(&res)
	if pResp.StatusCode == http.StatusConflict || res.SyncHalted {
		log.Printf("[AGENT_LAN] PULL HALTED: %s", res.HaltReason)
		return true, nil
	}
	if pResp.StatusCode >= 400 {
		return false, fmt.Errorf("pull HTTP %d", pResp.StatusCode)
	}
	return false, nil
}

func queryTallyXML(cfg Config, xmlBody string) ([]byte, error) {
	return postTallyXML(cfg, withPeriod(cfg, xmlBody))
}

func postTallyXML(cfg Config, xmlBody string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodPost, cfg.TallyHTTPURL, bytes.NewBufferString(xmlBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "text/xml")
	// The first read of a big company takes Tally a while.
	resp, err := (&http.Client{Timeout: 3 * time.Minute}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	return cleanTallyXML(raw), err
}

func streamStartAlterID(watermarks map[string]int64, stream string, fallback int64) int64 {
	if watermarks != nil {
		if v, ok := watermarks[stream]; ok && v > 0 {
			return v
		}
	}
	return fallback
}

func pullTallyDeltas(cfg Config, watermarks map[string]int64, alterID *int64, mastersOnly bool) {
	syncCfg := fetchSyncConfig(cfg)
	tf := syncCfg.TallyFields
	resyncDone := map[string]string{}

	// 1. LEDGER_PARTY deltas
	if raw, err := queryTallyXML(cfg, BuildExportLedgerDeltaXML(tf.resyncStart("LEDGER_PARTY", streamStartAlterID(watermarks, "LEDGER_PARTY", 0)), cfg.CompanyName, extraFetch(tf.Fields, "CUSTOMER"), debtorsOnly(syncCfg.IncludedGroups.Ledger))); err == nil {
		if tErr := CheckTallyExportError(raw); tErr != "" {
			reportSyncHalt(cfg, "TALLY_EXPORT_ERROR", tErr, "TALLY_TO_CLOUD")
			return
		}
		if ledgers, pErr := ParseTallyLedgerExportResponse(raw); pErr == nil {
			batch := make([]map[string]any, 0, len(ledgers))
			for _, l := range ledgers {
				if l.AlterID > *alterID {
					*alterID = l.AlterID
				}
				if debtorsOnly(syncCfg.IncludedGroups.Ledger) == "" && !matchesIncludedGroup(l.Parent, syncCfg.IncludedGroups.Ledger) {
					continue
				}
				snap := map[string]any{
					"name":         l.Name,
					"parent":       l.Parent,
					"phone":        l.phone(),
					"gstin":        l.gstin(),
					"state_name":   l.state(),
					"credit_limit": math.Abs(TallyNumber(l.CreditLimit)),
					"fields":       extraValues(tf.Fields, "CUSTOMER", l.Rest),
				}
				for _, f := range tf.Fields {
					if f.Entity != "CUSTOMER" || f.Custom {
						continue
					}
					// Blank is left out: Tally may simply not have said.
					v := map[string]string{"ADDRESS": strings.Join(l.address(), "\n"), "PINCODE": l.pincode()}[f.Tag]
					if f.Tag == "ADDRESS" || f.Tag == "PINCODE" {
						delete(snap["fields"].(map[string]any), f.ID)
					}
					if v != "" {
						snap["fields"].(map[string]any)[f.ID] = v
					}
				}
				if l.ClosingBalance != nil {
					snap["closing_balance"] = TallyAmount(*l.ClosingBalance)
				}
				batch = append(batch, map[string]any{
					"company_id":      cfg.CompanyID,
					"stream_name":     "LEDGER_PARTY",
					"tally_remote_id": l.GUID,
					"tally_alter_id":  l.AlterID,
					"tally_snapshot":  snap,
				})
			}
			sent, stop := postMasterBatches(cfg, batch)
			if stop {
				return
			}
			if t := tf.Resync["LEDGER_PARTY"]; t != "" && sent {
				resyncDone["LEDGER_PARTY"] = t
			}
		}
	}

	// 2a. UNIT masters (full list; needed before items so compound units resolve).
	// A failure here is not fatal: items still sync with their base unit only.
	if raw, err := queryTallyXML(cfg, BuildExportUnitXML(cfg.CompanyName)); err == nil && CheckTallyExportError(raw) == "" {
		if tallyUnits, pErr := ParseTallyUnitExportResponse(raw); pErr == nil && len(tallyUnits) > 0 {
			batch := make([]map[string]any, 0, len(tallyUnits))
			for _, u := range tallyUnits {
				if strings.TrimSpace(u.Name) == "" {
					continue
				}
				batch = append(batch, map[string]any{
					"company_id":      cfg.CompanyID,
					"stream_name":     "UNIT",
					"tally_remote_id": u.GUID,
					"tally_alter_id":  u.AlterID,
					"tally_snapshot": map[string]any{
						"name":        strings.TrimSpace(u.Name),
						"is_simple":   u.IsSimpleUnit == "" || TallyYes(u.IsSimpleUnit),
						"first_unit":  tallyUnit(u.BaseUnits),
						"second_unit": tallyUnit(u.AdditionalUnits),
						"conversion":  TallyNumber(u.Conversion),
					},
				})
			}
			if postSyncPullBatch(cfg, batch) {
				return
			}
		}
	}

	// 2b. STOCK_ITEM deltas
	if raw, err := queryTallyXML(cfg, BuildExportStockItemDeltaXML(tf.resyncStart("STOCK_ITEM", streamStartAlterID(watermarks, "STOCK_ITEM", 0)), cfg.CompanyName, extraFetch(tf.Fields, "ITEM"))); err == nil {
		if tErr := CheckTallyExportError(raw); tErr != "" {
			reportSyncHalt(cfg, "TALLY_EXPORT_ERROR", tErr, "TALLY_TO_CLOUD")
			return
		}
		if stockItems, pErr := ParseTallyItemExportResponse(raw); pErr == nil {
			batch := make([]map[string]any, 0, len(stockItems))
			for _, it := range stockItems {
				if it.AlterID > *alterID {
					*alterID = it.AlterID
				}
				if !matchesIncludedGroup(it.Parent, syncCfg.IncludedGroups.Stock) {
					continue
				}
				snap := map[string]any{
					"name":        it.Name,
					"stock_group": it.Parent,
					"cost_rate":   TallyNumber(it.cost()),
					"base_units":  tallyUnit(it.BaseUnits),
					"alt_units":   tallyUnit(it.AdditionalUnits),
					"denominator": TallyNumber(it.Denominator),
					"conversion":  TallyNumber(it.Conversion),
					"fields":      extraValues(tf.Fields, "ITEM", it.Rest),
				}
				// Only what Tally gives: a blank there must not wipe ours.
				if v := it.hsn(); v != "" {
					snap["hsn_code"] = v
				}
				if v := it.gstRate(); v != "" {
					snap["gst_rate"] = TallyNumber(v)
				}
				if v := it.price(); v != "" {
					snap["wholesale_rate"] = TallyNumber(v)
				}
				snap["rates"] = it.rates()
				batch = append(batch, map[string]any{
					"company_id":      cfg.CompanyID,
					"stream_name":     "STOCK_ITEM",
					"tally_remote_id": it.GUID,
					"tally_alter_id":  it.AlterID,
					"tally_snapshot":  snap,
				})
			}
			sent, stop := postMasterBatches(cfg, batch)
			if stop {
				return
			}
			if t := tf.Resync["STOCK_ITEM"]; t != "" && sent {
				resyncDone["STOCK_ITEM"] = t
			}
		}
	}

	if len(resyncDone) > 0 {
		reportFields(cfg, map[string]any{"resync_done": resyncDone})
	}
	// After a re-read the saved position is right again: look then, not now.
	if tf.Discover != "" && len(tf.Resync) == 0 {
		discoverFields(cfg, tf.Discover, watermarks)
	}

	if mastersOnly {
		return
	}

	// Onboarding: past sales invoices, one month per cycle, when requested.
	if syncCfg.HistoryImport != nil {
		importSalesHistoryChunk(cfg, syncCfg.HistoryImport)
	}

	// 3. Orders, invoices, payments and credit notes; then balances and stock.
	if pullVouchers(cfg, watermarks, tf.Vouchers) {
		return
	}
	pullFigures(cfg, syncCfg)
	pullAccountLedgers(cfg)
	pullTallyLists(cfg)
}

func main() {
	cfg := loadConfig()
	if err := validateConfig(cfg); err != nil {
		log.Fatalf("[AGENT_LAN] invalid configuration: %v", err)
	}
	if len(os.Args) > 1 {
		if err := runFileCommand(cfg, os.Args[1:]); err != nil {
			log.Fatalf("[AGENT_LAN] %v", err)
		}
		return
	}
	var alterID int64
	if wm := fetchWatermarks(cfg); wm != nil {
		for _, v := range wm {
			if v > alterID {
				alterID = v
			}
		}
	}
	log.Printf("[AGENT_LAN] OrderBeat outbound sync worker (company=%s alter_id=%d tally=%s cloud=%s)", cfg.CompanyID, alterID, cfg.TallyHTTPURL, cfg.CloudBaseURL)
	if err := checkAndApplyTDLUpdate(cfg); err != nil {
		log.Printf("[AGENT_LAN] .tcp OTA check skipped: %v", err)
	}
	runSyncCycle(cfg, &alterID)
	ticker := time.NewTicker(cfg.PollInterval)
	defer ticker.Stop()
	cycle := 0
	for range ticker.C {
		cycle++
		if cycle%30 == 0 {
			if err := checkAndApplyTDLUpdate(cfg); err != nil {
				log.Printf("[AGENT_LAN] .tcp OTA check skipped: %v", err)
			}
		}
		runSyncCycle(cfg, &alterID)
	}
}

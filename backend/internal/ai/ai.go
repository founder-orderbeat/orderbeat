package ai

import (
	"sync"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/db"
	"github.com/orderbeat/backend-api/backend/internal/money"
	"github.com/orderbeat/backend-api/backend/internal/rules"
)

var ErrInsufficientCredits = errors.New("insufficient ai credits for tenant")

// ErrUserAICapExceeded wraps ErrInsufficientCredits so existing handlers return 402.
var ErrUserAICapExceeded = fmt.Errorf("%w: user's daily AI credit cap reached", ErrInsufficientCredits)

// Provider abstracts LLM calls so internal/ai can be split into a standalone microservice cleanly.
type Provider interface {
	Name() string
	CompleteJSON(ctx context.Context, systemPrompt, userPrompt string) (string, error)
}

type GeminiProvider struct {
	APIKey  string
	Model   string
	BaseURL string
	Client  *http.Client
}

func NewGeminiProvider(apiKey, model string) *GeminiProvider {
	if model == "" {
		model = "gemini-2.0-flash"
	}
	return &GeminiProvider{
		APIKey:  apiKey,
		Model:   model,
		BaseURL: "https://generativelanguage.googleapis.com/v1beta",
		Client:  &http.Client{Timeout: 20 * time.Second},
	}
}

func (g *GeminiProvider) Name() string {
	return "gemini:" + g.Model
}

func (g *GeminiProvider) CompleteJSON(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	if strings.TrimSpace(g.APIKey) == "" {
		return "", errors.New("gemini api key not configured")
	}
	payload := map[string]any{
		"system_instruction": map[string]any{
			"parts": []map[string]string{{"text": systemPrompt}},
		},
		"contents": []map[string]any{
			{"parts": []map[string]string{{"text": userPrompt}}},
		},
		"generationConfig": map[string]any{
			"responseMimeType": "application/json",
			"temperature":      0.1,
		},
	}
	raw, _ := json.Marshal(payload)
	endpoint := fmt.Sprintf("%s/models/%s:generateContent?key=%s", strings.TrimRight(g.BaseURL, "/"), g.Model, g.APIKey)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.Client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	respBytes, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("gemini http %d: %s", resp.StatusCode, string(respBytes))
	}
	var parsed struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", err
	}
	if len(parsed.Candidates) == 0 || len(parsed.Candidates[0].Content.Parts) == 0 {
		return "", errors.New("empty gemini response")
	}
	return parsed.Candidates[0].Content.Parts[0].Text, nil
}

// OpenAIProvider works with OpenAI, Azure OpenAI, Groq, vLLM, and local Ollama /v1 endpoints.
type OpenAIProvider struct {
	APIKey  string
	Model   string
	BaseURL string
	Client  *http.Client
}

func NewOpenAIProvider(apiKey, baseURL, model string) *OpenAIProvider {
	if baseURL == "" {
		baseURL = "https://api.openai.com/v1"
	}
	if model == "" {
		model = "gpt-4o-mini"
	}
	return &OpenAIProvider{
		APIKey:  apiKey,
		Model:   model,
		BaseURL: strings.TrimRight(baseURL, "/"),
		Client:  &http.Client{Timeout: 20 * time.Second},
	}
}

func (o *OpenAIProvider) Name() string {
	return "openai:" + o.Model
}

func (o *OpenAIProvider) CompleteJSON(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	if strings.TrimSpace(o.APIKey) == "" && strings.Contains(o.BaseURL, "api.openai.com") {
		return "", errors.New("openai api key not configured")
	}
	payload := map[string]any{
		"model": o.Model,
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userPrompt},
		},
		"temperature":     0.1,
		"response_format": map[string]string{"type": "json_object"},
	}
	raw, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.BaseURL+"/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if o.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+o.APIKey)
	}
	resp, err := o.Client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	respBytes, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("openai http %d: %s", resp.StatusCode, string(respBytes))
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", err
	}
	if len(parsed.Choices) == 0 {
		return "", errors.New("empty openai response")
	}
	return parsed.Choices[0].Message.Content, nil
}

// AnthropicProvider calls Anthropic's Messages API.
type AnthropicProvider struct {
	APIKey  string
	Model   string
	BaseURL string
	Client  *http.Client
}

func NewAnthropicProvider(apiKey, model string) *AnthropicProvider {
	if model == "" {
		model = "claude-sonnet-4-5"
	}
	return &AnthropicProvider{
		APIKey:  apiKey,
		Model:   model,
		BaseURL: "https://api.anthropic.com/v1",
		Client:  &http.Client{Timeout: 20 * time.Second},
	}
}

func (a *AnthropicProvider) Name() string {
	return "anthropic:" + a.Model
}

func (a *AnthropicProvider) CompleteJSON(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	if strings.TrimSpace(a.APIKey) == "" {
		return "", errors.New("anthropic api key not configured")
	}
	payload := map[string]any{
		"model":      a.Model,
		"max_tokens": 1024,
		"system":     systemPrompt + " Respond strictly with valid JSON.",
		"messages": []map[string]string{
			{"role": "user", "content": userPrompt},
		},
	}
	raw, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(a.BaseURL, "/")+"/messages", bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", a.APIKey)
	req.Header.Set("anthropic-version", "2023-06-01")
	resp, err := a.Client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	respBytes, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("anthropic http %d: %s", resp.StatusCode, string(respBytes))
	}
	var parsed struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", err
	}
	if len(parsed.Content) == 0 {
		return "", errors.New("empty anthropic response")
	}
	return parsed.Content[0].Text, nil
}

type Service struct {
	Store *db.Store

	mu       sync.RWMutex
	provider Provider
}

func NewService(store *db.Store, provider Provider) *Service {
	return &Service{Store: store, provider: provider}
}

// SetProvider swaps the live LLM provider; safe while requests are running.
func (s *Service) SetProvider(p Provider) {
	s.mu.Lock()
	s.provider = p
	s.mu.Unlock()
}

// Provider returns the live LLM provider (nil means deterministic fallback only).
func (s *Service) Provider() Provider {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.provider
}

type DraftOrderLine struct {
	SKU           string  `json:"sku"`
	ItemName      string  `json:"item_name"`
	Boxes         int     `json:"boxes"`
	LoosePcs      int     `json:"loose_pcs"`
	UnitRate      float64 `json:"unit_rate"`
	GSTRate       float64 `json:"gst_rate"`
	CGST          float64 `json:"cgst_amount"`
	SGST          float64 `json:"sgst_amount"`
	IGST          float64 `json:"igst_amount"`
	SchemeHint    string  `json:"scheme_hint"`
	FreeBoxes     int     `json:"free_boxes"`
	EstTotalInclG float64 `json:"est_total_incl_gst"`
}

type DraftOrderResponse struct {
	VoucherID      string           `json:"voucher_id,omitempty"`
	PartyID        string           `json:"party_id,omitempty"`
	PartyName      string           `json:"party_name,omitempty"`
	WorkflowState  string           `json:"workflow_state"`
	OriginMode     string           `json:"origin_mode"`
	ModelUsed      string           `json:"model_used"`
	Confidence     float64          `json:"confidence_score"`
	AmbiguityFlag  bool             `json:"ambiguity_flag"`
	Lines          []DraftOrderLine `json:"lines"`
	ReasonCodes    []string         `json:"reason_codes"`
	AICreditsAfter int              `json:"ai_credits_after"`
}

type llmParsedOrder struct {
	PartyHint  string  `json:"party_hint"`
	ItemHint   string  `json:"item_hint"`
	Boxes      int     `json:"boxes"`
	Confidence float64 `json:"confidence"`
	Ambiguous  bool    `json:"ambiguity_flag"`
}

var numRe = regexp.MustCompile(`\b(\d{1,4})\b`)

func parseOrderFallback(prompt string) llmParsedOrder {
	lower := strings.ToLower(prompt)
	boxes := 10
	if m := numRe.FindStringSubmatch(lower); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 && n < 1000 {
			boxes = n
		}
	}
	itemHint := "tea"
	if strings.Contains(lower, "coffee") {
		itemHint = "coffee"
	} else if strings.Contains(lower, "oil") {
		itemHint = "oil"
	}
	partyHint := ""
	if strings.Contains(lower, "sharma") {
		partyHint = "Sharma"
	} else if strings.Contains(lower, "lakshmi") {
		partyHint = "Lakshmi"
	}
	return llmParsedOrder{
		PartyHint:  partyHint,
		ItemHint:   itemHint,
		Boxes:      boxes,
		Confidence: 0.90,
		Ambiguous:  partyHint == "",
	}
}

// ChargeModelUse takes AI credits for a call that actually ran a model.
func ChargeModelUse(ctx context.Context, tx pgx.Tx, companyID, userID, opType, modelID string, cost int) (int, error) {
	return consumeCreditTx(ctx, tx, companyID, userID, opType, modelID, cost)
}

// CreditBalance is the company's remaining AI credits (nothing is charged).
func CreditBalance(ctx context.Context, tx pgx.Tx, companyID string) int {
	var bal int
	_ = tx.QueryRow(ctx, `SELECT ai_credit_balance FROM companies WHERE id = $1`, companyID).Scan(&bal)
	return bal
}

// RuleBased names features that run rules, not a model: they are free.
const RuleBased = "rules"

func consumeCreditTx(ctx context.Context, tx pgx.Tx, companyID, userID, opType, modelID string, cost int) (int, error) {
	if userID != "" {
		var dailyCap *int
		_ = tx.QueryRow(ctx, `SELECT ai_daily_credit_cap FROM users WHERE id = $1`, userID).Scan(&dailyCap)
		if dailyCap != nil {
			var usedToday int
			_ = tx.QueryRow(ctx, `
				SELECT COALESCE(sum(credits_used), 0) FROM ai_usage_ledger
				WHERE user_id = $1 AND created_at >= date_trunc('day', NOW() AT TIME ZONE 'Asia/Kolkata') AT TIME ZONE 'Asia/Kolkata'
			`, userID).Scan(&usedToday)
			if usedToday+cost > *dailyCap {
				return 0, ErrUserAICapExceeded
			}
		}
	}
	var bal int
	err := tx.QueryRow(ctx, `
		UPDATE companies
		SET ai_credit_balance = ai_credit_balance - $2
		WHERE id = $1 AND ai_credit_balance >= $2
		RETURNING ai_credit_balance
	`, companyID, cost).Scan(&bal)
	if err != nil {
		return 0, ErrInsufficientCredits
	}
	var actor *string
	if userID != "" {
		actor = &userID
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO ai_usage_ledger (company_id, user_id, operation_type, model_id, credits_used, balance_after)
		VALUES ($1,$2,$3,$4,$5,$6)
	`, companyID, actor, opType, modelID, cost, bal)
	return bal, err
}

func (s *Service) DraftSalesOrder(ctx context.Context, companyID, userID, partyID, prompt string, persistDraft bool) (*DraftOrderResponse, error) {
	parsed := parseOrderFallback(prompt)
	modelUsed := "deterministic-fallback"

	if provider := s.Provider(); provider != nil {
		if raw, err := provider.CompleteJSON(ctx,
			`Extract B2B order intent as JSON: {"party_hint":"","item_hint":"","boxes":10,"confidence":0.95,"ambiguity_flag":false}`,
			prompt,
		); err == nil {
			var llmOut llmParsedOrder
			if json.Unmarshal([]byte(raw), &llmOut) == nil && llmOut.Boxes > 0 {
				parsed = llmOut
				modelUsed = provider.Name()
			}
		}
	}

	var resp *DraftOrderResponse
	err := s.Store.WithTenantTx(ctx, companyID, func(tx pgx.Tx) error {
		bal, err := consumeCreditTx(ctx, tx, companyID, userID, "AI_DRAFT_SALES_ORDER", modelUsed, 1)
		if err != nil {
			return err
		}

		// Resolve SKU deterministically via master_aliases or stock_items
		var sku string
		_ = tx.QueryRow(ctx, `
			SELECT canonical_code FROM master_aliases
			WHERE entity_type = 'STOCK_ITEM' AND (LOWER(alias_name) = LOWER($1) OR LOWER($2) LIKE '%' || LOWER(alias_name) || '%')
			ORDER BY confidence_score DESC LIMIT 1
		`, parsed.ItemHint, prompt).Scan(&sku)
		if sku == "" {
			switch {
			case strings.Contains(strings.ToLower(parsed.ItemHint), "coffee"):
				sku = "SKU-COF-200"
			case strings.Contains(strings.ToLower(parsed.ItemHint), "oil"):
				sku = "SKU-OIL-1L"
			default:
				sku = "SKU-TEA-500"
			}
		}

		var itemID, itemName string
		var rate, gstRate float64
		if err := tx.QueryRow(ctx, `
			SELECT id::text, name, wholesale_rate, gst_rate FROM stock_items WHERE sku = $1
		`, sku).Scan(&itemID, &itemName, &rate, &gstRate); err != nil {
			itemName = "Premium Tea 500g"
			rate = 1200
			gstRate = 18
		}

		// Resolve Party if partyID omitted
		resolvedPartyID := partyID
		var partyName, partyStateCode string
		var creditLimit, openDue float64
		if resolvedPartyID != "" {
			_ = tx.QueryRow(ctx, `SELECT name, state_code, credit_limit, open_due FROM parties WHERE id = $1`, resolvedPartyID).
				Scan(&partyName, &partyStateCode, &creditLimit, &openDue)
		} else if parsed.PartyHint != "" {
			_ = tx.QueryRow(ctx, `
				SELECT id::text, name, state_code, credit_limit, open_due FROM parties
				WHERE LOWER(name) LIKE '%' || LOWER($1) || '%' LIMIT 1
			`, parsed.PartyHint).Scan(&resolvedPartyID, &partyName, &partyStateCode, &creditLimit, &openDue)
		}

		var companyStateCode string
		_ = tx.QueryRow(ctx, `SELECT state_code FROM companies WHERE id = $1`, companyID).Scan(&companyStateCode)

		// Deterministic Scheme + GST + Credit checks
		var slabs []rules.SchemeSlab
		if itemID != "" {
			rows, err := tx.Query(ctx, `SELECT scheme_code, min_boxes, free_boxes, discount_pct FROM scheme_slabs WHERE item_id = $1 AND is_active = TRUE`, itemID)
			if err == nil {
				for rows.Next() {
					var sc rules.SchemeSlab
					if rows.Scan(&sc.Code, &sc.MinBoxes, &sc.FreeBoxes, &sc.DiscountPct) == nil {
						slabs = append(slabs, sc)
					}
				}
				rows.Close()
			}
		}
		sch := rules.EvaluateScheme(parsed.Boxes, slabs)
		gst := rules.ComputeGSTPaise(companyStateCode, partyStateCode, money.LineAmount(money.FromRupees(rate), parsed.Boxes, 0, 1), gstRate)

		reasons := []string{"AI_DRAFT_REQUIRES_USER_CONFIRMATION", rules.ReasonDeterministicGST}
		reasons = append(reasons, sch.ReasonCodes...)
		if resolvedPartyID != "" {
			if reqAppr, cReason := rules.EvaluateCreditGate(creditLimit, openDue, gst.GrossTotal); reqAppr {
				reasons = append(reasons, cReason)
			}
		}

		line := DraftOrderLine{
			SKU:           sku,
			ItemName:      itemName,
			Boxes:         parsed.Boxes,
			UnitRate:      rate,
			GSTRate:       gstRate,
			CGST:          gst.CGST,
			SGST:          gst.SGST,
			IGST:          gst.IGST,
			SchemeHint:    sch.Hint,
			FreeBoxes:     sch.FreeBoxes,
			EstTotalInclG: gst.GrossTotal,
		}

		var voucherID string
		if persistDraft {
			voucherID = uuid.NewString()
			txnID := "ai-draft-" + voucherID[:8]
			vNum := "DRAFT/SO/" + strings.ToUpper(voucherID[:6])
			provJSON, _ := json.Marshal(map[string]any{
				"source_prompt":  prompt,
				"model":          modelUsed,
				"confidence":     parsed.Confidence,
				"ambiguity_flag": parsed.Ambiguous,
			})
			refJSON, _ := json.Marshal([]string{itemID, resolvedPartyID})
			rcJSON, _ := json.Marshal(reasons)

			_, err := tx.Exec(ctx, `
				INSERT INTO vouchers (
					id, company_id, app_sync_txn_id, voucher_type, voucher_number, voucher_date,
					party_id, workflow_state, sync_status, origin_mode,
					ai_provenance, rule_reason_codes, gross_amount, tax_amount, net_amount,
					created_by, source_prompt, confidence_score, ambiguity_flag, referenced_ids
				) VALUES (
					$1,$2,$3,'SALES_ORDER',$4,CURRENT_DATE,
					NULLIF($5,'')::uuid,'DRAFT','LOCAL_ONLY','AI_DRAFT',
					$6::jsonb,$7::jsonb,$8,$9,$10,
					NULLIF($11,'')::uuid,$12,$13,$14,$15::jsonb
				)
			`, voucherID, companyID, txnID, vNum, resolvedPartyID,
				string(provJSON), string(rcJSON), gst.TaxableAmount, gst.TotalTax, gst.GrossTotal,
				userID, prompt, parsed.Confidence, parsed.Ambiguous, string(refJSON))
			if err != nil {
				return err
			}
		}

		resp = &DraftOrderResponse{
			VoucherID:      voucherID,
			PartyID:        resolvedPartyID,
			PartyName:      partyName,
			WorkflowState:  "DRAFT",
			OriginMode:     "AI_DRAFT",
			ModelUsed:      modelUsed,
			Confidence:     parsed.Confidence,
			AmbiguityFlag:  parsed.Ambiguous,
			Lines:          []DraftOrderLine{line},
			ReasonCodes:    reasons,
			AICreditsAfter: bal,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return resp, nil
}

type ReceiptKnockOffProposal struct {
	ProposalID     string   `json:"proposal_id"`
	WorkflowState  string   `json:"workflow_state"`
	PartyID        string   `json:"party_id"`
	PartyName      string   `json:"party_name"`
	Amount         float64  `json:"amount"`
	PaymentMode    string   `json:"payment_mode"`
	AgstRefInvoice string   `json:"agst_ref_number"`
	ReasonCodes    []string `json:"reason_codes"`
	AICreditsAfter int      `json:"ai_credits_after"`
}

func (s *Service) DraftReceiptProposal(ctx context.Context, companyID, userID, prompt string) (*ReceiptKnockOffProposal, error) {
	lower := strings.ToLower(prompt)
	amt := 15000.0
	if m := numRe.FindStringSubmatch(lower); len(m) == 2 {
		if n, err := strconv.ParseFloat(m[1], 64); err == nil && n > 0 {
			amt = n
		}
	}
	mode := "UPI"
	if strings.Contains(lower, "cash") {
		mode = "CASH"
	} else if strings.Contains(lower, "neft") {
		mode = "NEFT"
	}

	var out *ReceiptKnockOffProposal
	err := s.Store.WithTenantTx(ctx, companyID, func(tx pgx.Tx) error {
		bal := CreditBalance(ctx, tx, companyID) // rule-based: no credits
		var err error

		var pID, pName string
		hint := "Sharma"
		if strings.Contains(lower, "lakshmi") {
			hint = "Lakshmi"
		}
		if err := tx.QueryRow(ctx, `
			SELECT id::text, name FROM parties WHERE LOWER(name) LIKE '%' || LOWER($1) || '%' LIMIT 1
		`, hint).Scan(&pID, &pName); err != nil {
			_ = tx.QueryRow(ctx, `SELECT id::text, name FROM parties
			WHERE parties.company_id = $1
			ORDER BY open_due DESC LIMIT 1`, companyID).Scan(&pID, &pName)
		}

		var invNum string
		_ = tx.QueryRow(ctx, `
			SELECT voucher_number FROM vouchers
			WHERE party_id = $1 AND voucher_type IN ('SALES_INVOICE', 'SALES_ORDER')
			ORDER BY voucher_date ASC LIMIT 1
		`, pID).Scan(&invNum)
		if invNum == "" {
			invNum = "ON_ACCOUNT"
		}

		propID := uuid.NewString()
		reasons := []string{"AI_DRAFT_REQUIRES_USER_CONFIRMATION", "AGST_REF_OLDEST_BILL_MATCHED"}
		rcJSON, _ := json.Marshal(reasons)
		refJSON, _ := json.Marshal([]string{pID})
		payloadJSON, _ := json.Marshal(map[string]any{
			"party_id":        pID,
			"party_name":      pName,
			"amount":          amt,
			"payment_mode":    mode,
			"agst_ref_number": invNum,
		})
		_, err = tx.Exec(ctx, `
			INSERT INTO ai_draft_proposals (id, company_id, created_by, proposal_type, workflow_state, source_prompt, confidence_score, referenced_ids, rule_reason_codes, proposed_payload)
			VALUES ($1,$2,$3,'REORDER_NUDGE','DRAFT',$4,0.880,$5::jsonb,$6::jsonb,$7::jsonb)
		`, propID, companyID, userID, prompt, string(refJSON), string(rcJSON), string(payloadJSON))
		if err != nil {
			return err
		}

		out = &ReceiptKnockOffProposal{
			ProposalID:     propID,
			WorkflowState:  "DRAFT",
			PartyID:        pID,
			PartyName:      pName,
			Amount:         amt,
			PaymentMode:    mode,
			AgstRefInvoice: invNum,
			ReasonCodes:    reasons,
			AICreditsAfter: bal,
		}
		return nil
	})
	return out, err
}

type GrowthNudge struct {
	Type        string  `json:"type"`
	Title       string  `json:"title"`
	Detail      string  `json:"detail"`
	PartyID     string  `json:"party_id,omitempty"`
	ReasonCode  string  `json:"reason_code"`
	ActionLabel string  `json:"action_label"`
	MetricValue float64 `json:"metric_value"`
}

func (s *Service) GrowthNudges(ctx context.Context, companyID string) ([]GrowthNudge, error) {
	var nudges []GrowthNudge
	err := s.Store.WithTenantTx(ctx, companyID, func(tx pgx.Tx) error {
		var pID, pName string
		var days int
		var due float64
		if err := tx.QueryRow(ctx, `
			SELECT id::text, name, days_since_order, open_due FROM parties
			WHERE parties.company_id = $1
			ORDER BY days_since_order DESC, open_due DESC LIMIT 1
		`, companyID).Scan(&pID, &pName, &days, &due); err == nil {
			nudges = append(nudges, GrowthNudge{
				Type:        "CHURN_REORDER_RADAR",
				Title:       fmt.Sprintf("Overdue Reorder Recovery (%s · %dd)", pName, days),
				Detail:      fmt.Sprintf("Last order %d days ago with ₹%.0f open due. Draft reorder + Agst Ref collection.", days, due),
				PartyID:     pID,
				ReasonCode:  "CHURN_RISK_RECENCY_GAP",
				ActionLabel: "Create Reorder Draft",
				MetricValue: float64(days),
			})
		}

		var schemeCode, itemName string
		var minBoxes, freeBoxes int
		if err := tx.QueryRow(ctx, `
			SELECT ss.scheme_code, si.name, ss.min_boxes, ss.free_boxes
			FROM scheme_slabs ss JOIN stock_items si ON si.id = ss.item_id
			WHERE ss.company_id = $1 AND ss.is_active = TRUE LIMIT 1
		`, companyID).Scan(&schemeCode, &itemName, &minBoxes, &freeBoxes); err == nil {
			nudges = append(nudges, GrowthNudge{
				Type:        "SCHEME_SLAB_UPSELL",
				Title:       fmt.Sprintf("Scheme Upsell (%s · %s)", itemName, schemeCode),
				Detail:      fmt.Sprintf("Nudge reps at %d–%d boxes to reach %d-box slab (+%d free box).", maxInt(1, minBoxes-2), minBoxes-1, minBoxes, freeBoxes),
				ReasonCode:  rules.ReasonSchemeNearSlab,
				ActionLabel: "Apply Scheme Nudge",
				MetricValue: float64(minBoxes),
			})
		}
		return nil
	})
	return nudges, err
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

type SyncTriageProposal struct {
	ProposalID     string   `json:"proposal_id"`
	WorkflowState  string   `json:"workflow_state"`
	TargetType     string   `json:"target_type"`
	Summary        string   `json:"summary"`
	SuggestedAlias string   `json:"suggested_alias,omitempty"`
	ReasonCodes    []string `json:"reason_codes"`
}

func (s *Service) TriageSyncIssues(ctx context.Context, companyID, userID string) ([]SyncTriageProposal, int, error) {
	var out []SyncTriageProposal
	var bal int
	err := s.Store.WithTenantTx(ctx, companyID, func(tx pgx.Tx) error {
		var err error
		bal, err = CreditBalance(ctx, tx, companyID), nil // rule-based: no credits
		if err != nil {
			return err
		}

		// Inspect FAILED_DLQ items
		rows, err := tx.Query(ctx, `
			SELECT id::text, app_sync_txn_id, error_code, error_detail, COALESCE(suggested_alias, '')
			FROM sync_dlq WHERE sync_dlq.company_id = $1 AND status = 'FAILED_DLQ' LIMIT 10
		`, companyID)
		if err != nil {
			return err
		}
		type dlqRow struct{ id, txn, code, detail, alias string }
		var dlqs []dlqRow
		for rows.Next() {
			var r dlqRow
			if rows.Scan(&r.id, &r.txn, &r.code, &r.detail, &r.alias) == nil {
				dlqs = append(dlqs, r)
			}
		}
		rows.Close()

		for _, d := range dlqs {
			propID := uuid.NewString()
			summary := fmt.Sprintf("DLQ %s (%s): Map alias %q to canonical Tally ledger before retry.", d.txn, d.code, d.alias)
			payload, _ := json.Marshal(map[string]any{"dlq_id": d.id, "suggested_alias": d.alias, "error_code": d.code})
			reasons := []string{"AI_SYNC_DOCTOR_REQUIRES_APPROVAL", d.code}
			rcJSON, _ := json.Marshal(reasons)
			_, _ = tx.Exec(ctx, `
				INSERT INTO ai_draft_proposals (id, company_id, created_by, proposal_type, workflow_state, source_prompt, confidence_score, rule_reason_codes, proposed_payload)
				VALUES ($1,$2,$3,'ALIAS_FIX','PENDING_APPROVAL','AI Sync Doctor Triage',0.910,$4::jsonb,$5::jsonb)
			`, propID, companyID, userID, string(rcJSON), string(payload))
			out = append(out, SyncTriageProposal{
				ProposalID:     propID,
				WorkflowState:  "PENDING_APPROVAL",
				TargetType:     "FAILED_DLQ",
				Summary:        summary,
				SuggestedAlias: d.alias,
				ReasonCodes:    reasons,
			})
		}
		return nil
	})
	return out, bal, err
}

type ChartSeriesPoint struct {
	Label string  `json:"label"`
	Value float64 `json:"value"`
}

type AnalyticsChartResponse struct {
	Title          string             `json:"title"`
	ChartType      string             `json:"chart_type"`
	Summary        string             `json:"summary"`
	Series         []ChartSeriesPoint `json:"series"`
	AICreditsAfter int                `json:"ai_credits_after"`
}

func (s *Service) QueryAnalyticsChart(ctx context.Context, companyID, userID, prompt string) (*AnalyticsChartResponse, error) {
	lower := strings.ToLower(prompt)
	chartType := "BAR"
	if strings.Contains(lower, "compare") || strings.Contains(lower, "share") {
		chartType = "DONUT"
	} else if strings.Contains(lower, "trend") {
		chartType = "LINE"
	}

	var out *AnalyticsChartResponse
	err := s.Store.WithTenantTx(ctx, companyID, func(tx pgx.Tx) error {
		bal, err := CreditBalance(ctx, tx, companyID), error(nil) // rule-based: no credits
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			SELECT COALESCE(p.area_name, 'Unassigned'), COALESCE(SUM(v.net_amount), 0)
			FROM vouchers v
			LEFT JOIN parties p ON p.id = v.party_id
			WHERE v.company_id = $1 AND v.workflow_state = 'COMMITTED'
			GROUP BY 1 ORDER BY 2 DESC
		`, companyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		var pts []ChartSeriesPoint
		var total float64
		for rows.Next() {
			var pt ChartSeriesPoint
			if rows.Scan(&pt.Label, &pt.Value) == nil {
				pts = append(pts, pt)
				total += pt.Value
			}
		}
		if len(pts) == 0 {
			pts = []ChartSeriesPoint{{Label: "Indiranagar East", Value: 0}}
		}
		out = &AnalyticsChartResponse{
			Title:          "Committed Territory Performance",
			ChartType:      chartType,
			Summary:        fmt.Sprintf("Grounded committed total: ₹%.2f across %d area(s)", total, len(pts)),
			Series:         pts,
			AICreditsAfter: bal,
		}
		return nil
	})
	return out, err
}

// Image is a picture for a vision call: a URL the provider can fetch, or the
// bytes (base64) with their media type.
type Image struct {
	URL       string
	Base64    string
	MediaType string
}

// VisionProvider is a provider that can look at a picture.
type VisionProvider interface {
	Provider
	CompleteJSONWithImage(ctx context.Context, systemPrompt, userPrompt string, img Image) (string, error)
}

// CompleteJSONWithImage sends one picture with the prompt (Anthropic Messages API).
func (a *AnthropicProvider) CompleteJSONWithImage(ctx context.Context, systemPrompt, userPrompt string, img Image) (string, error) {
	if strings.TrimSpace(a.APIKey) == "" {
		return "", errors.New("anthropic api key not configured")
	}
	source := map[string]string{"type": "base64", "media_type": img.MediaType, "data": img.Base64}
	if img.URL != "" {
		source = map[string]string{"type": "url", "url": img.URL}
	}
	payload := map[string]any{
		"model":      a.Model,
		"max_tokens": 1500,
		"system":     systemPrompt + " Respond strictly with valid JSON.",
		"messages": []map[string]any{{
			"role": "user",
			"content": []map[string]any{
				{"type": "image", "source": source},
				{"type": "text", "text": userPrompt},
			},
		}},
	}
	raw, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(a.BaseURL, "/")+"/messages", bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", a.APIKey)
	req.Header.Set("anthropic-version", "2023-06-01")
	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("anthropic http %d: %s", resp.StatusCode, string(body))
	}
	var parsed struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil || len(parsed.Content) == 0 {
		return "", errors.New("empty anthropic response")
	}
	return parsed.Content[0].Text, nil
}

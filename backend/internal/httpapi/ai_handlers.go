package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/ai"
	"github.com/orderbeat/backend-api/backend/internal/auth"
)

// handleAIDraftOrder drafts a sales order for the caller's own company only.
// The company always comes from the verified session, never from the request body.
func (s *Server) handleAIDraftOrder(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	companyID, userID := claims.CompanyID, claims.UserID
	var req struct {
		PartyID      string `json:"party_id"`
		PromptText   string `json:"prompt_text"`
		PersistDraft *bool  `json:"persist_draft"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	persist := true
	if req.PersistDraft != nil {
		persist = *req.PersistDraft
	}
	res, err := s.AI.DraftSalesOrder(r.Context(), companyID, userID, req.PartyID, req.PromptText, persist)
	if err != nil {
		if errors.Is(err, ai.ErrInsufficientCredits) {
			s.clientError(w, r, http.StatusPaymentRequired, err)
			return
		}
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAIDraftReceipt(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var req struct {
		PromptText string `json:"prompt_text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PromptText == "" {
		writeError(w, http.StatusBadRequest, "prompt_text required")
		return
	}
	res, err := s.AI.DraftReceiptProposal(r.Context(), claims.CompanyID, claims.UserID, req.PromptText)
	if err != nil {
		writeAIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAIProposals(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	type propDTO struct {
		ID              string          `json:"id"`
		ProposalType    string          `json:"proposal_type"`
		WorkflowState   string          `json:"workflow_state"`
		SourcePrompt    string          `json:"source_prompt"`
		ConfidenceScore float64         `json:"confidence_score"`
		ProposedPayload json.RawMessage `json:"proposed_payload"`
	}
	var out []propDTO
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT id::text, proposal_type, workflow_state, source_prompt, confidence_score, proposed_payload
			FROM ai_draft_proposals
			WHERE ai_draft_proposals.company_id = $1
			ORDER BY created_at DESC LIMIT 50
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var p propDTO
			if err := rows.Scan(&p.ID, &p.ProposalType, &p.WorkflowState, &p.SourcePrompt, &p.ConfidenceScore, &p.ProposedPayload); err != nil {
				return err
			}
			out = append(out, p)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) handleAIGrowthSuggestions(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	nudges, err := s.AI.GrowthNudges(r.Context(), claims.CompanyID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nudges})
}

func (s *Server) handleAISyncTriage(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	proposals, bal, err := s.AI.TriageSyncIssues(r.Context(), claims.CompanyID, claims.UserID)
	if err != nil {
		writeAIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"proposals": proposals, "ai_credits_after": bal})
}

func (s *Server) handleAIAnalyticsQuery(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var req struct {
		PromptText string `json:"prompt_text"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	res, err := s.AI.QueryAnalyticsChart(r.Context(), claims.CompanyID, claims.UserID, req.PromptText)
	if err != nil {
		writeAIError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAIUsage(w http.ResponseWriter, r *http.Request, claims *auth.Claims) {
	var bal int
	type ledgerRow struct {
		OperationType string `json:"operation_type"`
		ModelID       string `json:"model_id"`
		CreditsUsed   int    `json:"credits_used"`
		BalanceAfter  int    `json:"balance_after"`
		CreatedAt     string `json:"created_at"`
	}
	var rowsOut []ledgerRow
	err := s.Store.WithTenantTx(r.Context(), claims.CompanyID, func(tx pgx.Tx) error {
		_ = tx.QueryRow(r.Context(), `SELECT ai_credit_balance FROM companies WHERE id = $1`, claims.CompanyID).Scan(&bal)
		rows, err := tx.Query(r.Context(), `
			SELECT operation_type, model_id, credits_used, balance_after, created_at::text
			FROM ai_usage_ledger
			WHERE ai_usage_ledger.company_id = $1
			ORDER BY id DESC LIMIT 25
		`, claims.CompanyID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var lr ledgerRow
			if err := rows.Scan(&lr.OperationType, &lr.ModelID, &lr.CreditsUsed, &lr.BalanceAfter, &lr.CreatedAt); err != nil {
				return err
			}
			rowsOut = append(rowsOut, lr)
		}
		return rows.Err()
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ai_credit_balance": bal, "recent_usage": rowsOut})
}

// writeAIError maps credit exhaustion (tenant pool or per-user daily cap) to 402.
func writeAIError(w http.ResponseWriter, fallback int, err error) {
	if errors.Is(err, ai.ErrInsufficientCredits) {
		writeError(w, http.StatusPaymentRequired, err.Error())
		return
	}
	if fallback >= 500 || isInternalErr(err) {
		writeError(w, fallback, "AI request could not be completed; please try again")
		return
	}
	writeError(w, fallback, err.Error())
}

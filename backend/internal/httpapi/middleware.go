package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (sr *statusRecorder) WriteHeader(code int) {
	sr.status = code
	sr.ResponseWriter.WriteHeader(code)
}

func (s *Server) withProductionMiddleware(next http.Handler) http.Handler {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	allowed := make(map[string]bool, len(s.Cfg.CORSAllowedOrigins))
	for _, o := range s.Cfg.CORSAllowedOrigins {
		allowed[o] = true
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqID := r.Header.Get("X-Request-ID")
		if reqID == "" {
			reqID = uuid.NewString()
		}
		w.Header().Set("X-Request-ID", reqID)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")

		origin := r.Header.Get("Origin")
		if origin != "" && (allowed[origin] || allowed["*"] || s.Cfg.AppEnv == "dev") {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
		} else if s.Cfg.AppEnv == "dev" {
			w.Header().Set("Access-Control-Allow-Origin", "*")
		}
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, Idempotency-Key, X-Payload-Hash, X-Request-ID")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		defer func() {
			if rec := recover(); rec != nil {
				logger.Error("http panic recovered", "request_id", reqID, "panic", rec)
				writeError(w, http.StatusInternalServerError, "internal server error")
			}
		}()

		start := time.Now()
		sr := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sr, r)
		logger.Info("http_request",
			"request_id", reqID,
			"method", r.Method,
			"path", r.URL.Path,
			"status", sr.status,
			"duration_ms", time.Since(start).Milliseconds(),
		)
	})
}

func hashAgentToken(raw string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(raw)))
	return hex.EncodeToString(sum[:])
}

// resolveAgentCompany authenticates either a per-tenant hashed AGENT_LAN key in DB or the dev fallback token.
func (s *Server) resolveAgentCompany(r *http.Request, requestedCompanyID string) (string, bool) {
	hdr := strings.TrimSpace(r.Header.Get("Authorization"))
	if !strings.HasPrefix(hdr, "Bearer ") {
		return "", false
	}
	rawTok := strings.TrimSpace(strings.TrimPrefix(hdr, "Bearer "))
	if rawTok == "" {
		return "", false
	}

	companyID := strings.TrimSpace(requestedCompanyID)
	if companyID == "" {
		companyID = strings.TrimSpace(r.Header.Get("X-Company-ID"))
	}
	if companyID == "" {
		companyID = strings.TrimSpace(r.URL.Query().Get("company_id"))
	}
	if companyID != "" {
		var matched bool
		_ = s.Store.WithTenantTx(r.Context(), companyID, func(tx pgx.Tx) error {
			var credID string
			if err := tx.QueryRow(r.Context(), `
				UPDATE agent_credentials SET last_seen_at = NOW()
				WHERE token_hash = $1 AND status = 'ACTIVE'
				RETURNING id::text
			`, hashAgentToken(rawTok)).Scan(&credID); err == nil && credID != "" {
				matched = true
			}
			return nil
		})
		if matched {
			return companyID, true
		}
	}

	if s.Cfg.AppEnv == "dev" && rawTok == s.Cfg.AgentLANToken {
		if companyID != "" {
			return companyID, true
		}
		return "00000000-0000-0000-0000-000000000001", true
	}
	return "", false
}

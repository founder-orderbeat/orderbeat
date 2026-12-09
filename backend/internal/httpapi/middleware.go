package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/orderbeat/backend-api/backend/internal/db"
)

type reqContextKey string

const reqAuditMetaKey reqContextKey = "req_audit_meta"

type requestAuditMeta struct {
	UserID           string
	CompanyID        string
	Role             string
	SupportRequestID string
}

type ipRateLimiter struct {
	mu        sync.Mutex
	buckets   map[string][]time.Time
	limit     int
	window    time.Duration
	lastSweep time.Time
}

func newIPRateLimiter(limit int, window time.Duration) *ipRateLimiter {
	return &ipRateLimiter{buckets: make(map[string][]time.Time), limit: limit, window: window}
}

func (rl *ipRateLimiter) allow(ip string) bool {
	now := time.Now()
	cutoff := now.Add(-rl.window)
	rl.mu.Lock()
	defer rl.mu.Unlock()
	// Drop idle clients now and then so the map cannot grow without bound.
	if now.Sub(rl.lastSweep) > rl.window {
		for k, v := range rl.buckets {
			if len(v) == 0 || !v[len(v)-1].After(cutoff) {
				delete(rl.buckets, k)
			}
		}
		rl.lastSweep = now
	}
	hits := rl.buckets[ip]
	kept := hits[:0]
	for _, t := range hits {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= rl.limit {
		rl.buckets[ip] = kept
		return false
	}
	rl.buckets[ip] = append(kept, now)
	return true
}

// trustProxyHeaders is set from TRUST_PROXY_HEADERS. Only enable it when the API
// sits behind a load balancer that appends the client address to X-Forwarded-For.
var trustProxyHeaders bool

// clientIP returns the caller's address. X-Forwarded-For is client-controlled,
// so it is only used behind a trusted proxy, and then only its last entry (the
// one our own load balancer appended), never the first.
func clientIP(r *http.Request) string {
	if trustProxyHeaders {
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			parts := strings.Split(xff, ",")
			if p := strings.TrimSpace(parts[len(parts)-1]); p != "" {
				return p
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	return r.RemoteAddr
}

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
	// Sign-in attempts per IP per minute. AUTH_RATE_LIMIT_PER_MIN raises it only
	// in dev/test mode, where the end-to-end suite signs in many users at once.
	authPerMin := 30
	if s.Cfg.IsDev() {
		if n, err := strconv.Atoi(os.Getenv("AUTH_RATE_LIMIT_PER_MIN")); err == nil && n > 0 {
			authPerMin = n
		}
	}
	authLimiter := newIPRateLimiter(authPerMin, time.Minute)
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
		if origin != "" && (allowed[origin] || allowed["*"] || s.Cfg.IsDev()) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
		} else if s.Cfg.IsDev() {
			w.Header().Set("Access-Control-Allow-Origin", "*")
		}
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, Idempotency-Key, X-Payload-Hash, X-Request-ID, X-Company-ID")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		if strings.HasPrefix(r.URL.Path, "/v1/auth/otp/") || strings.HasPrefix(r.URL.Path, "/v1/auth/passkeys/login/") || r.URL.Path == "/v1/public/demo/login" {
			if !authLimiter.allow(clientIP(r)) {
				writeError(w, http.StatusTooManyRequests, "too many authentication attempts; please retry shortly")
				return
			}
		}

		defer func() {
			if rec := recover(); rec != nil {
				logger.Error("http panic recovered", "request_id", reqID, "panic", rec)
				writeError(w, http.StatusInternalServerError, "internal server error")
			}
		}()

		// Cap request bodies so one client cannot exhaust memory. A few routes
		// legitimately carry larger payloads (signed TDL builds, photos, Tally batches).
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, bodyLimitFor(r))
		}

		meta := &requestAuditMeta{}
		r = r.WithContext(context.WithValue(r.Context(), reqAuditMetaKey, meta))

		start := time.Now()
		sr := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sr, r)
		durMs := time.Since(start).Milliseconds()
		ip := clientIP(r)

		logAttrs := []any{
			"request_id", reqID,
			"method", r.Method,
			"path", r.URL.Path,
			"status", sr.status,
			"duration_ms", durMs,
			"ip", ip,
		}
		if meta.UserID != "" {
			logAttrs = append(logAttrs,
				"user_id", meta.UserID,
				"company_id", meta.CompanyID,
				"role", meta.Role,
			)
		}
		if meta.SupportRequestID != "" {
			logAttrs = append(logAttrs, "support_request_id", meta.SupportRequestID)
		}
		logger.Info("http_request", logAttrs...)

		// Record every tenant API call made during an active support impersonation session.
		if meta.SupportRequestID != "" && meta.CompanyID != "" && s.Store != nil && s.Store.Pool != nil {
			auditCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = s.Store.WithTenantTx(auditCtx, meta.CompanyID, func(tx pgx.Tx) error {
				return db.LogAudit(auditCtx, tx, meta.CompanyID, meta.UserID, "SUPPORT_SESSION_API_CALL", "SUPPORT_REQUEST", meta.SupportRequestID, map[string]any{
					"request_id":  reqID,
					"method":      r.Method,
					"path":        r.URL.Path,
					"status":      sr.status,
					"duration_ms": durMs,
					"ip":          ip,
					"role":        meta.Role,
				})
			})
			cancel()
		}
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

	if s.Cfg.IsDev() && rawTok == s.Cfg.AgentLANToken {
		if companyID != "" {
			return companyID, true
		}
		return "00000000-0000-0000-0000-000000000001", true
	}
	return "", false
}

const (
	defaultBodyLimit = 2 << 20  // 2 MiB: JSON APIs, including a 250 KB logo data URL
	mediaBodyLimit   = 6 << 20  // photo uploads (handler caps at 5 MiB)
	syncBodyLimit    = 10 << 20 // Tally agent batches
	tcpBuildLimit    = 2*maxTCPArtifactBytes + (1 << 20)
)

func bodyLimitFor(r *http.Request) int64 {
	p := r.URL.Path
	switch {
	case strings.HasPrefix(p, "/v1/super-admin/tcp-builds"):
		return tcpBuildLimit
	case p == "/v1/media/upload":
		return mediaBodyLimit
	case strings.HasPrefix(p, "/v1/sync/"):
		return syncBodyLimit
	default:
		return defaultBodyLimit
	}
}

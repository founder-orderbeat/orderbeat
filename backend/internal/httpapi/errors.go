package httpapi

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// internalError logs the real error server-side and returns a generic message,
// so database and SQL details never reach the client. The request ID lets
// support match a user's report to the log line.
func (s *Server) internalError(w http.ResponseWriter, r *http.Request, err error) {
	reqID := w.Header().Get("X-Request-ID")
	slog.Error("request failed", "request_id", reqID, "method", r.Method, "path", r.URL.Path, "error", err)
	msg := "something went wrong; please try again"
	if reqID != "" {
		msg += " (ref " + reqID + ")"
	}
	writeError(w, http.StatusInternalServerError, msg)
}

// clientError sends err to the client only when it is one of our own validation
// messages. Database and driver errors (which can expose SQL, table names or
// values) are logged and replaced with a generic message.
func (s *Server) clientError(w http.ResponseWriter, r *http.Request, status int, err error) {
	if status >= 500 || isInternalErr(err) {
		if status < 500 {
			slog.Warn("request rejected", "request_id", w.Header().Get("X-Request-ID"), "path", r.URL.Path, "error", err)
			writeError(w, status, "request could not be completed")
			return
		}
		s.internalError(w, r, err)
		return
	}
	writeError(w, status, err.Error())
}

// isInternalErr reports errors that come from the database layer rather than our code.
func isInternalErr(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) || errors.Is(err, pgx.ErrNoRows) || errors.Is(err, pgx.ErrTxClosed) {
		return true
	}
	msg := err.Error()
	for _, marker := range []string{"SQLSTATE", "encode plan", "failed to encode", "failed to connect", "conn closed", "can't scan", "cannot scan", "pgx", "begin tx", "commit tx", "set rls"} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

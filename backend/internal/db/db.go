package db

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Store struct {
	Pool *pgxpool.Pool
}

func New(ctx context.Context, databaseURL string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	// The business day is India's: CURRENT_DATE and timestamps cast to dates
	// must not give yesterday between midnight and 5:30 am on a UTC server.
	cfg.ConnConfig.RuntimeParams["timezone"] = "Asia/Kolkata"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create pgx pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	return &Store{Pool: pool}, nil
}

func (s *Store) Close() {
	if s != nil && s.Pool != nil {
		s.Pool.Close()
	}
}

// WithTenantTx opens a transaction and binds app.current_company_id locally for PostgreSQL RLS enforcement.
func (s *Store) WithTenantTx(ctx context.Context, companyID string, fn func(tx pgx.Tx) error) error {
	if _, err := uuid.Parse(companyID); err != nil {
		return fmt.Errorf("invalid company_id %q: %w", companyID, err)
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, "SELECT set_config('app.current_company_id', $1, true)", companyID); err != nil {
		return fmt.Errorf("set rls tenant context: %w", err)
	}
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}

// LogAudit appends a record to audit_events inside an active tenant-scoped transaction.
func LogAudit(ctx context.Context, tx pgx.Tx, companyID, actorUserID, eventType, entityType, entityID string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal audit payload: %w", err)
	}
	var actorPtr *string
	if actorUserID != "" {
		actorPtr = &actorUserID
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO audit_events (company_id, actor_user_id, event_type, entity_type, entity_id, payload)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb)
	`, companyID, actorPtr, eventType, entityType, entityID, string(raw))
	return err
}

// TablesWithoutRowSecurity lists tables that have row-level security switched
// on but that this connection's login is NOT held to: the login owns them
// without FORCE, is a superuser, has BYPASSRLS, or (on Amazon RDS) is the master
// account. Any table listed would let one company read another's rows wherever
// a query relies on the database to keep companies apart.
func (s *Store) TablesWithoutRowSecurity(ctx context.Context) (login string, tables []string, err error) {
	if err = s.Pool.QueryRow(ctx, `SELECT current_user`).Scan(&login); err != nil {
		return "", nil, err
	}
	rows, err := s.Pool.Query(ctx, `
		SELECT c.relname FROM pg_class c
		WHERE c.relkind = 'r' AND c.relnamespace = 'public'::regnamespace
		  AND c.relrowsecurity AND NOT row_security_active(c.oid)
		ORDER BY 1
	`)
	if err != nil {
		return login, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return login, nil, err
		}
		tables = append(tables, t)
	}
	return login, tables, rows.Err()
}

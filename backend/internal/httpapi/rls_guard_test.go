package httpapi

import (
	"context"
	"testing"
	"time"

	"github.com/orderbeat/backend-api/backend/internal/config"
	"github.com/orderbeat/backend-api/backend/internal/db"
)

// Platform-wide tables that intentionally hold rows for many companies and are
// only reached through platform-role handlers.
var rlsExempt = map[string]bool{
	"license_extension_requests": true,
	"support_access_requests":    true,
}

// TestTenantTablesEnforceRLS fails if a tenant table is added without row-level
// security, or if the app's database user could bypass it (superuser,
// BYPASSRLS, or table owner).
func TestTenantTablesEnforceRLS(t *testing.T) {
	cfg := config.Load()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	store, err := db.New(ctx, cfg.DatabaseURL)
	if err != nil {
		t.Skipf("postgres not reachable: %v", err)
	}
	defer store.Close()

	rows, err := store.Pool.Query(ctx, `
		SELECT c.relname
		FROM pg_class c
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public' AND c.relkind = 'r' AND NOT c.relrowsecurity
		  AND EXISTS (SELECT 1 FROM information_schema.columns k
		              WHERE k.table_schema = 'public' AND k.table_name = c.relname AND k.column_name = 'company_id')
		ORDER BY 1`)
	if err != nil {
		t.Fatalf("query tables: %v", err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		if !rlsExempt[name] {
			t.Errorf("table %s has company_id but row-level security is not enabled", name)
		}
	}

	var super, bypass bool
	var owned int
	if err := store.Pool.QueryRow(ctx, `
		SELECT r.rolsuper, r.rolbypassrls,
		       (SELECT count(*) FROM pg_tables WHERE schemaname = 'public' AND tableowner = current_user)
		FROM pg_roles r WHERE r.rolname = current_user`).Scan(&super, &bypass, &owned); err != nil {
		t.Fatalf("inspect role: %v", err)
	}
	if super || bypass {
		t.Errorf("app database user can bypass RLS (superuser=%v bypassrls=%v); connect as orderbeat_app", super, bypass)
	}
	if owned > 0 {
		t.Errorf("app database user owns %d tables, so RLS does not apply to it; run migrations as a different user", owned)
	}
}

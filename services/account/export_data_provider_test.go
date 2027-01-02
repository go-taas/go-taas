package account

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// newProviderDB creates the production tables the provider reads using
// the real column names, so a query against a column that does not exist
// in the deployed schema fails here too.
func newProviderDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&DataExport{}))
	statements := []string{
		`CREATE TABLE IF NOT EXISTS organizations (id TEXT PRIMARY KEY, display_name TEXT, state TEXT, created_at TIMESTAMP)`,
		`CREATE TABLE IF NOT EXISTS users (id TEXT PRIMARY KEY, username TEXT, email TEXT, created_at TIMESTAMP)`,
		`CREATE TABLE IF NOT EXISTS org_members (organization_id TEXT, user_id TEXT, role TEXT, joined_at TIMESTAMP, created_at TIMESTAMP, PRIMARY KEY (organization_id, user_id))`,
		`CREATE TABLE IF NOT EXISTS api_keys (id TEXT PRIMARY KEY, name TEXT)`,
		`CREATE TABLE IF NOT EXISTS models (id TEXT PRIMARY KEY, name TEXT)`,
		`CREATE TABLE IF NOT EXISTS charge_records (
			id TEXT PRIMARY KEY, organization_id TEXT, api_key_id TEXT, model_id TEXT,
			period_start INTEGER, request_count INTEGER, prompt_tokens INTEGER,
			completion_tokens INTEGER, reasoning_tokens INTEGER, amount REAL, currency TEXT
		)`,
		`CREATE TABLE IF NOT EXISTS invoices (
			id TEXT PRIMARY KEY, bill_id TEXT, organization_id TEXT, period_start INTEGER,
			period_end INTEGER, total_cents INTEGER, currency TEXT, status TEXT, issued_at TIMESTAMP
		)`,
		`CREATE TABLE IF NOT EXISTS request_logs (
			id TEXT PRIMARY KEY, organization_id TEXT, request_id TEXT, api_key_id TEXT,
			model_id TEXT, latency_ms INTEGER, status TEXT, error TEXT,
			prompt_tokens INTEGER, completion_tokens INTEGER, created_at TIMESTAMP
		)`,
	}
	for _, stmt := range statements {
		require.NoError(t, db.Exec(stmt).Error)
	}
	t.Cleanup(func() {
		sqlDB, _ := db.DB()
		_ = sqlDB.Close()
	})
	return db
}

func TestDBExportDataProvider(t *testing.T) {
	db := newProviderDB(t)
	now := time.Now().UTC().Truncate(time.Second)
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	hour := now.Truncate(time.Hour)

	require.NoError(t, db.Exec(`INSERT INTO organizations (id, display_name, state, created_at) VALUES ('org-1', 'Org One', 'active', ?)`, now).Error)
	require.NoError(t, db.Exec(`INSERT INTO organizations (id, display_name, state, created_at) VALUES ('org-2', 'Org Two', 'active', ?)`, now).Error)
	require.NoError(t, db.Exec(`INSERT INTO users (id, username, email, created_at) VALUES ('user-1', 'alice', 'alice@example.test', ?)`, now).Error)
	require.NoError(t, db.Exec(`INSERT INTO org_members (organization_id, user_id, role, joined_at, created_at) VALUES ('org-1', 'user-1', 'member', ?, ?)`, now, now).Error)
	require.NoError(t, db.Exec(`INSERT INTO api_keys (id, name) VALUES ('key-1', 'production')`).Error)
	require.NoError(t, db.Exec(`INSERT INTO models (id, name) VALUES ('model-1', 'Qwen Test')`).Error)

	require.NoError(t, db.Exec(`INSERT INTO charge_records (id, organization_id, api_key_id, model_id, period_start, request_count, prompt_tokens, completion_tokens, reasoning_tokens, amount, currency) VALUES ('c1', 'org-1', 'key-1', 'model-1', ?, 2, 10, 20, 3, 1.5, 'CNY')`, hour.Unix()).Error)
	require.NoError(t, db.Exec(`INSERT INTO charge_records (id, organization_id, api_key_id, model_id, period_start, request_count, prompt_tokens, completion_tokens, reasoning_tokens, amount, currency) VALUES ('c2', 'org-1', 'key-1', 'model-1', ?, 1, 4, 5, 0, 0.5, 'CNY')`, hour.Add(time.Hour).Unix()).Error)
	// Another tenant's rows must never leak into org-1's export.
	require.NoError(t, db.Exec(`INSERT INTO charge_records (id, organization_id, api_key_id, model_id, period_start, request_count, prompt_tokens, completion_tokens, reasoning_tokens, amount, currency) VALUES ('c3', 'org-2', 'key-1', 'model-1', ?, 9, 99, 99, 0, 9.9, 'CNY')`, hour.Unix()).Error)

	billID := "org-1-" + month.Format("200601")
	require.NoError(t, db.Exec(`INSERT INTO invoices (id, bill_id, organization_id, period_start, period_end, total_cents, currency, status, issued_at) VALUES ('inv-1', ?, 'org-1', ?, ?, 200, 'CNY', 'issued', ?)`, billID, month.Unix(), month.AddDate(0, 1, 0).Unix(), now).Error)

	require.NoError(t, db.Exec(`INSERT INTO request_logs (id, organization_id, request_id, api_key_id, model_id, latency_ms, status, error, prompt_tokens, completion_tokens, created_at) VALUES ('rl1', 'org-1', 'req-1', 'key-1', 'model-1', 5, 'error', 'boom', 10, 20, ?)`, now).Error)
	require.NoError(t, db.Exec(`INSERT INTO request_logs (id, organization_id, request_id, api_key_id, model_id, latency_ms, status, error, prompt_tokens, completion_tokens, created_at) VALUES ('rl2', 'org-2', 'req-2', 'key-1', 'model-1', 5, 'success', '', 10, 20, ?)`, now).Error)

	provider := NewDBExportDataProvider(db)
	since := now.Add(-24 * time.Hour).Unix()
	until := now.Add(24 * time.Hour).Unix()

	// AC4/FR3.1: usage rows expose the documented aggregate fields.
	rows, err := provider.ExportRows(context.Background(), "org-1", "", ExportTypeUsage, since, until)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	assert.Equal(t, "key-1", rows[0]["api_key_id"])
	assert.Equal(t, "production", rows[0]["api_key_name"])
	assert.Equal(t, "model-1", rows[0]["model_id"])
	assert.Equal(t, "Qwen Test", rows[0]["model_name"])
	assert.Equal(t, int64(2), rows[0]["request_count"])
	assert.Equal(t, int64(10), rows[0]["input_tokens"])
	assert.Equal(t, int64(20), rows[0]["output_tokens"])
	assert.Equal(t, int64(33), rows[0]["total_tokens"])
	assert.Equal(t, 1.5, rows[0]["cost"])
	assert.Equal(t, "CNY", rows[0]["currency"])
	assert.Equal(t, formatExportTime(hour), rows[0]["bucket"])

	// AC4/FR3.2: billing rows are the monthly bills with their invoice.
	rows, err = provider.ExportRows(context.Background(), "org-1", "", ExportTypeBilling, since, until)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, billID, rows[0]["bill_id"])
	assert.Equal(t, "inv-1", rows[0]["invoice_id"])
	assert.InDelta(t, 2.0, rows[0]["amount"], 0.0001)
	assert.Equal(t, "issued", rows[0]["status"])
	assert.Equal(t, "CNY", rows[0]["currency"])
	assert.NotEmpty(t, rows[0]["created_at"])

	// AC4/FR3.3: request log rows expose the documented fields.
	rows, err = provider.ExportRows(context.Background(), "org-1", "", ExportTypeRequestLogs, since, until)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "req-1", rows[0]["request_id"])
	assert.Equal(t, "key-1", rows[0]["api_key_id"])
	assert.Equal(t, "model-1", rows[0]["model_id"])
	assert.Equal(t, int64(5), rows[0]["latency_ms"])
	assert.Equal(t, "error", rows[0]["status"])
	assert.Equal(t, "boom", rows[0]["error"])
	assert.Equal(t, int64(10), rows[0]["input_tokens"])
	assert.Equal(t, int64(20), rows[0]["output_tokens"])

	// AC4/FR3.4: the account export carries the requesting user's profile.
	rows, err = provider.ExportRows(context.Background(), "org-1", "user-1", ExportTypeAccount, 0, 0)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "user-1", rows[0]["user_id"])
	assert.Equal(t, "alice@example.test", rows[0]["email"])
	assert.Equal(t, "org-1", rows[0]["organization_id"])
	assert.Equal(t, "Org One", rows[0]["organization_name"])

	// The transitional org-only account request still returns the org.
	rows, err = provider.ExportRows(context.Background(), "org-1", "", ExportTypeAccount, 0, 0)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, "", rows[0]["user_id"])
	assert.Equal(t, "Org One", rows[0]["organization_name"])

	// AC4: unknown type returns empty.
	rows, err = provider.ExportRows(context.Background(), "org-1", "", "bogus", since, until)
	require.NoError(t, err)
	assert.Empty(t, rows)
}
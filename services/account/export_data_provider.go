package account

import (
	"context"
	"sort"
	"time"

	"gorm.io/gorm"

	"github.com/go-taas/go-taas/pkg/database"
)

// DBExportDataProvider aggregates the caller's data for an export from
// the shared database (AD4). It reads the existing charge_records,
// invoices, request_logs, organizations, users, and org_members tables
// read-only; the bills the billing surface shows are computed on read
// from charge_records, so this provider derives the same monthly groups.
type DBExportDataProvider struct {
	db *database.Manager
}

// NewDBExportDataProvider constructs a DBExportDataProvider bound to a
// GORM database.
func NewDBExportDataProvider(db *gorm.DB) *DBExportDataProvider {
	return &DBExportDataProvider{db: database.NewManager(db)}
}

// ExportRows returns the data rows for an export type and range.
func (p *DBExportDataProvider) ExportRows(ctx context.Context, orgID, userID, exportType string, since, until int64) ([]map[string]any, error) {
	switch exportType {
	case ExportTypeUsage:
		return p.usageRows(ctx, orgID, since, until)
	case ExportTypeBilling:
		return p.billingRows(ctx, orgID, since, until)
	case ExportTypeRequestLogs:
		return p.requestLogRows(ctx, orgID, since, until)
	case ExportTypeAccount:
		return p.accountRows(ctx, orgID, userID)
	default:
		return []map[string]any{}, nil
	}
}

// exportChargeRow is the subset of charge_records needed by the usage and
// billing exports.
type exportChargeRow struct {
	APIKeyID         string  `gorm:"column:api_key_id"`
	ModelID          string  `gorm:"column:model_id"`
	PeriodStart      int64   `gorm:"column:period_start"`
	RequestCount     int64   `gorm:"column:request_count"`
	PromptTokens     int64   `gorm:"column:prompt_tokens"`
	CompletionTokens int64   `gorm:"column:completion_tokens"`
	ReasoningTokens  int64   `gorm:"column:reasoning_tokens"`
	Amount           float64 `gorm:"column:amount"`
	Currency         string  `gorm:"column:currency"`
}

// usageRows exports the per-(api key, model, hour) charged usage rows.
// The FR3.1 fields carry the billing-report names so usage and billing
// exports reconcile with the billing reports.
func (p *DBExportDataProvider) usageRows(ctx context.Context, orgID string, since, until int64) ([]map[string]any, error) {
	db := p.db.DB(ctx).WithContext(ctx)
	var charges []exportChargeRow
	if err := db.Table("charge_records").
		Select("api_key_id, model_id, period_start, request_count, prompt_tokens, completion_tokens, reasoning_tokens, amount, currency").
		Where("organization_id = ? AND period_start >= ? AND period_start < ?", orgID, since, until).
		Order("period_start ASC, api_key_id ASC, model_id ASC").
		Scan(&charges).Error; err != nil {
		return nil, err
	}

	keyIDs := make([]string, 0, len(charges))
	modelIDs := make([]string, 0, len(charges))
	keySeen := map[string]bool{}
	modelSeen := map[string]bool{}
	for _, c := range charges {
		if c.APIKeyID != "" && !keySeen[c.APIKeyID] {
			keySeen[c.APIKeyID] = true
			keyIDs = append(keyIDs, c.APIKeyID)
		}
		if c.ModelID != "" && !modelSeen[c.ModelID] {
			modelSeen[c.ModelID] = true
			modelIDs = append(modelIDs, c.ModelID)
		}
	}
	keyNames, err := p.lookupNames(ctx, "api_keys", keyIDs)
	if err != nil {
		return nil, err
	}
	modelNames, err := p.lookupNames(ctx, "models", modelIDs)
	if err != nil {
		return nil, err
	}

	rows := make([]map[string]any, 0, len(charges))
	for _, c := range charges {
		rows = append(rows, map[string]any{
			"bucket":        formatExportTime(time.Unix(c.PeriodStart, 0).UTC()),
			"api_key_id":    c.APIKeyID,
			"api_key_name":  keyNames[c.APIKeyID],
			"model_id":      c.ModelID,
			"model_name":    modelNames[c.ModelID],
			"request_count": c.RequestCount,
			"input_tokens":  c.PromptTokens,
			"output_tokens": c.CompletionTokens,
			"total_tokens":  c.PromptTokens + c.CompletionTokens + c.ReasoningTokens,
			"cost":          c.Amount,
			"currency":      c.Currency,
		})
	}
	return rows, nil
}

// lookupNames resolves display names for the given ids from a
// (id, name) catalog table. Missing ids resolve to "".
func (p *DBExportDataProvider) lookupNames(ctx context.Context, table string, ids []string) (map[string]string, error) {
	out := make(map[string]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	var rows []struct {
		ID   string `gorm:"column:id"`
		Name string `gorm:"column:name"`
	}
	if err := p.db.DB(ctx).WithContext(ctx).Table(table).
		Select("id, name").Where("id IN ?", ids).Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		out[row.ID] = row.Name
	}
	return out, nil
}

// billingRows exports the organization's monthly bills (computed on read
// exactly like the billing surface: one bill per UTC month from the
// charge records) with the invoice for that bill attached when issued.
func (p *DBExportDataProvider) billingRows(ctx context.Context, orgID string, since, until int64) ([]map[string]any, error) {
	db := p.db.DB(ctx).WithContext(ctx)
	var charges []exportChargeRow
	if err := db.Table("charge_records").
		Select("period_start, amount, currency").
		Where("organization_id = ? AND period_start >= ? AND period_start < ?", orgID, since, until).
		Scan(&charges).Error; err != nil {
		return nil, err
	}

	type billBucket struct {
		monthStart int64
		amount     float64
		currency   string
	}
	buckets := make(map[int64]*billBucket)
	for _, c := range charges {
		t := time.Unix(c.PeriodStart, 0).UTC()
		monthStart := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC).Unix()
		b, ok := buckets[monthStart]
		if !ok {
			b = &billBucket{monthStart: monthStart, currency: c.Currency}
			buckets[monthStart] = b
		}
		b.amount += c.Amount
	}
	months := make([]int64, 0, len(buckets))
	for monthStart := range buckets {
		months = append(months, monthStart)
	}
	sort.Slice(months, func(i, j int) bool { return months[i] < months[j] })

	var invoices []struct {
		ID         string     `gorm:"column:id"`
		BillID     string     `gorm:"column:bill_id"`
		Status     string     `gorm:"column:status"`
		IssuedAt   *time.Time `gorm:"column:issued_at"`
		TotalCents int64      `gorm:"column:total_cents"`
	}
	if err := db.Table("invoices").
		Select("id, bill_id, status, issued_at, total_cents").
		Where("organization_id = ?", orgID).
		Scan(&invoices).Error; err != nil {
		return nil, err
	}
	byBill := make(map[string]struct {
		id         string
		status     string
		issuedAt   *time.Time
		totalCents int64
	}, len(invoices))
	for _, inv := range invoices {
		byBill[inv.BillID] = struct {
			id         string
			status     string
			issuedAt   *time.Time
			totalCents int64
		}{id: inv.ID, status: inv.Status, issuedAt: inv.IssuedAt, totalCents: inv.TotalCents}
	}

	rows := make([]map[string]any, 0, len(months))
	for _, monthStart := range months {
		b := buckets[monthStart]
		billID := orgID + "-" + time.Unix(monthStart, 0).UTC().Format("200601")
		createdAt := time.Unix(monthStart, 0).UTC()
		status := "unbilled"
		invoiceID := ""
		if inv, ok := byBill[billID]; ok {
			invoiceID = inv.id
			status = inv.status
			if inv.issuedAt != nil {
				createdAt = inv.issuedAt.UTC()
			}
		}
		rows = append(rows, map[string]any{
			"bill_id":    billID,
			"invoice_id": invoiceID,
			"amount":     b.amount,
			"currency":   b.currency,
			"status":     status,
			"created_at": formatExportTime(createdAt),
		})
	}
	return rows, nil
}

// requestLogRows exports one row per inference request.
func (p *DBExportDataProvider) requestLogRows(ctx context.Context, orgID string, since, until int64) ([]map[string]any, error) {
	var logs []struct {
		RequestID        string    `gorm:"column:request_id"`
		APIKeyID         string    `gorm:"column:api_key_id"`
		ModelID          string    `gorm:"column:model_id"`
		LatencyMs        int64     `gorm:"column:latency_ms"`
		Status           string    `gorm:"column:status"`
		Error            string    `gorm:"column:error"`
		PromptTokens     int64     `gorm:"column:prompt_tokens"`
		CompletionTokens int64     `gorm:"column:completion_tokens"`
		CreatedAt        time.Time `gorm:"column:created_at"`
	}
	if err := p.db.DB(ctx).WithContext(ctx).Table("request_logs").
		Select("request_id, api_key_id, model_id, latency_ms, status, error, prompt_tokens, completion_tokens, created_at").
		Where("organization_id = ? AND created_at >= ? AND created_at < ?", orgID, unixTime(since), unixTime(until)).
		Order("created_at ASC, request_id ASC").
		Scan(&logs).Error; err != nil {
		return nil, err
	}
	rows := make([]map[string]any, 0, len(logs))
	for _, l := range logs {
		rows = append(rows, map[string]any{
			"request_id":    l.RequestID,
			"api_key_id":    l.APIKeyID,
			"model_id":      l.ModelID,
			"latency_ms":    l.LatencyMs,
			"status":        l.Status,
			"error":         l.Error,
			"input_tokens":  l.PromptTokens,
			"output_tokens": l.CompletionTokens,
			"created_at":    formatExportTime(l.CreatedAt),
		})
	}
	return rows, nil
}

// accountRows exports the requesting user's account profile together with
// the organization it belongs to. A transitional caller with no session
// user (the X-Organization-Id-only path) has no user profile to export, so
// it gets the organization row only.
func (p *DBExportDataProvider) accountRows(ctx context.Context, orgID, userID string) ([]map[string]any, error) {
	if userID != "" {
		var rows []struct {
			UserID           string    `gorm:"column:user_id"`
			Email            string    `gorm:"column:email"`
			OrganizationID   string    `gorm:"column:organization_id"`
			OrganizationName string    `gorm:"column:organization_name"`
			CreatedAt        time.Time `gorm:"column:created_at"`
		}
		err := p.db.DB(ctx).WithContext(ctx).Table("users AS u").
			Select("u.id AS user_id, COALESCE(u.email, '') AS email, o.id AS organization_id, o.display_name AS organization_name, u.created_at AS created_at").
			Joins("JOIN org_members AS om ON om.user_id = u.id AND om.organization_id = ?", orgID).
			Joins("JOIN organizations AS o ON o.id = om.organization_id").
			Where("u.id = ?", userID).
			Scan(&rows).Error
		if err != nil {
			return nil, err
		}
		out := make([]map[string]any, 0, len(rows))
		for _, r := range rows {
			out = append(out, map[string]any{
				"user_id":           r.UserID,
				"email":             r.Email,
				"organization_id":   r.OrganizationID,
				"organization_name": r.OrganizationName,
				"created_at":        formatExportTime(r.CreatedAt),
			})
		}
		return out, nil
	}

	var orgs []struct {
		OrganizationID   string    `gorm:"column:organization_id"`
		OrganizationName string    `gorm:"column:organization_name"`
		CreatedAt        time.Time `gorm:"column:created_at"`
	}
	err := p.db.DB(ctx).WithContext(ctx).Table("organizations").
		Select("id AS organization_id, display_name AS organization_name, created_at").
		Where("id = ?", orgID).
		Scan(&orgs).Error
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(orgs))
	for _, o := range orgs {
		out = append(out, map[string]any{
			"user_id":           "",
			"email":             "",
			"organization_id":   o.OrganizationID,
			"organization_name": o.OrganizationName,
			"created_at":        formatExportTime(o.CreatedAt),
		})
	}
	return out, nil
}

// formatExportTime renders export timestamps as RFC 3339 in UTC so the
// JSON and CSV forms are stable and unambiguous.
func formatExportTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)

}

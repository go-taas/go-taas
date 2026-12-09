package provider

// Provider-model pricing (feature #48 extension).
//
// A provider model's price belongs in the billing price matrix, not in a
// parallel table: the matrix already owns versions, tiers, history, currency
// and the settlement lookup. Provider-served traffic has no serving card, so
// billing resolves the model's "default" card cell (see
// services/billing/event_consumer.go). This file therefore keeps the editable
// rates on the curated row and writes them into that exact cell when the model
// is published — the admin prices the model where they curate it, and billing
// keeps one source of truth.

import (
	"context"
	"math"
	"strings"

	"github.com/go-taas/go-taas/pkg/config"
	apierrors "github.com/go-taas/go-taas/pkg/errors"
	"github.com/go-taas/go-taas/pkg/logger"
)

// maxPricePerMillion bounds one rate; it is deliberately generous (a
// price-per-1M of this size is already absurd) but keeps NaN/Inf and typo-sized
// values out of the billing matrix.
const maxPricePerMillion = 1_000_000

// PriceWriter writes one provider model's default-card price into the billing
// matrix. It is implemented by the billing service and injected at wiring time.
type PriceWriter interface {
	SetProviderModelPrice(ctx context.Context, catalogModelID string, input, output, cached float64, currency string) error
}

// SetPriceWriter injects the billing price writer. Nil keeps provider pricing
// editable but publishing a priced model fails closed: serving an
// unpriced-but-intended-to-be-priced model would bill zero.
func (s *Service) SetPriceWriter(w PriceWriter) { s.priceWriter = w }

// validatePriceRates rejects negative, NaN and absurd rates (13010).
func validatePriceRates(rates ...float64) error {
	for _, rate := range rates {
		if math.IsNaN(rate) || math.IsInf(rate, 0) || rate < 0 || rate > maxPricePerMillion {
			return apierrors.New(apierrors.CodeProviderModelInvalid)
		}
	}
	return nil
}

// normalizeCurrency uppercases and length-checks the currency; empty means the
// platform billing currency.
func normalizeCurrency(raw string) (string, error) {
	currency := strings.ToUpper(strings.TrimSpace(raw))
	if len(currency) > 8 {
		return "", apierrors.New(apierrors.CodeProviderModelInvalid)
	}
	return currency, nil
}

// priced reports whether any rate is set.
func (m *ProviderModel) priced() bool {
	return m.InputPricePerMillion > 0 || m.OutputPricePerMillion > 0 || m.CachedPricePerMillion > 0
}

// syncModelPrice writes the row's rates into the published catalog model's
// default-card cell. An unpriced row is a no-op: the model is simply billed by
// whatever the matrix already holds (usually nothing).
func (s *Service) syncModelPrice(ctx context.Context, row *ProviderModel) error {
	if row == nil || row.CatalogModelID == "" || !row.priced() {
		return nil
	}
	if s.priceWriter == nil {
		return apierrors.Newf(apierrors.CodeInternal,
			"provider: price writer unavailable; cannot publish a priced model")
	}
	currency := row.Currency
	if currency == "" {
		if cfg := config.GetConfig(); cfg != nil {
			currency = cfg.Billing.Currency
		}
	}
	if err := s.priceWriter.SetProviderModelPrice(ctx, row.CatalogModelID,
		row.InputPricePerMillion, row.OutputPricePerMillion, row.CachedPricePerMillion, currency); err != nil {
		logger.S().Warnw("provider: price sync failed",
			"provider_id", row.ProviderID, "model_id", row.ID,
			"catalog_model_id", row.CatalogModelID, "err", err)
		return apierrors.Wrap(apierrors.CodeInternal, err, "provider: price sync failed")
	}
	return nil
}

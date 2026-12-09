package main

import (
	"context"

	billingv1 "github.com/go-taas/go-taas/proto/taas/billing/v1"

	"github.com/go-taas/go-taas/services/billing"
)

// providerPriceWriter adapts the billing price matrix to the provider
// module's pricing seam. Provider-served traffic has no serving card, so the
// rate is written to the model's "default" card cell — the same fallback the
// billing consumer resolves for an external model at settlement.
type providerPriceWriter struct {
	billing *billing.Service
}

// SetProviderModelPrice upserts the default-card price version for the
// published catalog model.
func (w providerPriceWriter) SetProviderModelPrice(
	ctx context.Context, catalogModelID string,
	input, output, cached float64, currency string,
) error {
	_, err := w.billing.SetPrice(ctx, &billingv1.SetPriceRequest{
		ModelId:               catalogModelID,
		AcceleratorType:       "default",
		InputPricePerMillion:  input,
		OutputPricePerMillion: output,
		CachedPricePerMillion: cached,
		Currency:              currency,
	})
	return err
}

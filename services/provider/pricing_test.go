package provider

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	apierrors "github.com/go-taas/go-taas/pkg/errors"
	providerv1 "github.com/go-taas/go-taas/proto/taas/provider/v1"
)

// recordedPrice is one write the fake PriceWriter saw.
type recordedPrice struct {
	catalogModelID string
	input, output  float64
	cached         float64
	currency       string
}

// fakePriceWriter captures the price sync calls.
type fakePriceWriter struct{ calls []recordedPrice }

func (f *fakePriceWriter) SetProviderModelPrice(_ context.Context, catalogModelID string, input, output, cached float64, currency string) error {
	f.calls = append(f.calls, recordedPrice{catalogModelID, input, output, cached, currency})
	return nil
}

// TestPublishSyncsProviderModelPrice covers the pricing design: the curated
// row is where an admin sets a provider model's rates, and publishing writes
// them to the published catalog model's default-card cell — the cell billing
// resolves for provider-served traffic.
func TestPublishSyncsProviderModelPrice(t *testing.T) {
	svc, _ := newProviderSvc(t)
	writer := &fakePriceWriter{}
	svc.SetPriceWriter(writer)
	providerID := createTestProvider(t, svc, "priced-provider")
	ctx := context.Background()

	added, err := svc.AddProviderModel(ctx, &providerv1.AddProviderModelRequest{
		ProviderId:            providerID,
		UpstreamModelId:       "deepseek-chat",
		DisplayName:           "DeepSeek Chat",
		InputPricePerMillion:  0.27,
		OutputPricePerMillion: 1.10,
		CachedPricePerMillion: 0.07,
		Currency:              "usd",
	})
	require.NoError(t, err)
	model := added.GetModel()
	assert.Equal(t, 0.27, model.GetInputPricePerMillion())
	assert.Equal(t, 1.10, model.GetOutputPricePerMillion())
	assert.Equal(t, 0.07, model.GetCachedPricePerMillion())
	assert.Equal(t, "USD", model.GetCurrency())

	published, err := svc.PublishProviderModel(ctx, &providerv1.PublishProviderModelRequest{
		ProviderId:       providerID,
		ModelId:          model.GetModelId(),
		TenantFacingName: "deepseek-chat-provider",
	})
	require.NoError(t, err)
	require.Len(t, writer.calls, 1, "publishing a priced model must write the billing cell")
	got := writer.calls[0]
	assert.Equal(t, published.GetCatalogModelId(), got.catalogModelID)
	assert.Equal(t, 0.27, got.input)
	assert.Equal(t, 1.10, got.output)
	assert.Equal(t, 0.07, got.cached)
	assert.Equal(t, "USD", got.currency)

	// Editing a published model's rates re-syncs immediately, so the live
	// listing cannot bill the old price.
	newInput := 0.35
	_, err = svc.UpdateProviderModel(ctx, &providerv1.UpdateProviderModelRequest{
		ProviderId:           providerID,
		ModelId:              model.GetModelId(),
		DisplayName:          "DeepSeek Chat",
		InputPricePerMillion: &newInput,
	})
	require.NoError(t, err)
	require.Len(t, writer.calls, 2)
	assert.Equal(t, 0.35, writer.calls[1].input)
	assert.Equal(t, 1.10, writer.calls[1].output, "an omitted rate keeps its stored value")
}

// TestUnpricedPublishDoesNotWrite keeps the historical flow: a model without
// an explicit provider price publishes without touching the matrix (pricing it
// later in the pricing page is still possible).
func TestUnpricedPublishDoesNotWrite(t *testing.T) {
	svc, _ := newProviderSvc(t)
	writer := &fakePriceWriter{}
	svc.SetPriceWriter(writer)
	providerID := createTestProvider(t, svc, "unpriced-provider")
	ctx := context.Background()

	added, err := svc.AddProviderModel(ctx, &providerv1.AddProviderModelRequest{
		ProviderId: providerID, UpstreamModelId: "free-model",
	})
	require.NoError(t, err)
	_, err = svc.PublishProviderModel(ctx, &providerv1.PublishProviderModelRequest{
		ProviderId: providerID, ModelId: added.GetModel().GetModelId(), TenantFacingName: "free-model-provider",
	})
	require.NoError(t, err)
	assert.Empty(t, writer.calls)
}

// TestPricedPublishFailsWithoutWriter fails closed: a priced model must not
// go live when its price cannot be written, or it would bill zero.
func TestPricedPublishFailsWithoutWriter(t *testing.T) {
	svc, _ := newProviderSvc(t)
	providerID := createTestProvider(t, svc, "no-writer-provider")
	ctx := context.Background()

	added, err := svc.AddProviderModel(ctx, &providerv1.AddProviderModelRequest{
		ProviderId: providerID, UpstreamModelId: "priced", InputPricePerMillion: 1,
	})
	require.NoError(t, err)
	_, err = svc.PublishProviderModel(ctx, &providerv1.PublishProviderModelRequest{
		ProviderId: providerID, ModelId: added.GetModel().GetModelId(), TenantFacingName: "priced-provider-model",
	})
	require.Error(t, err)
	assert.Equal(t, apierrors.CodeInternal, apierrors.CodeOf(err))
}

// TestProviderPriceValidation rejects impossible rates before they reach the
// billing matrix.
func TestProviderPriceValidation(t *testing.T) {
	svc, _ := newProviderSvc(t)
	providerID := createTestProvider(t, svc, "bad-price-provider")
	ctx := context.Background()

	for _, tc := range []float64{-1, math.NaN(), math.Inf(1), maxPricePerMillion + 1} {
		_, err := svc.AddProviderModel(ctx, &providerv1.AddProviderModelRequest{
			ProviderId: providerID, UpstreamModelId: "m", InputPricePerMillion: tc,
		})
		require.Error(t, err, "rate %v must be rejected", tc)
		assert.Equal(t, apierrors.CodeProviderModelInvalid, apierrors.CodeOf(err))
	}
}

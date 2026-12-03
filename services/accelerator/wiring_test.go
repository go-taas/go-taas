package accelerator

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	commonv1 "github.com/go-taas/go-taas/proto/taas/common/v1"
)

// TestWiringSeams covers the small adapters the composing layer uses so a
// fleet change (a new card type, the pagination bounds) is visible through
// the seams, not only through the gRPC methods.
func TestWiringSeams(t *testing.T) {
	cache := NewProjectionCache()
	cache.Replace(map[string]*AcceleratorNode{
		"n1": testNode("n1", "node-a", VendorNvidia, ReadinessReady, DevicePluginHealthy, "535",
			[]AcceleratorResource{{CardType: "A800", Allocatable: 8}}),
	})

	// Image module's card-type seam.
	imageCards, err := NewCardTypesProvider(cache).ListCardTypes(context.Background())
	require.NoError(t, err)
	require.Len(t, imageCards, 1)
	assert.Equal(t, VendorNvidia, imageCards[0].Vendor)
	assert.Equal(t, "A800", imageCards[0].CardType)

	// Optimization module's card-type seam.
	lister := NewCardTypeListerAdapter(cache)
	pairs, err := lister.ListCardTypes(context.Background())
	require.NoError(t, err)
	require.Len(t, pairs, 1)
	assert.Equal(t, VendorNvidia, pairs[0].Vendor)
	assert.Equal(t, "A800", pairs[0].CardType)

	// A worker count below 1 falls back to one consumer.
	consumer := NewSnapshotConsumer(nil, cache, 0)
	assert.Equal(t, 1, consumer.workers)
}

// TestNormalizePageBounds pins the pagination defaults and the cap.
func TestNormalizePageBounds(t *testing.T) {
	assert.Equal(t, 0, mustPage(-5, 0).offset)
	assert.Equal(t, 20, mustPage(0, 0).limit)
	assert.Equal(t, 20, mustPage(0, -1).limit)
	assert.Equal(t, 100, mustPage(0, 500).limit)
	assert.Equal(t, 7, mustPage(7, 30).offset)
}

func mustPage(offset, limit int64) struct{ offset, limit int } {
	o, l := normalizePage(&commonv1.PageRequest{Offset: offset, Limit: int32(limit)})
	return struct{ offset, limit int }{o, l}
}

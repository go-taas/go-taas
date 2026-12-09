package billing

// Platform usage overview (admin usage dashboard).
//
// This is the fleet-wide usage view: totals and distributions of cost,
// tokens and request counts by organization / project / user / model over a
// range up to a year. It reads the same settled charge records as the cost
// analytics page (one billing source of truth), so the numbers reconcile,
// while keeping its own range contract: cost analytics stays a 92-day
// investigation view, the usage dashboard is a 1-year reporting view.

import (
	"context"
	"strings"
	"time"

	billingv1 "github.com/go-taas/go-taas/proto/taas/billing/v1"

	apierrors "github.com/go-taas/go-taas/pkg/errors"
)

// usageOverviewDimensions are the distribution dimensions the platform usage
// dashboard supports.
var usageOverviewDimensions = map[string]bool{
	"organization": true,
	"project":      true,
	"user":         true,
	"model":        true,
}

// usageOverviewMaxRangeDays bounds the range: 366 days so "last year"
// (including a leap day) fits.
const usageOverviewMaxRangeDays = 366

// usageOverviewBucketSize keeps the trend readable at every range: hourly up
// to a week, daily up to four months, weekly beyond that (a year becomes 52
// points instead of 366).
func usageOverviewBucketSize(since, until int64) int64 {
	span := until - since
	switch {
	case span <= 7*24*3600:
		return 3600
	case span <= 120*24*3600:
		return 24 * 3600
	default:
		return 7 * 24 * 3600
	}
}

// validateUsageOverviewRange applies the range contract with the 366-day cap.
func validateUsageOverviewRange(since, until int64) (int64, int64, error) {
	if since == 0 && until == 0 {
		until = time.Now().Unix()
		since = until - 24*3600
	} else if until == 0 {
		until = time.Now().Unix()
	}
	if since > until || until-since > usageOverviewMaxRangeDays*24*3600 {
		return 0, 0, apierrors.New(apierrors.CodeMeteringRangeInvalid)
	}
	return since, until, nil
}

// GetUsageOverview returns the platform usage dashboard. Admin surface only:
// the user binding has no fleet-wide view (its usage pages are tenant-scoped).
func (s *Service) GetUsageOverview(ctx context.Context, req *billingv1.GetUsageOverviewRequest) (*billingv1.GetUsageOverviewResponse, error) {
	if surfaceFromContext(ctx) != SurfaceAdmin {
		return nil, apierrors.New(apierrors.CodeForbidden)
	}
	if err := s.requireAdminRole(ctx, ""); err != nil {
		return nil, err
	}
	dimension := strings.TrimSpace(req.GetDimension())
	if dimension == "" {
		dimension = "organization"
	}
	if !usageOverviewDimensions[dimension] {
		return nil, apierrors.New(apierrors.CodeCostDimensionInvalid)
	}
	since, until, err := validateUsageOverviewRange(req.GetSince(), req.GetUntil())
	if err != nil {
		return nil, err
	}
	repo, err := s.costAnalyticsRepo()
	if err != nil {
		return nil, err
	}
	bucketSize := usageOverviewBucketSize(since, until)
	buckets, breakdown, err := repo.AggregateCost(ctx, "", dimension, "", since, until, bucketSize)
	if err != nil {
		return nil, err
	}
	watermark, err := repo.DataThrough(ctx, "", since, until, bucketSize)
	if err != nil {
		return nil, err
	}

	cards := &billingv1.UsageOverviewCard{DataThrough: watermark}
	for _, b := range buckets {
		cards.TotalCostMicros += b.TotalCostMicros
		cards.TotalTokens += b.TotalTokens
		cards.RequestCount += b.RequestCount
	}
	rows := make([]*billingv1.UsageOverviewRow, 0, len(breakdown))
	for _, b := range breakdown {
		share := int64(0)
		if cards.TotalCostMicros > 0 {
			share = (b.TotalCostMicros*100 + cards.TotalCostMicros/2) / cards.TotalCostMicros
		}
		rows = append(rows, &billingv1.UsageOverviewRow{
			DimensionValue:  b.DimensionValue,
			DimensionName:   s.dimensionName(dimension, b.DimensionValue),
			TotalCostMicros: b.TotalCostMicros,
			TotalTokens:     b.TotalTokens,
			RequestCount:    b.RequestCount,
			SharePct:        share,
		})
	}
	if len(rows) > 0 {
		cards.TopDimensionValue = rows[0].DimensionValue
		cards.TopDimensionSharePct = rows[0].SharePct
	}
	series := make([]*billingv1.UsageOverviewSeriesPoint, 0, len(buckets))
	for _, b := range buckets {
		series = append(series, &billingv1.UsageOverviewSeriesPoint{
			Bucket:          b.Bucket,
			TotalCostMicros: b.TotalCostMicros,
			TotalTokens:     b.TotalTokens,
			RequestCount:    b.RequestCount,
		})
	}
	return &billingv1.GetUsageOverviewResponse{
		Response:  okResponse(),
		Cards:     cards,
		Breakdown: rows,
		Series:    series,
	}, nil
}

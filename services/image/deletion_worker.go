package image

import (
	"context"
	"time"

	"github.com/go-taas/go-taas/pkg/logger"
	"github.com/go-taas/go-taas/pkg/registry"
)

// DeletionWorker finishes image deletions: it removes the artifact the
// platform pushed into its own Harbor project, then drops the catalog row.
//
// It exists because an HTTP delete must not block on the registry round-trip
// and must not pretend success before the artifact is gone: DeleteImage marks
// the row "deleting" and this worker does the rest, so the console can show
// the image as deleting until the platform really removed it. Because the
// pending state lives in the database, a restart resumes an interrupted
// deletion instead of leaving an orphaned artifact.
type DeletionWorker struct {
	images  *Repository
	deleter Deleter
	// creds returns the registry account the platform pushes with; nil means
	// an anonymous deletion (only meaningful for a public registry).
	creds func() *registry.Credentials
	// guard re-checks that nothing still references the image right before
	// the artifact is removed, so a service created after the delete request
	// cannot lose its image.
	guard    func(ctx context.Context, imageID string) error
	interval time.Duration
	batch    int
}

// NewDeletionWorker constructs a DeletionWorker. creds and guard may be nil.
func NewDeletionWorker(
	images *Repository,
	deleter Deleter,
	creds func() *registry.Credentials,
	guard func(ctx context.Context, imageID string) error,
	interval time.Duration,
) *DeletionWorker {
	if interval <= 0 {
		interval = 2 * time.Second
	}
	return &DeletionWorker{
		images:   images,
		deleter:  deleter,
		creds:    creds,
		guard:    guard,
		interval: interval,
		batch:    20,
	}
}

// RunnerName implements server.Runner.
func (w *DeletionWorker) RunnerName() string { return "image-deletion-worker" }

// Run implements server.Runner: it sweeps pending deletions on the interval
// until ctx is cancelled.
func (w *DeletionWorker) Run(ctx context.Context) error {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	w.RunOnce(ctx)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			w.RunOnce(ctx)
		}
	}
}

// RunOnce processes up to batch rows waiting for their registry artifact to be
// removed. A row whose artifact cannot be removed (or is suddenly in use
// again) reverts to active so the operator can retry instead of losing the
// catalog entry.
func (w *DeletionWorker) RunOnce(ctx context.Context) {
	if w.deleter == nil {
		return
	}
	rows, err := w.images.ListDeleting(ctx, w.batch)
	if err != nil {
		logger.S().Warnw("image: list pending deletions failed", "err", err)
		return
	}
	for _, img := range rows {
		if err := w.deleteOne(ctx, img); err != nil {
			logger.S().Warnw("image: registry delete failed, reverting",
				"image", img.ID, "ref", img.Name+":"+img.Tag, "err", err)
			if revertErr := w.images.RevertDeleting(ctx, img.ID); revertErr != nil {
				logger.S().Warnw("image: revert deleting state failed", "image", img.ID, "err", revertErr)
			}
		}
	}
}

// deleteOne removes one artifact and drops its row. The guard runs before the
// artifact is touched: once the registry no longer has it, the row cannot go
// back to a usable image.
func (w *DeletionWorker) deleteOne(ctx context.Context, img *Image) error {
	if w.guard != nil {
		if err := w.guard(ctx, img.ID); err != nil {
			return err
		}
	}
	ref := img.Name + ":" + img.Tag
	var creds *registry.Credentials
	if w.creds != nil {
		creds = w.creds()
	}
	if err := w.deleter.Delete(ctx, ref, creds); err != nil {
		// A retried deletion finds the artifact already gone; that is the
		// outcome the operator asked for, so the row still goes away.
		if !registry.IsNotFound(err) {
			return err
		}
		logger.S().Infow("image: registry artifact already gone", "image", img.ID, "ref", ref)
	}
	return w.images.Delete(ctx, img.ID)
}

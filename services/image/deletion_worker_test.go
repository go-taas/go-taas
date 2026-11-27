package image

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	imagev1 "github.com/go-taas/go-taas/proto/taas/image/v1"

	apierrors "github.com/go-taas/go-taas/pkg/errors"
	"github.com/go-taas/go-taas/pkg/registry"
)

// fakeDeleter records registry deletions and can fail on demand.
type fakeDeleter struct {
	refs []string
	creds []*registry.Credentials
	err  error
}

func (f *fakeDeleter) Delete(_ context.Context, ref string, creds *registry.Credentials) error {
	f.refs = append(f.refs, ref)
	f.creds = append(f.creds, creds)
	return f.err
}

// TestDeleteImageMarksDeletingForOwnedArtifact proves an internal Harbor image
// is not dropped from the catalog before the registry artifact is removed: the
// row survives with a deleting state so the console can show the progress.
func TestDeleteImageMarksDeletingForOwnedArtifact(t *testing.T) {
	svc, _ := newServiceForTest(t)
	ctx := context.Background()
	setTestHarbor("hub.example.com", "admin", "secret", "taas")
	svc.SetDeleter(&fakeDeleter{})

	img := &Image{
		ID:          "img-owned",
		Name:        "hub.example.com/taas/vllm",
		Tag:         "v1",
		Accelerator: "nvidia",
		Engine:      "vllm",
	}
	require.NoError(t, svc.repo.CreateImage(ctx, img))

	_, err := svc.DeleteImage(ctx, &imagev1.DeleteImageRequest{ImageId: "img-owned"})
	require.NoError(t, err)

	row, err := svc.repo.FindByID(ctx, "img-owned")
	require.NoError(t, err)
	assert.Equal(t, ImageStateDeleting, row.State)
}

// TestDeleteImageDropsExternalRowImmediately proves an image that lives in an
// external registry has nothing to remove inside Harbor: its row goes at once.
func TestDeleteImageDropsExternalRowImmediately(t *testing.T) {
	svc, _ := newServiceForTest(t)
	ctx := context.Background()
	setTestHarbor("hub.example.com", "admin", "secret", "taas")
	svc.SetDeleter(&fakeDeleter{})

	img := &Image{
		ID:          "img-external",
		Name:        "ghcr.io/go-taas/vllm",
		Tag:         "v1",
		Accelerator: "nvidia",
		Engine:      "vllm",
	}
	require.NoError(t, svc.repo.CreateImage(ctx, img))

	_, err := svc.DeleteImage(ctx, &imagev1.DeleteImageRequest{ImageId: "img-external"})
	require.NoError(t, err)
	_, err = svc.repo.FindByID(ctx, "img-external")
	require.Error(t, err)
}

// TestDeleteWorkerRemovesArtifactThenRow proves the worker deletes the Harbor
// manifest and only then drops the catalog row.
func TestDeleteWorkerRemovesArtifactThenRow(t *testing.T) {
	svc, _ := newServiceForTest(t)
	ctx := context.Background()
	setTestHarbor("hub.example.com", "admin", "secret", "taas")
	deleter := &fakeDeleter{}
	svc.SetDeleter(deleter)

	img := &Image{ID: "img-1", Name: "hub.example.com/taas/vllm", Tag: "v1", Accelerator: "nvidia", Engine: "vllm"}
	require.NoError(t, svc.repo.CreateImage(ctx, img))
	require.NoError(t, svc.repo.MarkDeleting(ctx, "img-1"))

	worker := NewDeletionWorker(svc.repo, deleter, svc.HarborCredentials, nil, time.Millisecond)
	worker.RunOnce(ctx)

	require.Len(t, deleter.refs, 1)
	assert.Equal(t, "hub.example.com/taas/vllm:v1", deleter.refs[0])
	require.NotNil(t, deleter.creds[0])
	assert.Equal(t, "admin", deleter.creds[0].Username)
	_, err := svc.repo.FindByID(ctx, "img-1")
	assert.Error(t, err, "the catalog row must be gone once the artifact was deleted")
}

// TestDeleteWorkerTreatsMissingArtifactAsDone proves a retried deletion of an
// artifact that is already gone still drops the row instead of retrying
// forever.
func TestDeleteWorkerTreatsMissingArtifactAsDone(t *testing.T) {
	svc, _ := newServiceForTest(t)
	ctx := context.Background()
	setTestHarbor("hub.example.com", "admin", "secret", "taas")
	deleter := &fakeDeleter{err: errors.New(`registry: skopeo delete x failed: reading manifest: manifest unknown`)}
	svc.SetDeleter(deleter)

	img := &Image{ID: "img-2", Name: "hub.example.com/taas/vllm", Tag: "v2", Accelerator: "nvidia", Engine: "vllm"}
	require.NoError(t, svc.repo.CreateImage(ctx, img))
	require.NoError(t, svc.repo.MarkDeleting(ctx, "img-2"))

	NewDeletionWorker(svc.repo, deleter, svc.HarborCredentials, nil, time.Millisecond).RunOnce(ctx)

	_, err := svc.repo.FindByID(ctx, "img-2")
	assert.Error(t, err)
}

// TestDeleteWorkerRevertsWhenRegistryFails proves a failed removal keeps the
// catalog row (as active) so the operator can retry instead of losing it.
func TestDeleteWorkerRevertsWhenRegistryFails(t *testing.T) {
	svc, _ := newServiceForTest(t)
	ctx := context.Background()
	setTestHarbor("hub.example.com", "admin", "secret", "taas")
	deleter := &fakeDeleter{err: errors.New("unauthorized: authentication required")}
	svc.SetDeleter(deleter)

	img := &Image{ID: "img-3", Name: "hub.example.com/taas/vllm", Tag: "v3", Accelerator: "nvidia", Engine: "vllm"}
	require.NoError(t, svc.repo.CreateImage(ctx, img))
	require.NoError(t, svc.repo.MarkDeleting(ctx, "img-3"))

	NewDeletionWorker(svc.repo, deleter, svc.HarborCredentials, nil, time.Millisecond).RunOnce(ctx)

	row, err := svc.repo.FindByID(ctx, "img-3")
	require.NoError(t, err)
	assert.Equal(t, ImageStateActive, row.State)
}

// TestDeleteWorkerKeepsRowWhenGuardFails proves an image that became
// referenced again is never removed from Harbor: the worker reverts the row
// and leaves the artifact alone.
func TestDeleteWorkerKeepsRowWhenGuardFails(t *testing.T) {
	svc, _ := newServiceForTest(t)
	ctx := context.Background()
	setTestHarbor("hub.example.com", "admin", "secret", "taas")
	deleter := &fakeDeleter{}
	svc.SetDeleter(deleter)
	svc.SetDeleteGuard(func(context.Context, string) error {
		return apierrors.New(apierrors.CodeImageInUse)
	})

	img := &Image{ID: "img-4", Name: "hub.example.com/taas/vllm", Tag: "v4", Accelerator: "nvidia", Engine: "vllm"}
	require.NoError(t, svc.repo.CreateImage(ctx, img))
	require.NoError(t, svc.repo.MarkDeleting(ctx, "img-4"))

	NewDeletionWorker(svc.repo, deleter, svc.HarborCredentials, svc.CheckDeleteGuard, time.Millisecond).RunOnce(ctx)

	assert.Empty(t, deleter.refs, "an in-use image must not be removed from the registry")
	row, err := svc.repo.FindByID(ctx, "img-4")
	require.NoError(t, err)
	assert.Equal(t, ImageStateActive, row.State)
}

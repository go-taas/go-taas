package infer

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/go-taas/go-taas/pkg/storage"
	inferv1 "github.com/go-taas/go-taas/proto/taas/infer/v1"
	"github.com/go-taas/go-taas/services/model"
)

// TestServingConvergerPublishesRoutesForRunningServices covers the heartbeat
// that restores a model route deleted out of band: every running service gets
// a route-reconciliation event, and nothing else does.
func TestServingConvergerPublishesRoutesForRunningServices(t *testing.T) {
	seedImageRegistry(t)
	db := newInferTestDB(t)
	repo := NewInferenceServiceRepository(db)
	modelID := seedModel(t, db, "qwen-3b", "v1")

	running := seedService(t, repo, "org-1", "live", StateRunning, time.Now())
	running.ModelID = modelID
	require.NoError(t, db.Model(&InferenceService{}).Where("id = ?", running.ID).
		Update("model_id", modelID).Error)
	stopped := seedService(t, repo, "org-1", "parked", StateStopped, time.Now())
	require.NoError(t, db.Model(&InferenceService{}).Where("id = ?", stopped.ID).
		Update("model_id", modelID).Error)

	client := &recordingClient{}
	converger := NewServingConverger(repo, model.NewRepository(db), client, storage.Config{}, time.Minute)
	converger.runOnce(context.Background())

	require.Len(t, client.published, 1, "only the running service needs its state re-applied")
	var evt changeEvent
	require.NoError(t, json.Unmarshal(client.published[0].Body, &evt))
	assert.Equal(t, EventTypeReconcileRoute, evt.EventType)
	assert.Equal(t, running.ID, evt.ServiceID)
	// The route is named after the model, so the event must carry the catalog
	// name rather than the service name.
	assert.Equal(t, "qwen-3b", evt.Model.Name)

	// The event makes the controller rebuild the whole object, so it carries
	// the resolved engine image as well. An event without it would write a pod
	// template with no image, and the engine would fall back to the preset's.
	assert.Equal(t, "ghcr.io/go-taas/vllm-test:v0.6.3", evt.Image.Reference)
	assert.Equal(t, "vllm", evt.Image.Engine)
}

// TestServingConvergerKeepsStorageDelivery is the regression test for the
// converger reverting an object-store download back to the legacy PVC mount:
// the periodic desired-state rebuild must carry the same storage plan the
// original create published, not just the weights path.
func TestServingConvergerKeepsStorageDelivery(t *testing.T) {
	seedImageRegistry(t)
	db := newInferTestDB(t)
	repo := NewInferenceServiceRepository(db)
	modelID := seedModel(t, db, "qwen-3b", "v1")
	require.NoError(t, model.NewRepository(db).SetVersionStorageBackend(
		context.Background(), modelID, "v1", "archive"))

	running := seedService(t, repo, "org-1", "live", StateRunning, time.Now())
	require.NoError(t, db.Model(&InferenceService{}).Where("id = ?", running.ID).
		Update("model_id", modelID).Error)

	cfg := storage.Config{
		DefaultBackend: "archive",
		Backends: map[string]storage.Backend{
			"archive": {
				Type: storage.TypeObjectStore,
				ObjectStore: storage.ObjectStore{
					Endpoint:       "http://minio:9000",
					Region:         "us-east-1",
					Bucket:         "models",
					Prefix:         "weights",
					ForcePathStyle: true,
					Credentials: storage.Credentials{
						ExistingSecret: "minio-keys",
						AccessKeyKey:   "accessKey",
						SecretKeyKey:   "secretKey",
					},
				},
				Delivery: storage.Delivery{
					Default: storage.ModeDownload,
					Allowed: []string{storage.ModeDownload},
				},
			},
		},
	}
	client := &recordingClient{}
	converger := NewServingConverger(repo, model.NewRepository(db), client, cfg, time.Minute)
	converger.runOnce(context.Background())

	require.Len(t, client.published, 1)
	var evt changeEvent
	require.NoError(t, json.Unmarshal(client.published[0].Body, &evt))
	assert.Equal(t, "archive", evt.Model.StorageBackend)
	assert.Equal(t, storage.ModeDownload, evt.Model.Delivery)
	assert.Equal(t, "s3://models/weights/qwen-3b/v1", evt.Model.ModelURI)
	assert.Equal(t, "minio-keys", evt.Model.CredentialsSecret)
	assert.Equal(t, "http://minio:9000", evt.Model.ObjectEndpoint)
}

// TestServingConvergerRetriesASettledFailure covers the recovery half of the
// heartbeat: a service the controller gave up on is re-stated once the retry
// window has passed, so an engine that came up after the failure (a slow
// weights load, a crash loop that recovered) is picked up without an operator
// touching the service. A failure younger than the window is left alone.
func TestServingConvergerRetriesASettledFailure(t *testing.T) {
	seedImageRegistry(t)
	db := newInferTestDB(t)
	repo := NewInferenceServiceRepository(db)
	modelID := seedModel(t, db, "qwen-3b", "v1")

	stale := seedService(t, repo, "org-1", "stale", StateFailed, time.Now().UTC())
	fresh := seedService(t, repo, "org-1", "fresh", StateFailed, time.Now().UTC())
	for _, row := range []*InferenceService{stale, fresh} {
		require.NoError(t, db.Model(&InferenceService{}).Where("id = ?", row.ID).
			Update("model_id", modelID).Error)
	}
	// seedService writes the row "now"; age the settled failure past the retry
	// window so the converger picks it up. UpdateColumn skips the updated_at
	// bump GORM would otherwise apply.
	require.NoError(t, db.Model(&InferenceService{}).Where("id = ?", stale.ID).
		UpdateColumn("updated_at", time.Now().UTC().Add(-2*time.Hour)).Error)

	client := &recordingClient{}
	converger := NewServingConverger(repo, model.NewRepository(db), client, storage.Config{}, time.Minute)
	converger.runOnce(context.Background())

	require.Len(t, client.published, 1, "only the settled failure is retried")
	var evt changeEvent
	require.NoError(t, json.Unmarshal(client.published[0].Body, &evt))
	assert.Equal(t, stale.ID, evt.ServiceID)
	assert.Equal(t, "ghcr.io/go-taas/vllm-test:v0.6.3", evt.Image.Reference,
		"the retry re-states the whole desired state, not just the route")
}

// TestServingConvergerAutoscalingOnlyRestoresEnabledWorkingSet exercises the
// controller-restart path when ordinary serving convergence is disabled.
func TestServingConvergerAutoscalingOnlyRestoresEnabledWorkingSet(t *testing.T) {
	seedImageRegistry(t)
	db := newInferTestDB(t)
	repo := NewInferenceServiceRepository(db)
	modelID := seedModel(t, db, "qwen-3b", "v1")
	active := seedService(t, repo, "org-1", "autoscaled", StateRunning, time.Now())
	disabled := seedService(t, repo, "org-1", "fixed", StateRunning, time.Now())
	for _, row := range []*InferenceService{active, disabled} {
		require.NoError(t, db.Model(&InferenceService{}).Where("id = ?", row.ID).Update("model_id", modelID).Error)
	}
	require.NoError(t, db.Model(&InferenceService{}).Where("id = ?", active.ID).
		Update("autoscaling", `{"enabled":true,"min_replicas":1,"max_replicas":8,"target_concurrency":10}`).Error)
	require.NoError(t, db.Model(&InferenceService{}).Where("id = ?", disabled.ID).
		Update("autoscaling", `{"enabled":false,"min_replicas":1,"max_replicas":8,"target_concurrency":10}`).Error)
	client := &recordingClient{}
	converger := NewServingConverger(repo, model.NewRepository(db), client, storage.Config{}, time.Minute)
	converger.autoscalingOnly = true
	converger.runOnce(context.Background())
	require.Len(t, client.published, 1, "only enabled autoscaling services should be restored")
	var evt changeEvent
	require.NoError(t, json.Unmarshal(client.published[0].Body, &evt))
	assert.Equal(t, active.ID, evt.ServiceID)
	assert.Equal(t, "autoscaling_resync", evt.EventType)
	require.NotNil(t, evt.Autoscaling)
	assert.True(t, evt.Autoscaling.Enabled)
}

// TestServingConvergerWithoutComponentsIsANoOp covers a server started without
// a database or broker: the runner must not panic, and must not publish.
func TestServingConvergerWithoutComponentsIsANoOp(t *testing.T) {
	client := &recordingClient{}
	NewServingConverger(nil, nil, client, storage.Config{}, time.Minute).runOnce(context.Background())
	NewServingConverger(&InferenceServiceRepository{}, nil, nil, storage.Config{}, time.Minute).runOnce(context.Background())
	assert.Empty(t, client.published)
}

// TestNewServingConvergerFromConfigRequiresComponents keeps the wiring honest:
// the runner is only built when it has a database and a broker to work with.
func TestNewServingConvergerFromConfigRequiresComponents(t *testing.T) {
	assert.Nil(t, NewServingConvergerFromConfig(nil))
	assert.Nil(t, NewServingConvergerFromConfig(&fakeComponents{}))
}

// TestStopRepublishesSiblingModelRoute is the regression test for the outage
// this fixes: two services serve one model and therefore share one
// model-scoped HTTPRoute. Stopping one of them must re-point the route at the
// survivor *before* the teardown runs, or the survivor answers 503
// (`httproutes ... not found`) until an operator touches it.
func TestStopRepublishesSiblingModelRoute(t *testing.T) {
	seedImageRegistry(t)
	svc, client, db := newInferTestService(t)
	modelID := seedModel(t, db, "qwen-3b", "v1")

	create := func(name string) string {
		created, err := svc.CreateInferenceService(orgContext("org-1"), &inferv1.CreateInferenceServiceRequest{
			Name: name, ModelId: modelID, ModelVersion: "v1",
			ImageId: "img-vllm-nvidia", Replicas: 1, Accelerator: "nvidia",
		})
		require.NoError(t, err)
		// Both are serving: the platform can run two services of one model
		// (a canary next to the primary, for instance).
		require.NoError(t, db.Model(&InferenceService{}).Where("id = ?", created.GetServiceId()).
			Update("state", StateRunning).Error)
		return created.GetServiceId()
	}
	going := create("qwen-primary")
	survivor := create("qwen-canary")

	client.published = nil
	_, err := svc.StopInferenceService(orgContext("org-1"), &inferv1.StopInferenceServiceRequest{ServiceId: going})
	require.NoError(t, err)

	require.Len(t, client.published, 2, "the survivor's route is re-pointed before the teardown")
	var first, second changeEvent
	require.NoError(t, json.Unmarshal(client.published[0].Body, &first))
	require.NoError(t, json.Unmarshal(client.published[1].Body, &second))
	assert.Equal(t, EventTypeReconcileRoute, first.EventType)
	assert.Equal(t, survivor, first.ServiceID)
	assert.Equal(t, "qwen-3b", first.Model.Name)
	assert.Equal(t, EventTypeStop, second.EventType)
	assert.Equal(t, going, second.ServiceID)
}

// TestDeleteRepublishesSiblingModelRoute is the same guarantee on the delete
// path, including the idempotent re-publish for an already terminated row.
func TestDeleteRepublishesSiblingModelRoute(t *testing.T) {
	seedImageRegistry(t)
	svc, client, db := newInferTestService(t)
	modelID := seedModel(t, db, "qwen-3b", "v1")

	create := func(name string) string {
		created, err := svc.CreateInferenceService(orgContext("org-1"), &inferv1.CreateInferenceServiceRequest{
			Name: name, ModelId: modelID, ModelVersion: "v1",
			ImageId: "img-vllm-nvidia", Replicas: 1, Accelerator: "nvidia",
		})
		require.NoError(t, err)
		return created.GetServiceId()
	}
	going := create("qwen-primary")
	survivor := create("qwen-canary")
	require.NoError(t, db.Model(&InferenceService{}).Where("id = ?", survivor).
		Update("state", StateRunning).Error)

	client.published = nil
	_, err := svc.DeleteInferenceService(orgContext("org-1"), &inferv1.DeleteInferenceServiceRequest{ServiceId: going})
	require.NoError(t, err)

	require.Len(t, client.published, 2)
	var first changeEvent
	require.NoError(t, json.Unmarshal(client.published[0].Body, &first))
	assert.Equal(t, EventTypeReconcileRoute, first.EventType)
	assert.Equal(t, survivor, first.ServiceID)

	// A second delete is idempotent and still re-points the survivor: the
	// teardown converger replays this path, so it must not undo the failover.
	client.published = nil
	_, err = svc.DeleteInferenceService(orgContext("org-1"), &inferv1.DeleteInferenceServiceRequest{ServiceId: going})
	require.NoError(t, err)
	require.Len(t, client.published, 2)
	require.NoError(t, json.Unmarshal(client.published[0].Body, &first))
	assert.Equal(t, EventTypeReconcileRoute, first.EventType)
}

// TestStopWithoutSiblingKeepsOneEvent guards the common case: a single
// service of its model publishes only the teardown.
func TestStopWithoutSiblingKeepsOneEvent(t *testing.T) {
	seedImageRegistry(t)
	svc, client, db := newInferTestService(t)
	modelID := seedModel(t, db, "qwen-3b", "v1")

	created, err := svc.CreateInferenceService(orgContext("org-1"), &inferv1.CreateInferenceServiceRequest{
		Name: "solo", ModelId: modelID, ModelVersion: "v1",
		ImageId: "img-vllm-nvidia", Replicas: 1, Accelerator: "nvidia",
	})
	require.NoError(t, err)

	client.published = nil
	_, err = svc.StopInferenceService(orgContext("org-1"), &inferv1.StopInferenceServiceRequest{ServiceId: created.GetServiceId()})
	require.NoError(t, err)

	require.Len(t, client.published, 1)
	var evt changeEvent
	require.NoError(t, json.Unmarshal(client.published[0].Body, &evt))
	assert.Equal(t, EventTypeStop, evt.EventType)
}

// TestTeardownConvergerCarriesTheModelName covers an older gap the route fix
// exposed: the converger used to publish an empty model name, so the
// controller looked for a route named after the service and never found the
// model's real one. Its replay must now name the model and re-point the route
// at a running sibling before it tears anything down.
func TestTeardownConvergerCarriesTheModelName(t *testing.T) {
	seedImageRegistry(t)
	db := newInferTestDB(t)
	repo := NewInferenceServiceRepository(db)
	modelID := seedModel(t, db, "qwen-3b", "v1")

	stopped := seedService(t, repo, "org-1", "parked", StateStopped, time.Now())
	require.NoError(t, db.Model(&InferenceService{}).Where("id = ?", stopped.ID).
		Update("model_id", modelID).Error)
	survivor := seedService(t, repo, "org-1", "live", StateRunning, time.Now())
	require.NoError(t, db.Model(&InferenceService{}).Where("id = ?", survivor.ID).
		Update("model_id", modelID).Error)

	client := &recordingClient{}
	converger := NewTeardownConverger(repo, model.NewRepository(db), client, storage.Config{}, time.Minute)
	converger.runOnce(context.Background())

	require.Len(t, client.published, 2, "the survivor's route is re-pointed, then the teardown replays")
	var first, second changeEvent
	require.NoError(t, json.Unmarshal(client.published[0].Body, &first))
	require.NoError(t, json.Unmarshal(client.published[1].Body, &second))
	assert.Equal(t, EventTypeReconcileRoute, first.EventType)
	assert.Equal(t, survivor.ID, first.ServiceID)
	assert.Equal(t, EventTypeStop, second.EventType)
	assert.Equal(t, "qwen-3b", second.Model.Name, "the teardown must name the model, not the service")
}

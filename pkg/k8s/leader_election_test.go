package k8s

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	coordinationv1 "k8s.io/api/coordination/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

// fastElection keeps the tests short while preserving the margin between
// renewing and losing the lease.
// fastElection keeps the tests short while preserving the margin between
// renewing and losing the lease. The lease duration and deadline are whole
// seconds on purpose: the lease object stores them as seconds, and a
// sub-second duration would round to 0 and let every replica acquire.
func fastElection(identity string) LeaderElectionConfig {
	return LeaderElectionConfig{
		LockName:      "taas-controller",
		Namespace:     "taas",
		Identity:      identity,
		LeaseDuration: 2 * time.Second,
		RenewDeadline: time.Second,
		RetryPeriod:   200 * time.Millisecond,
	}
}

// leaseResource is the resource a lease lock reads and writes.
var leaseResource = coordinationv1.SchemeGroupVersion.WithResource("leases")

// versionedClient wraps the fake clientset with the optimistic concurrency a
// real API server enforces. The fake ignores resourceVersion, so without this
// two electors can both "acquire" the same lease and the test would prove
// nothing about exclusivity.
type versionedClient struct {
	*fake.Clientset
	mu       sync.Mutex
	versions map[string]int
	// failHolderUpdates makes every lease update carrying this holder fail,
	// simulating a leader that lost the API server (the way a partitioned
	// leader finds out it lost the lease).
	failHolderUpdates atomic.Value // string
}

func newVersionedClient() *versionedClient {
	client := &versionedClient{Clientset: fake.NewSimpleClientset(), versions: map[string]int{}}
	client.PrependReactor("create", "leases", func(action ktesting.Action) (bool, runtime.Object, error) {
		lease := action.(ktesting.CreateAction).GetObject().(*coordinationv1.Lease)
		client.mu.Lock()
		defer client.mu.Unlock()
		if _, err := client.Tracker().Get(leaseResource, lease.Namespace, lease.Name); err == nil {
			return true, nil, apierrors.NewAlreadyExists(
				schema.GroupResource{Group: "coordination.k8s.io", Resource: "leases"}, lease.Name)
		}
		client.versions[lease.Namespace+"/"+lease.Name] = 1
		lease.ResourceVersion = "1"
		return false, lease, nil
	})
	client.PrependReactor("update", "leases", func(action ktesting.Action) (bool, runtime.Object, error) {
		lease := action.(ktesting.UpdateAction).GetObject().(*coordinationv1.Lease)
		key := lease.Namespace + "/" + lease.Name
		client.mu.Lock()
		defer client.mu.Unlock()
		current := client.versions[key]
		if current == 0 {
			return true, nil, apierrors.NewNotFound(
				schema.GroupResource{Group: "coordination.k8s.io", Resource: "leases"}, lease.Name)
		}
		if lease.ResourceVersion != strconv.Itoa(current) {
			return true, nil, apierrors.NewConflict(
				schema.GroupResource{Group: "coordination.k8s.io", Resource: "leases"}, lease.Name,
				fmt.Errorf("the object has been modified"))
		}
		if holder, _ := client.failHolderUpdates.Load().(string); holder != "" &&
			lease.Spec.HolderIdentity != nil && *lease.Spec.HolderIdentity == holder {
			return true, nil, apierrors.NewServiceUnavailable("lease updates are blocked for this replica")
		}
		client.versions[key] = current + 1
		lease.ResourceVersion = strconv.Itoa(current + 1)
		return false, lease, nil
	})
	return client
}

// workRecorder records how many replicas ran the leader-only work.
type workRecorder struct {
	mu      sync.Mutex
	started chan string
	runs    map[string]int
}

func newWorkRecorder() *workRecorder {
	return &workRecorder{started: make(chan string, 4), runs: map[string]int{}}
}

func (w *workRecorder) start(identity string) {
	w.mu.Lock()
	w.runs[identity]++
	w.mu.Unlock()
	w.started <- identity
}

func (w *workRecorder) count(identity string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.runs[identity]
}

// TestLeaderElectionRunsExactlyOneReplica proves the lease grants the work to
// a single replica: the follower waits, and it takes over when the leader's
// context ends (a rolling restart or a crash releasing the lease).
func TestLeaderElectionRunsExactlyOneReplica(t *testing.T) {
	client := newVersionedClient()
	recorder := newWorkRecorder()

	leaderCtx, stopLeader := context.WithCancel(context.Background())
	leaderErr := make(chan error, 1)
	go func() {
		leaderErr <- RunLeaderElected(leaderCtx, client, fastElection("pod-a"), func(ctx context.Context) error {
			recorder.start("pod-a")
			<-ctx.Done()
			return nil
		})
	}()

	select {
	case identity := <-recorder.started:
		assert.Equal(t, "pod-a", identity)
	case <-time.After(10 * time.Second):
		t.Fatal("the first replica never became the leader")
	}

	followerCtx, stopFollower := context.WithCancel(context.Background())
	defer stopFollower()
	go func() {
		_ = RunLeaderElected(followerCtx, client, fastElection("pod-b"), func(ctx context.Context) error {
			recorder.start("pod-b")
			<-ctx.Done()
			return nil
		})
	}()

	// While pod-a holds the lease pod-b must not reconcile anything.
	select {
	case identity := <-recorder.started:
		t.Fatalf("a second replica started while the first held the lease: %s", identity)
	case <-time.After(700 * time.Millisecond):
	}
	assert.Equal(t, 0, recorder.count("pod-b"))

	// Hand over: the leader stops and releases the lease, the follower takes
	// over without waiting for the lease to expire.
	stopLeader()
	select {
	case err := <-leaderErr:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("the leader did not stop on context cancellation")
	}
	select {
	case identity := <-recorder.started:
		assert.Equal(t, "pod-b", identity)
	case <-time.After(10 * time.Second):
		t.Fatal("the follower never took over after the leader released the lease")
	}
	assert.Equal(t, 1, recorder.count("pod-a"))
	assert.Equal(t, 1, recorder.count("pod-b"))
}

// TestLeaderElectionLosesLeadership proves a replica that cannot renew reports
// ErrLeadershipLost instead of continuing to reconcile with a lease someone
// else may hold. Continuing is what would let two controllers overlap.
func TestLeaderElectionLosesLeadership(t *testing.T) {
	client := newVersionedClient()
	recorder := newWorkRecorder()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		errCh <- RunLeaderElected(ctx, client, fastElection("pod-a"), func(workCtx context.Context) error {
			recorder.start("pod-a")
			<-workCtx.Done()
			return workCtx.Err()
		})
	}()

	select {
	case <-recorder.started:
	case <-time.After(10 * time.Second):
		t.Fatal("the replica never became the leader")
	}

	// Simulate the lease moving away: the leader's renewals start failing, so
	// after RenewDeadline it must stop leading.
	client.failHolderUpdates.Store("pod-a")

	select {
	case err := <-errCh:
		assert.True(t, errors.Is(err, ErrLeadershipLost), "expected ErrLeadershipLost, got %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("the replica did not report the lost lease")
	}
}

// TestLeaderElectionConfigValidatesTimings proves the margin between renewing
// and the lease expiring is enforced: a misconfigured pair is rejected before
// the component starts contending.
func TestLeaderElectionConfigValidatesTimings(t *testing.T) {
	cfg := LeaderElectionConfig{
		LockName:      "taas-controller",
		LeaseDuration: 5 * time.Second,
		RenewDeadline: 10 * time.Second,
		RetryPeriod:   time.Second,
	}
	err := cfg.ApplyDefaults()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "renewDeadline")

	cfg = LeaderElectionConfig{
		LockName:      "taas-controller",
		LeaseDuration: 5 * time.Second,
		RenewDeadline: 3 * time.Second,
		RetryPeriod:   3 * time.Second,
	}
	err = cfg.ApplyDefaults()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "retryPeriod")
}

// TestLeaderElectionDefaultsFillEnvironment proves the identity and lease
// namespace come from the pod environment when the config leaves them empty,
// so a replica is identifiable in the lease and the lock lands in its own
// namespace.
func TestLeaderElectionDefaultsFillEnvironment(t *testing.T) {
	t.Setenv("POD_NAME", "taas-controller-0")
	t.Setenv("POD_NAMESPACE", "taas")
	cfg := LeaderElectionConfig{LockName: "taas-controller"}
	require.NoError(t, cfg.ApplyDefaults())
	assert.Equal(t, "taas-controller-0", cfg.Identity)
	assert.Equal(t, "taas", cfg.Namespace)
	assert.Equal(t, DefaultLeaseDuration, cfg.LeaseDuration)
	assert.Equal(t, DefaultRenewDeadline, cfg.RenewDeadline)
	assert.Equal(t, DefaultRetryPeriod, cfg.RetryPeriod)
}

// TestLeaderElectionPreflightRejectsMissingRBAC proves a replica that may not
// touch leases fails loudly at startup instead of polling forever as a silent
// follower.
func TestLeaderElectionPreflightRejectsMissingRBAC(t *testing.T) {
	client := fake.NewSimpleClientset()
	client.PrependReactor("get", "leases", func(ktesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(
			schema.GroupResource{Group: "coordination.k8s.io", Resource: "leases"}, "taas-controller", errors.New("no rule"))
	})
	cfg := fastElection("pod-a")
	err := RunLeaderElected(context.Background(), client, cfg, func(context.Context) error { return nil })
	require.Error(t, err)
	assert.True(t, IsLeaseForbidden(err) || strings.Contains(err.Error(), "leases"),
		"expected an RBAC hint, got %v", err)
}

// TestLeaseNamespaceDefaultsToPodNamespace proves a configured namespace wins
// over the environment (a deployment may place the lock elsewhere).
func TestLeaseNamespaceDefaultsToPodNamespace(t *testing.T) {
	t.Setenv("POD_NAMESPACE", "ignored")
	cfg := LeaderElectionConfig{LockName: "taas-controller", Namespace: "taas-system", Identity: "pod-a"}
	require.NoError(t, cfg.ApplyDefaults())
	assert.Equal(t, "taas-system", cfg.Namespace)
	assert.Equal(t, "pod-a", cfg.Identity)
}

// TestLeaderElectionGracefulReleasePreservesTakeoverCounter proves a graceful
// handover does not reset the lease's takeover counter. The counter is what an
// operator reads to spot a flapping leader; rewriting the record on release
// must carry it forward (client-go's own release does), otherwise every
// handover would look like the first takeover.
func TestLeaderElectionGracefulReleasePreservesTakeoverCounter(t *testing.T) {
	client := newVersionedClient()
	recorder := newWorkRecorder()

	// replica A becomes the leader (counter starts at 0).
	leaderCtx, stopLeader := context.WithCancel(context.Background())
	leaderErr := make(chan error, 1)
	go func() {
		leaderErr <- RunLeaderElected(leaderCtx, client, fastElection("pod-a"), func(ctx context.Context) error {
			recorder.start("pod-a")
			<-ctx.Done()
			return nil
		})
	}()
	select {
	case <-recorder.started:
	case <-time.After(20 * time.Second):
		t.Fatal("the first replica never became the leader")
	}
	// Capture the counter after the initial acquisition. client-go counts
	// that initial holder transition too, so a subsequent takeover must add
	// exactly one rather than assume the absolute counter starts at zero.
	transitionsBeforeTakeover := readTransitions(t, client)

	// replica B waits, then takes over when A is released: the counter must
	// increase by exactly one from the first leader's recorded baseline.
	followerCtx, stopFollower := context.WithCancel(context.Background())
	defer stopFollower()
	followerErr := make(chan error, 1)
	go func() {
		followerErr <- RunLeaderElected(followerCtx, client, fastElection("pod-b"), func(ctx context.Context) error {
			recorder.start("pod-b")
			<-ctx.Done()
			return nil
		})
	}()
	stopLeader()
	select {
	case err := <-leaderErr:
		require.NoError(t, err)
	case <-time.After(20 * time.Second):
		t.Fatal("the leader did not stop on context cancellation")
	}
	select {
	case <-recorder.started:
	case <-time.After(20 * time.Second):
		t.Fatal("the follower never took over")
	}

	transitionsAfterTakeover := readTransitions(t, client)
	require.Equal(t, transitionsBeforeTakeover+1, transitionsAfterTakeover,
		"the second holder should increment the takeover counter exactly once")

	// B's graceful release must keep the counter, not reset it. The elector
	// releases through the same releaseLease the handle calls; driving it once
	// after the elector has returned keeps the assertion deterministic (an
	// elector release can lose a race with its own in-flight renewal and then
	// fall back to letting the lease expire, which is also a valid handover).
	stopFollower()
	select {
	case <-followerErr:
	case <-time.After(20 * time.Second):
		t.Fatal("the follower did not stop on context cancellation")
	}
	releaseLease(client, fastElection("pod-b"))
	holder := readHolder(t, client)
	assert.Equal(t, "", holder, "the lease should be released, holder=%q", holder)
	assert.Equal(t, transitionsAfterTakeover, readTransitions(t, client),
		"a graceful release must preserve the takeover counter")
}

// readTransitions reads the lease's current takeover counter.
func readTransitions(t *testing.T, client *versionedClient) int32 {
	t.Helper()
	lease, err := client.CoordinationV1().Leases("taas").Get(context.Background(), "taas-controller", metav1.GetOptions{})
	require.NoError(t, err)
	if lease.Spec.LeaseTransitions == nil {
		return 0
	}
	return *lease.Spec.LeaseTransitions
}

// readHolder reads the lease's current holder identity.
func readHolder(t *testing.T, client *versionedClient) string {
	t.Helper()
	lease, err := client.CoordinationV1().Leases("taas").Get(context.Background(), "taas-controller", metav1.GetOptions{})
	require.NoError(t, err)
	if lease.Spec.HolderIdentity == nil {
		return ""
	}
	return *lease.Spec.HolderIdentity
}

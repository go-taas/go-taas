// Leader election for single-owner components (the controller).
//
// Several replicas may run: every one starts, but only the holder of a
// coordination.k8s.io Lease consumes the desired-state stream and drives the
// cluster. The lease is the arbiter, so two replicas never reconcile the same
// resources: a leader renews well inside its lease, and a replica that cannot
// renew gives up before the lease expires.

package k8s

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/leaderelection"
	"k8s.io/client-go/tools/leaderelection/resourcelock"

	"github.com/go-taas/go-taas/pkg/logger"
)

// ErrLeadershipLost reports that this replica stopped being the leader while
// it was running the leader-only work. The process must exit so its container
// restarts as a follower: continuing would mean a half-stopped consumer that
// still holds the queue.
var ErrLeadershipLost = errors.New("k8s: leadership lost")

// Leader election timing defaults. The margins are what keeps the system
// exclusive: a leader stops at RenewDeadline, and the lease only expires at
// LeaseDuration, so the next leader is never elected while the old one may
// still be working.
const (
	// DefaultLeaseDuration is how long a leader may go without renewing
	// before another replica may take over.
	DefaultLeaseDuration = 15 * time.Second
	// DefaultRenewDeadline is how long the leader keeps retrying a renewal
	// before it stops working.
	DefaultRenewDeadline = 10 * time.Second
	// DefaultRetryPeriod is the interval between acquire/renew attempts.
	DefaultRetryPeriod = 2 * time.Second
)

// LeaderElectionConfig is the resolved election configuration.
type LeaderElectionConfig struct {
	// LockName is the Lease object's name.
	LockName string
	// Namespace is the namespace holding the Lease.
	Namespace string
	// Identity names this replica in the Lease (usually the pod name).
	Identity string
	// LeaseDuration, RenewDeadline and RetryPeriod are the client-go
	// election timings.
	LeaseDuration time.Duration
	RenewDeadline time.Duration
	RetryPeriod   time.Duration
}

// ApplyDefaults fills the unset fields from the pod environment and validates
// the result. Identity and namespace come from the downward API (POD_NAME,
// POD_NAMESPACE), so a replica is identifiable in the Lease and the lock lives
// in the release namespace without a second configuration source.
func (c *LeaderElectionConfig) ApplyDefaults() error {
	if c.LockName == "" {
		return fmt.Errorf("k8s: leader election needs a lease name")
	}
	if c.Namespace == "" {
		c.Namespace = os.Getenv("POD_NAMESPACE")
	}
	if c.Namespace == "" {
		c.Namespace = "default"
	}
	if c.Identity == "" {
		c.Identity = os.Getenv("POD_NAME")
	}
	if c.Identity == "" {
		if host, err := os.Hostname(); err == nil {
			c.Identity = host
		}
	}
	if c.Identity == "" {
		c.Identity = uuid.NewString()
	}
	if c.LeaseDuration <= 0 {
		c.LeaseDuration = DefaultLeaseDuration
	}
	if c.RenewDeadline <= 0 {
		c.RenewDeadline = DefaultRenewDeadline
	}
	if c.RetryPeriod <= 0 {
		c.RetryPeriod = DefaultRetryPeriod
	}
	if c.RenewDeadline >= c.LeaseDuration {
		return fmt.Errorf("k8s: leader election renewDeadline (%s) must be shorter than leaseDuration (%s)",
			c.RenewDeadline, c.LeaseDuration)
	}
	if c.RetryPeriod >= c.RenewDeadline {
		return fmt.Errorf("k8s: leader election retryPeriod (%s) must be shorter than renewDeadline (%s)",
			c.RetryPeriod, c.RenewDeadline)
	}
	return nil
}

// leaderElectionHandle is the part of the client-go elector RunLeaderElected
// uses. The tests substitute a fake so a lost lease can be forced without a
// real API server.
type leaderElectionHandle struct {
	// run blocks until the election stops (ctx cancelled or leadership lost).
	run func(ctx context.Context)
	// release is called after a graceful stop so the lease is handed over
	// immediately instead of waiting for it to expire.
	release func()
}

// newLeaseLock builds the Lease lock this process contends for.
func newLeaseLock(client kubernetes.Interface, cfg LeaderElectionConfig) *resourcelock.LeaseLock {
	return &resourcelock.LeaseLock{
		LeaseMeta: metav1.ObjectMeta{Name: cfg.LockName, Namespace: cfg.Namespace},
		Client:    client.CoordinationV1(),
		LockConfig: resourcelock.ResourceLockConfig{
			Identity: cfg.Identity,
		},
	}
}

// newLeaderElector builds the client-go elector for cfg. It is a variable so
// tests can replace it with a deterministic fake.
//
// ReleaseOnCancel is deliberately off: client-go releases the lease inside
// renew() *before* Run returns, and Run's deferred cancel is what stops the
// leader's work. On a lost lease that order lets the work keep running while
// the release attempt blocks (up to RenewDeadline) — long enough for a standby
// to acquire the expired lease and for both replicas to write at once. With
// the release off, losing the lease stops the work immediately (work stops at
// renewDeadline, the lease only expires at leaseDuration). Graceful shutdown
// releases explicitly from RunLeaderElected, before the work is cancelled.
var newLeaderElector = func(client kubernetes.Interface, cfg LeaderElectionConfig, callbacks leaderelection.LeaderCallbacks) (*leaderElectionHandle, error) {
	lock := newLeaseLock(client, cfg)
	elector, err := leaderelection.NewLeaderElector(leaderelection.LeaderElectionConfig{
		Lock:            lock,
		LeaseDuration:   cfg.LeaseDuration,
		RenewDeadline:   cfg.RenewDeadline,
		RetryPeriod:     cfg.RetryPeriod,
		ReleaseOnCancel: false,
		Name:            cfg.LockName,
		Callbacks:       callbacks,
	})
	if err != nil {
		return nil, err
	}
	return &leaderElectionHandle{
		run: func(ctx context.Context) {
			elector.Run(ctx)
		},
		release: func() {
			releaseLease(client, cfg)
		},
	}, nil
}

// releaseLease clears the holder identity so a standby takes over on its next
// poll instead of waiting for the lease to expire. It only clears a lease this
// replica still holds, so a stale replica cannot knock out the current leader.
func releaseLease(client kubernetes.Interface, cfg LeaderElectionConfig) {
	// Give the release more room than one retry period: a renewal may still
	// be in flight when leadership ends, so the first update can lose a
	// resourceVersion race even though the lease is already ours.
	timeout := cfg.RetryPeriod * 2
	if timeout < 2*time.Second {
		timeout = 2 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	lock := newLeaseLock(client, cfg)
	for {
		record, _, err := lock.Get(ctx)
		if err != nil {
			logger.S().Warnw("leader election: release could not read the lease", "lease", cfg.LockName, "err", err)
			return
		}
		if record.HolderIdentity != cfg.Identity {
			return
		}
		now := metav1.NewTime(time.Now())
		err = lock.Update(ctx, resourcelock.LeaderElectionRecord{
			// Carry the takeover counter forward: releasing is not a takeover, so
			// the next acquisition must increment from where it was. Writing the
			// zero value here (the record's default) would make every graceful
			// handover look like the first one, and the counter would be useless
			// for spotting a flapping leader. client-go's own release preserves
			// it for the same reason.
			LeaderTransitions:    record.LeaderTransitions,
			HolderIdentity:       "",
			LeaseDurationSeconds: 1,
			AcquireTime:          now,
			RenewTime:            now,
		})
		if err == nil {
			return
		}
		select {
		case <-ctx.Done():
			logger.S().Warnw("leader election: graceful lease release failed, waiting for the lease to expire",
				"lease", cfg.LockName, "err", err)
			return
		case <-time.After(cfg.RetryPeriod / 2):
		}
	}
}

// RunLeaderElected runs work while this replica holds the Lease and returns
// when the work ends or leadership is lost.
//
// The work runs on a context that ends with leadership, so an in-flight
// reconcile stops promptly instead of finishing against a stale lease. A
// replica that never wins the election simply waits; a follower uses no
// resources beyond the lease polls.
//
// The returned error is ErrLeadershipLost when another replica took over,
// and work's own error when the work failed first.
func RunLeaderElected(ctx context.Context, client kubernetes.Interface, cfg LeaderElectionConfig, work func(ctx context.Context) error) error {
	if err := cfg.ApplyDefaults(); err != nil {
		return err
	}
	if err := preflightLease(ctx, client, cfg); err != nil {
		return err
	}
	electionCtx, cancelElection := context.WithCancel(ctx)
	defer cancelElection()

	workResult := make(chan error, 1)
	lost := make(chan struct{}, 1)
	// isLeader tracks whether this replica currently holds the lease, so a
	// graceful shutdown only releases a lease it actually owns.
	var isLeader atomic.Bool
	runOnce := func(leaderCtx context.Context) {
		isLeader.Store(true)
		defer isLeader.Store(false)
		logger.S().Infow("leader election: started leading",
			"lease", cfg.LockName, "namespace", cfg.Namespace, "identity", cfg.Identity)
		err := work(leaderCtx)
		// The lease may have been taken away while work was stopping; that
		// is a leadership loss, not a clean exit.
		select {
		case <-lost:
		default:
			workResult <- err
		}
	}

	handle, err := newLeaderElector(client, cfg, leaderelection.LeaderCallbacks{
		OnStartedLeading: runOnce,
		OnStoppedLeading: func() {
			// OnStoppedLeading also fires for our own shutdown; only a stop
			// that we did not ask for is a loss.
			if electionCtx.Err() != nil {
				return
			}
			select {
			case lost <- struct{}{}:
			default:
			}
		},
		OnNewLeader: func(identity string) {
			logger.S().Infow("leader election: current leader",
				"lease", cfg.LockName, "identity", identity, "self", cfg.Identity)
		},
	})
	if err != nil {
		return err
	}

	electorDone := make(chan struct{})
	go func() {
		defer close(electorDone)
		handle.run(electionCtx)
	}()

	select {
	case <-ctx.Done():
		// Graceful shutdown: hand the lease over first, then stop the work.
		// Releasing before cancelling keeps the write gap at the handover down
		// to the next leader's poll interval instead of the lease duration.
		if isLeader.Load() {
			handle.release()
		}
		cancelElection()
		waitDone(electorDone, cfg.RetryPeriod)
		return nil
	case err := <-workResult:
		// The work can end before the loss callback fires. If the elector
		// stopped on its own, the lease went elsewhere and this is a loss;
		// if it is still running, the work itself failed.
		if electionCtx.Err() == nil {
			select {
			case <-electorDone:
				cancelElection()
				logger.S().Errorw("leader election: leadership lost",
					"lease", cfg.LockName, "namespace", cfg.Namespace, "identity", cfg.Identity)
				return ErrLeadershipLost
			case <-time.After(cfg.RetryPeriod):
			}
		}
		cancelElection()
		return err
	case <-lost:
		logger.S().Errorw("leader election: leadership lost",
			"lease", cfg.LockName, "namespace", cfg.Namespace, "identity", cfg.Identity)
		cancelElection()
		waitDone(electorDone, cfg.RetryPeriod)
		return ErrLeadershipLost
	}
}

// waitDone waits for ch to close, bounded so a stuck elector cannot hold the
// process open after it already stopped being useful.
func waitDone(ch <-chan struct{}, timeout time.Duration) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-ch:
	case <-timer.C:
	}
}

// IsLeaseForbidden reports whether err is the API server refusing the lease
// operations, which is a misconfigured RBAC rule rather than a transient
// failure worth retrying forever.
func IsLeaseForbidden(err error) bool {
	return apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err)
}

// preflightLease verifies the pod may read the lease. A missing RBAC rule is a
// deployment bug: without this check the replica would poll forever, logging
// nothing an operator reads, and the component would look healthy while every
// replica stayed a follower.
func preflightLease(ctx context.Context, client kubernetes.Interface, cfg LeaderElectionConfig) error {
	leases := client.CoordinationV1().Leases(cfg.Namespace)
	_, err := leases.Get(ctx, cfg.LockName, metav1.GetOptions{})
	if err == nil || apierrors.IsNotFound(err) {
		return nil
	}
	if IsLeaseForbidden(err) {
		return fmt.Errorf("k8s: leader election cannot access leases in namespace %q (needs get/create/update on coordination.k8s.io/leases): %w", cfg.Namespace, err)
	}
	// Any other error (API server briefly unavailable) is retried by the
	// elector; only the permission error is fatal.
	return nil
}

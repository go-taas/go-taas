// Package infer implements the inference service lifecycle API: creating,
// scaling and deleting inference services. Desired-state changes are
// published to the message queue; the controller applies them to the
// cluster.
package infer

import (
	"context"
	"encoding/json"
	"math"
	"regexp"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"gorm.io/datatypes"
	"gorm.io/gorm"

	commonv1 "github.com/go-taas/go-taas/proto/taas/common/v1"
	inferv1 "github.com/go-taas/go-taas/proto/taas/infer/v1"
	routingv1 "github.com/go-taas/go-taas/proto/taas/routing/v1"

	acceleratorpkg "github.com/go-taas/go-taas/pkg/accelerator"
	"github.com/go-taas/go-taas/pkg/authctx"
	apierrors "github.com/go-taas/go-taas/pkg/errors"
	"github.com/go-taas/go-taas/pkg/logger"
	"github.com/go-taas/go-taas/pkg/mq"
	"github.com/go-taas/go-taas/pkg/server"
	"github.com/go-taas/go-taas/pkg/storage"
	"github.com/go-taas/go-taas/services/audit"
	"github.com/go-taas/go-taas/services/image"
	"github.com/go-taas/go-taas/services/model"
	"github.com/go-taas/go-taas/services/tenancy"
)

// ServiceName is the unique name of this service.
const ServiceName = "infer"

// Pagination and replica bounds.
const (
	listDefaultLimit = 20
	listMaxLimit     = 100
	minReplicas      = 1
	maxReplicas      = 100
)

// organizationMetadataKey is the gRPC metadata key carrying the
// organization id (set by the gateway from the X-Organization-Id
// header).
const organizationMetadataKey = "x-organization-id"

// SessionOrgResolver resolves the session's active organization
// (feature-17 AD6). It is implemented by the auth module and injected at
// wiring time. Nil until wired: the transitional X-Organization-Id
// header is used.
type SessionOrgResolver interface {
	// SessionActiveOrg returns the session's active organization, or
	// ("", nil) when no session is present (transitional access).
	SessionActiveOrg(ctx context.Context) (string, error)
}

// SessionUserResolver resolves the authenticated caller's user id from
// the session (feature #10). It is implemented by the auth module and
// injected at wiring time.
type SessionUserResolver interface {
	// SessionUserID returns the authenticated caller's user id.
	SessionUserID(ctx context.Context) (string, error)
}

// RoleGuard enforces the minimum org role on the admin infer RPCs
// (features #32/#33/#34/#35, AD). It is implemented by tenancy.RoleGuard.
type RoleGuard interface {
	RequireRole(ctx context.Context, orgID, userID, minRole string) error
}

// PlatformAdminGuard answers whether the caller is a platform
// administrator. The inference fleet is a platform-owned asset, so the admin infer
// RPCs answer to the platform, never to an organization administrator.
// It is implemented by tenancy.Service.
type PlatformAdminGuard interface {
	RequirePlatformAdmin(ctx context.Context) error
}

// roleAdmin is the minimum org role for the admin infer RPCs: the
// fleet/operator view is admin-scoped.
const roleAdmin = "admin"

// roleMember is the minimum org role for the user-realm infer RPCs
// (feature #35): the compare RPC requires the caller to be an org member.
const roleMember = "member"

// Surface constants derived from the request path (feature #29, §3.3).
const (
	// SurfaceAdmin is the admin console surface.
	SurfaceAdmin = "admin"
	// SurfaceUser is the end-user console surface.
	SurfaceUser = "user"
)

// serviceNamePattern matches DNS-safe names: lowercase alphanumerics
// and hyphens, 1-63 chars, not starting or ending with a hyphen.
var serviceNamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// Service implements the inference service lifecycle gRPC service.
type Service struct {
	inferv1.UnimplementedInferServiceServiceServer

	components server.Components
	repo       *InferenceServiceRepository
	modelRepo  *model.Repository
	mqClient   mq.Client

	// storageConfig resolves the backend a version lives in and how a
	// serving pod reads it. The zero value resolves the legacy default
	// filesystem backend, so unit tests keep the mounted-weights path.
	storageConfig storage.Config

	// orgGuard validates the transitional organization context against
	// the organizations table (feature #6). Nil until wired: unit tests
	// skip validation; main.go and FVT always wire it.
	orgGuard *tenancy.OrgGuard

	// sessionOrgResolver resolves the session's active organization for
	// the user-realm playground (feature-17 AD6). Nil until wired: the
	// transitional X-Organization-Id header is used.
	sessionOrgResolver SessionOrgResolver

	// sessionUserResolver resolves the caller's user id for the admin
	// role check (feature #10). Nil until wired: no role check.
	sessionUserResolver SessionUserResolver

	// roleGuard gates the admin infer RPCs by the caller's role in the
	// resolved org context (features #32/#33/#34/#35). Nil until wired:
	// no role check (unit tests).
	roleGuard RoleGuard
	// platformAdminGuard gates the admin infer RPCs on the platform
	// administrator role: the inference fleet belongs to the platform.
	platformAdminGuard PlatformAdminGuard

	// gatewayResolver discovers the serving gateway's in-cluster base URL
	// so the quickstart endpoint works without manual configuration. Nil
	// until wired: only infer.endpointBaseURL is consulted.
	gatewayResolver GatewayResolver

	// platformSettings supplies the operator-configured data-plane
	// hostname. Nil until wired: the static configuration wins.
	platformSettings PlatformSettingsResolver

	// projectMembers lists a user's projects, so a project grant in an
	// access policy can be matched. Nil until wired.
	projectMembers ProjectMemberLister

	// subjectLabeller resolves access-policy subject ids to display
	// labels. Nil until wired: the raw id is reported.
	subjectLabeller SubjectLabeller

	// platformAdmin reports whether the caller is a platform
	// administrator, whose operator surface is not organization-isolated.
	// Nil until wired: the caller is treated as organization-scoped.
	platformAdmin PlatformAdminResolver

	// auditRecorder is the best-effort audit recorder (feature #15, AD3).
	// Nil until wired: no audit events are produced.
	auditRecorder AuditRecorder

	// userLabelResolver resolves user ids to display labels, so the
	// deployment-event trail shows who acted instead of an opaque id.
	// Nil until wired: the raw actor id is reported.
	userLabelResolver UserLabelResolver

	// compatibilityChecker resolves the compatibility status of a
	// (model, engine, card_type) combination for deploy-time enforcement
	// (feature #19, AD13). Nil until wired: no matrix check is applied.
	compatibilityChecker image.CompatibilityChecker

	// loadTestRepo persists load-test runs (feature #20). Wired lazily
	// from the shared components.
	loadTestRepo *LoadTestRepository
	// loadTestRunner executes load tests asynchronously (feature #20,
	// AD12). Nil until wired: CreateLoadTest fails closed (10311).
	loadTestRunner *LoadTestRunner
	// systemCredentialProvider resolves the synthetic platform
	// credential for the load-test runner (feature #20, AD11). Nil until
	// wired: CreateLoadTest fails closed (10311).
	systemCredentialProvider SystemCredentialProvider

	// logFetcher reads a service's container logs from the Kubernetes
	// API through the Controller (feature #33, AD2). Nil until wired:
	// the log RPCs fail closed (10301).
	logFetcher LogFetcher

	// deploymentEventRepo persists the deployment event trail (feature
	// #34, AD2). Wired lazily from the shared components.
	deploymentEventRepo *DeploymentEventRepository

	// routingPolicyRepo persists routing policies, revisions and the
	// publication outbox (feature #45, §4.1). Wired lazily from the
	// shared components.
	routingPolicyRepo *RoutingPolicyRepository

	// templateRepo persists engine-parameter templates. Production resolves
	// it lazily from the components; tests and FVT inject it directly.
	templateRepo *EngineParamTemplateRepository

	// externalProxy proxies a published external model on the metered path
	// (feature #48, AD14). It is implemented by the provider module and
	// injected at wiring time. Nil until wired: an external playground
	// request fails closed.
	externalProxy ExternalModelProxy

	// playgroundKeyVerifier checks the API key a playground call was given
	// before it is forwarded, so an invalid key never returns a completion.
	playgroundKeyVerifier PlaygroundKeyVerifier

	// compareCost prices a comparison result. Production wires the billing
	// module; nil leaves cost at zero rather than inventing a rate.
	compareCost CompareCostEstimator

	// routingResolver resolves a routing group name to an ordered
	// attempt list (feature #49, AD14). It is implemented by the routing
	// module and injected at wiring time. Nil until wired: a virtual
	// playground request fails closed.
	routingResolver RoutingResolver

	// poolNameResolver resolves a vGPU pool's display name for the service
	// projection. Nil until the composing layer wires the vgpu service.
	poolNameResolver PoolNameResolver
	// sliceValidator validates a vGPU slice request at deploy time
	// (feature #52, AD13). It is implemented by the vgpu module and
	// injected at wiring time. Nil until wired: a slice request fails
	// closed (13403).
	sliceValidator SliceValidator

	// incidentReader reads a service's active incident for the tenant
	// status banner (feature #53, AD10). It is implemented by the fault
	// module and injected at wiring time. Nil until wired: the status
	// reports healthy.
	incidentReader IncidentReader

	// clusterResolver resolves the cluster a service is placed on at
	// deploy time (feature #40, AD7/AD8). Nil until wired: the service
	// is created without a cluster (single-cluster installs).
	clusterResolver ClusterResolver
}

// ClusterResolver resolves the cluster a new inference service is placed
// on (feature #40, AD7/AD8). It is implemented by the cluster module and
// injected at wiring time.
type ClusterResolver interface {
	// ResolveCluster returns the cluster id to place a service on. A
	// requested id is validated (must be an active cluster); an empty
	// request resolves to the platform default cluster (the configured
	// default, else the first active cluster). It returns 12401 when the
	// requested cluster is unknown and 12403 when it is disabled.
	ResolveCluster(ctx context.Context, requested string) (string, error)
}

// IncidentReader reads a service's active incident for the tenant
// status banner (feature #53, AD10). It is implemented by the fault
// module and injected at wiring time.
type IncidentReader interface {
	// ActiveIncidentForService returns the active incident for a
	// service, or nil when healthy.
	ActiveIncidentForService(ctx context.Context, serviceID string) (ServiceIncident, bool, error)
}

// ServiceIncident is the masked incident projection for the tenant
// banner (feature #53, AD10).
type ServiceIncident struct {
	IncidentID string
	Severity   string
	Status     string
	RootCause  string
	Message    string
}

// SliceValidator validates a vGPU slice request at deploy time (feature
// #52, AD13). It is implemented by the vgpu module and injected at
// wiring time.
type SliceValidator interface {
	// ValidateSlice returns the resolved slice template (memory GiB,
	// compute %) when the pool exists, is granted to the org, and the
	// template exists in the pool. It returns 13403 otherwise.
	ValidateSlice(ctx context.Context, orgID, poolID, templateID string) (SliceTemplateInfo, error)
}

// SliceTemplateInfo is the resolved slice template for a deploy
// (feature #52, AD13).
type SliceTemplateInfo struct {
	MemoryGiB  int64
	ComputePct int64
	// PoolLabelKey and PoolLabelValue are the pool's node-label selector
	// resolved with the template. They pin the service's pods to the
	// pool's member nodes.
	PoolLabelKey   string
	PoolLabelValue string
	// PlacementPolicy is the pool's binpack | spread | mutex policy,
	// written as the pods' HAMi GPU-scheduler-policy annotation.
	PlacementPolicy string
}

// ExternalModelProxy proxies a published external model on the metered path
// (feature #48, AD14). It is implemented by the provider module and injected
// at wiring time — the same setter pattern as SetModelAuthorizer. The
// production data plane (Envoy + Wasm) consumes the frozen
// ResolveExternalModel contract instead.
type ExternalModelProxy interface {
	// ProxyExternalChat resolves the catalog model, proxies an
	// OpenAI-compatible chat completion to the provider with the decrypted
	// key, emits a metering event (success or failure) and returns the
	// upstream body. Upstream 401/403 -> 13012; upstream 5xx/timeout ->
	// 13013; a disabled provider -> 13011; an unpublished model -> 13015.
	ProxyExternalChat(ctx context.Context, modelID, orgID, apiKeyID string, body []byte) ([]byte, error)
}

// RoutingResolver resolves a routing group name to an ordered attempt
// list (feature #49, AD14). It is implemented by the routing module and
// injected at wiring time — the same setter pattern as
// SetExternalModelProxy.
type RoutingResolver interface {
	// ResolveRoutingGroup resolves the group name against the caller's
	// org/key context and returns the ordered attempt list with the
	// matched rule and skipped candidates. Unknown group -> 13101;
	// disabled -> 13110; no eligible candidate -> 13109.
	ResolveRoutingGroup(ctx context.Context, req *routingv1.ResolveRoutingGroupRequest) (*routingv1.ResolveRoutingGroupResponse, error)
	// RecordDecision persists the decision trail for the decisions page
	// (feature #49, AD12). Best-effort: the caller never fails on it.
	RecordDecision(ctx context.Context, res *routingv1.ResolveRoutingGroupResponse, requestID, groupName, selectedModelID, selectedModelName string, outcomes map[string]string) error
}

// PlaygroundKeyVerifier checks the API key a playground call was given,
// before the call is forwarded. The data-plane gateway verifies keys on the
// public route, but the control plane reaches the engine over the in-cluster
// service, which carries no plugin — without this check a bogus key would
// still return a completion (and would not be metered). It is implemented by
// the auth module, which owns the hash comparison, revocation, expiry and
// model scope, so there is exactly one implementation of those rules.
type PlaygroundKeyVerifier interface {
	// VerifyPlaygroundKey checks the plaintext key for the model and returns
	// the verified key's identity so a proxied playground call can be
	// metered under the key that authorized it. An invalid, revoked or
	// expired key returns a business error (10028/10029/10030); a key
	// scoped to other models returns 10039; a key whose organization cannot
	// use the model returns 10105.
	VerifyPlaygroundKey(ctx context.Context, plaintext, model, orgID string) (string, error)
}

// AuditRecorder is the best-effort, non-fatal audit recorder seam
// (feature #15, AD3). It is implemented by the audit module and injected
// at wiring time.
type AuditRecorder interface {
	// Record writes one audit event best-effort; it never returns an
	// error.
	Record(ctx context.Context, ev *audit.AuditEvent)
}

// New constructs the inference service from the shared server
// components.
func New(components server.Components) *Service {
	return &Service{components: components}
}

// SetStorageConfig installs the model storage configuration. Serving uses it
// to turn a version into a concrete delivery plan (mount, download or cache).
func (s *Service) SetStorageConfig(cfg storage.Config) { s.storageConfig = cfg }

// SetOrgGuard injects the tenancy read guard (the SetDeleteModelGuard
// pattern). Production and FVT wire it; unit tests leave it nil so
// checkOrg no-ops.
func (s *Service) SetOrgGuard(g *tenancy.OrgGuard) { s.orgGuard = g }

// SetSessionOrgResolver injects the session-organization resolver used
// by the user-realm playground (feature-17 AD6). Production and FVT wire
// the auth service; unit tests may inject a fake.
func (s *Service) SetSessionOrgResolver(r SessionOrgResolver) { s.sessionOrgResolver = r }

// SetSessionUserResolver injects the session-user resolver used by the
// admin role check (feature #10).
func (s *Service) SetSessionUserResolver(r SessionUserResolver) { s.sessionUserResolver = r }

// SetRoleGuard injects the org role guard that gates the admin infer
// RPCs by the caller's role (features #32/#33/#34/#35).
func (s *Service) SetRoleGuard(g RoleGuard) { s.roleGuard = g }

// SetPlatformAdminGuard injects the platform-administrator gate. When it
// is wired (production and FVT) the admin RPCs answer to the platform
// alone; a unit test that leaves it nil keeps the org-role fallback below
// so the org guard can be exercised on its own.
func (s *Service) SetPlatformAdminGuard(g PlatformAdminGuard) { s.platformAdminGuard = g }

// GatewayResolver discovers the in-cluster base URL of the serving gateway
// (the data plane's Envoy Gateway), "http://host:port" or "" when none is
// discoverable. It is implemented in the server wiring layer, which owns the
// Kubernetes client.
type GatewayResolver interface {
	InferenceGatewayURL(ctx context.Context) string
}

// PlatformSettingsResolver supplies the operator-configured data-plane
// endpoint. hostname is what users are told to call (no scheme, no path);
// scheme is "http" or "https"; internalURL is the in-cluster origin the
// platform itself calls, and is empty when it should be discovered.
type PlatformSettingsResolver interface {
	InferenceGateway(ctx context.Context) (hostname, scheme, internalURL string, err error)
}

// SetGatewayResolver injects the serving-gateway discovery seam.
func (s *Service) SetGatewayResolver(r GatewayResolver) { s.gatewayResolver = r }

// SetPlatformSettings resolves the operator-configured data-plane
// endpoint (hostname, scheme and in-cluster URL). It is implemented by the
// runtime module and injected at wiring time. Nil until wired: only the
// static configuration and gateway discovery are consulted.
func (s *Service) SetPlatformSettings(r PlatformSettingsResolver) { s.platformSettings = r }

// PlatformAdminResolver reports whether the caller carries the
// platform-admin role. It is implemented by the tenancy module and injected
// at wiring time, so the operator surface can list every organization's
// inference services without importing tenancy's role model here.
type PlatformAdminResolver interface {
	IsPlatformAdmin(ctx context.Context) (bool, error)
}

// SetPlatformAdminResolver injects the platform-administrator check.
func (s *Service) SetPlatformAdminResolver(r PlatformAdminResolver) { s.platformAdmin = r }

// SetAuditRecorder injects the best-effort audit recorder (feature #15,
// AD3). Production wires the audit module; unit tests may inject a fake.
func (s *Service) SetAuditRecorder(r AuditRecorder) { s.auditRecorder = r }

// UserLabelResolver resolves user ids to display labels. It is the auth
// module's ResolveUserLabels injected at wiring time, so the deployment
// history can show a readable actor name.
type UserLabelResolver interface {
	ResolveUserLabels(ctx context.Context, userIDs []string) (map[string]string, error)
}

// SetUserLabelResolver injects the actor display-name resolver.
func (s *Service) SetUserLabelResolver(r UserLabelResolver) { s.userLabelResolver = r }

// SetSliceValidator injects the vGPU slice validator (feature #52,
// AD13). Production wires the vgpu module; unit tests may inject a fake.
func (s *Service) SetSliceValidator(v SliceValidator) { s.sliceValidator = v }

// SetIncidentReader injects the fault incident reader (feature #53,
// AD10). Production wires the fault module; unit tests may inject a
// fake.
func (s *Service) SetIncidentReader(r IncidentReader) { s.incidentReader = r }

// SetCompatibilityChecker installs the compatibility matrix checker for
// deploy-time enforcement (feature #19, AD13). It must be called before
// serving.
func (s *Service) SetCompatibilityChecker(c image.CompatibilityChecker) {
	s.compatibilityChecker = c
}

// SetSystemCredentialProvider installs the narrow accessor for the
// synthetic platform credential the load-test runner presents to the
// inference endpoint (feature #20, AD11). Production wires the auth
// service; unit tests may inject a fake.
func (s *Service) SetSystemCredentialProvider(p SystemCredentialProvider) {
	s.systemCredentialProvider = p
}

// SetLoadTestRunner installs the async load-test runner (feature #20).
// It must be called before serving; without it a load test cannot be
// created (10311). The enable/disable kill switch is a startup decision
// made at wiring time (main.go), so this path never reads global config.
func (s *Service) SetLoadTestRunner(r *LoadTestRunner) { s.loadTestRunner = r }

// SetLogFetcher installs the read-only log-fetch seam (feature #33,
// AD2). Production wires the controller-backed implementation; unit
// tests may inject a fake. Without it the log RPCs fail closed.
func (s *Service) SetLogFetcher(f LogFetcher) { s.logFetcher = f }

// SetExternalModelProxy installs the external-model proxy seam (feature
// #48, AD14). Production wires the provider module; unit tests may inject
// a fake. Without it an external playground request fails closed.
func (s *Service) SetExternalModelProxy(p ExternalModelProxy) { s.externalProxy = p }

// SetPlaygroundKeyVerifier installs the playground key check (see
// PlaygroundKeyVerifier). Production wires the auth module; a nil verifier
// leaves the playground unauthenticated at the control plane, which only a
// unit test should do.
func (s *Service) SetPlaygroundKeyVerifier(v PlaygroundKeyVerifier) { s.playgroundKeyVerifier = v }

// SetCompareCostEstimator installs the pricing seam for model comparison
// results. Production wires the billing module; without it the cost column
// stays zero.
func (s *Service) SetCompareCostEstimator(e CompareCostEstimator) { s.compareCost = e }

// SetRoutingResolver installs the routing-group resolver seam (feature
// #49, AD14). Production wires the routing module; unit tests may inject
// a fake. Without it a virtual playground request fails closed.
func (s *Service) SetRoutingResolver(r RoutingResolver) { s.routingResolver = r }

// SetClusterResolver installs the cluster-placement resolver seam
// (feature #40, AD7/AD8). Production wires the cluster module; unit
// tests may inject a fake. Without it a service is created without a
// cluster (single-cluster installs).
func (s *Service) SetClusterResolver(r ClusterResolver) { s.clusterResolver = r }

// recordAudit writes one audit event best-effort (feature #15, AD3). A
// recorder failure is logged and never fails or rolls back the mutation.
func (s *Service) recordAudit(ctx context.Context, ev *audit.AuditEvent) {
	if s.auditRecorder == nil {
		return
	}
	s.auditRecorder.Record(ctx, ev)
}

// resolveOrg returns the organization context for the user-realm
// playground (feature-17 AD6): the session's active org when a session
// is present, otherwise the transitional X-Organization-Id header.
func (s *Service) resolveOrg(ctx context.Context) (string, error) {
	if s.sessionOrgResolver != nil {
		if org, err := s.sessionOrgResolver.SessionActiveOrg(ctx); err != nil {
			return "", err
		} else if org != "" {
			return org, nil
		}
	}
	org, err := resolveOrganizationID(ctx)
	if err != nil && authctx.IsPlatformAdmin(ctx) {
		// A platform administrator belongs to no organization: the platform
		// console is platform-wide, so an empty organization is a valid
		// context. Reads then span every organization (or return nothing);
		// a write still needs a real, active organization.
		return "", nil
	}
	return org, err
}

// clientEndpoints returns the endpoints a caller should use for a
// service: the platform inference gateway's public base URL. It falls back
// to the stored (in-cluster) endpoints when the platform has no gateway
// configured, so the field is never empty for a running service.
func (s *Service) clientEndpoints(ctx context.Context, row *InferenceService) []string {
	if resolved := s.resolveGatewaySettings(ctx); resolved.publicBaseURL != "" {
		return []string{resolved.publicBaseURL + "/v1"}
	}
	return row.Endpoints
}

// findService returns a service by id. Inference services are platform
// assets (like images), so nothing is scoped by organization: every
// management RPC resolves the row directly. Who may *use* a service is a
// separate question, answered by its access policy.
func (s *Service) findService(ctx context.Context, repo *InferenceServiceRepository, serviceID string) (*InferenceService, error) {
	return repo.FindByID(ctx, serviceID)
}

// checkOrg validates the org context: existence on reads, active
// state on gated writes. No-op when the guard is not wired.
func (s *Service) checkOrg(ctx context.Context, orgID string, requireActive bool) error {
	if s.orgGuard == nil {
		return nil
	}
	if requireActive {
		return s.orgGuard.RequireActive(ctx, orgID)
	}
	return s.orgGuard.RequireExists(ctx, orgID)
}

// requireAdminRole enforces the minimum org role on the admin infer RPCs
// (features #32/#33/#34/#35). The RoleGuard resolves the caller from a
// session; in the transitional (session-less) path there is no session
// user to check, so the check is skipped and the org header itself is
// the access boundary (feature-17 AD6).
func (s *Service) requireAdminRole(ctx context.Context, orgID string) error {
	if s.platformAdminGuard != nil {
		return s.platformAdminGuard.RequirePlatformAdmin(ctx)
	}
	if s.roleGuard == nil || orgID == "" {
		return nil
	}
	userID, hasSession, err := s.resolveSessionActor(ctx)
	if err != nil {
		return err
	}
	if !hasSession {
		return nil
	}
	return s.roleGuard.RequireRole(ctx, orgID, userID, roleAdmin)
}

// requireMemberRole enforces the minimum org role on the user-realm
// infer RPCs (feature #35, AD). The compare RPC is end-user surface but
// still requires the caller to be an org member (10036 for a non-member
// session). The RoleGuard resolves the caller from a session; in the
// transitional (session-less) path there is no session user to check, so
// the check is skipped and the org header itself is the access boundary.
func (s *Service) requireMemberRole(ctx context.Context, orgID string) error {
	if s.roleGuard == nil || orgID == "" {
		return nil
	}
	userID, hasSession, err := s.resolveSessionActor(ctx)
	if err != nil {
		return err
	}
	if !hasSession {
		return nil
	}
	return s.roleGuard.RequireRole(ctx, orgID, userID, roleMember)
}

// resolveSessionActor returns the caller's user id and whether a session
// is present.
func (s *Service) resolveSessionActor(ctx context.Context) (string, bool, error) {
	if s.sessionUserResolver == nil {
		return "", false, nil
	}
	userID, err := s.sessionUserResolver.SessionUserID(ctx)
	if err == nil && userID != "" {
		return userID, true, nil
	}
	if err != nil && apierrors.CodeOf(err) != apierrors.CodeSessionInvalid {
		return "", false, err
	}
	return "", false, nil
}

// surfaceFromContext derives the infer surface from the request path.
// The surface is a property of the binding, never a request field
// (feature #29, §3.3). The gateway forwards the request path in the
// x-request-path metadata; the admin prefix maps to "admin", everything
// else to "user".
func surfaceFromContext(ctx context.Context) string {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return SurfaceUser
	}
	paths := md.Get("x-request-path")
	if len(paths) > 0 && strings.HasPrefix(paths[0], "/api/v1/admin/") {
		return SurfaceAdmin
	}
	return SurfaceUser
}

// NewWithDependencies constructs a Service with explicit dependencies
// (tests, tools).
func NewWithDependencies(
	repo *InferenceServiceRepository,
	modelRepo *model.Repository,
	mqClient mq.Client,
	deploymentEventRepo *DeploymentEventRepository,
) *Service {
	return &Service{
		repo:                repo,
		modelRepo:           modelRepo,
		mqClient:            mqClient,
		deploymentEventRepo: deploymentEventRepo,
		routingPolicyRepo:   NewRoutingPolicyRepository(repo.DB(context.Background())),
		templateRepo:        NewEngineParamTemplateRepository(repo.DB(context.Background())),
	}
}

// NewForFVT constructs a Service bound to a test database and MQ
// client for FVT.
func NewForFVT(db *gorm.DB, mqClient mq.Client) *Service {
	return NewWithDependencies(
		NewInferenceServiceRepository(db),
		model.NewRepository(db),
		mqClient,
		NewDeploymentEventRepository(db),
	)
}

// MigrateSchemaForFVT applies the infer schema (inference_services,
// autoscaling_policy, load_tests, deployment_events, routing_policies,
// routing_policy_revisions, routing_policy_outbox) to the given
// database. FVT-only helper.
func MigrateSchemaForFVT(db *gorm.DB) error {
	if err := db.AutoMigrate(&InferenceService{}, &AutoscalingPolicy{}, &LoadTest{}, &DeploymentEvent{}, &RoutingPolicy{}, &RoutingPolicyRevision{}, &RoutingPolicyOutbox{}, &InferenceServiceAccess{}); err != nil {
		return err
	}
	if err := applyInferenceServiceNameIndex(db); err != nil {
		return err
	}
	return NewAutoscalingPolicyRepository(db).SeedDefault(context.Background())
}

// inferenceServiceNameIndex is the partial unique index that keeps service
// names unique among non-terminated rows. A terminated service therefore
// frees its name for reuse: deleting a service and deploying a new one with
// the same name is allowed.
//
// Service names are platform-wide (see NameTaken), so the index is on name
// alone: an organization-scoped index would let two organizations race past
// the pre-check and both insert the same name. The historical non-partial
// unique index (idx_infer_services_org_name) and the first iteration of the
// partial index (organization_id, name) are dropped first; a plain unique
// index cannot express "ignore terminated rows".
const (
	dropLegacyNameIndex   = `DROP INDEX IF EXISTS idx_infer_services_org_name`
	dropOrgNameIndex      = `DROP INDEX IF EXISTS uq_infer_services_org_name_active`
	createActiveNameIndex = `CREATE UNIQUE INDEX IF NOT EXISTS uq_infer_services_name_active ON inference_services(name) WHERE state <> 'terminated'`
	// createOrgNameIndex is the fallback when an installation already has
	// the same active name under two organizations: the platform-wide index
	// cannot be built until an operator resolves those rows, and blocking
	// startup would be worse than keeping the narrower guard.
	createOrgNameIndex = `CREATE UNIQUE INDEX IF NOT EXISTS uq_infer_services_org_name_active ON inference_services(organization_id, name) WHERE state <> 'terminated'`
)

// applyInferenceServiceNameIndex replaces the legacy unique name index with
// the partial, platform-wide one. It is idempotent and safe to run on every
// boot.
func applyInferenceServiceNameIndex(db *gorm.DB) error {
	if err := db.Exec(dropLegacyNameIndex).Error; err != nil {
		return err
	}
	if err := db.Exec(dropOrgNameIndex).Error; err != nil {
		return err
	}
	createErr := db.Exec(createActiveNameIndex).Error
	if createErr == nil {
		return nil
	}
	logger.S().Warnw("infer: platform-wide service-name index could not be created, "+
		"resolving duplicate active names is required; falling back to the org-scoped index", "err", createErr)
	return db.Exec(createOrgNameIndex).Error
}

// AttachToServer implements server.Service.
func (s *Service) AttachToServer(grpcServer *grpc.Server) {
	inferv1.RegisterInferServiceServiceServer(grpcServer, s)
}

// ServiceName implements server.Service.
func (s *Service) ServiceName() string { return ServiceName }

// GetServiceHandlerRegisterFn implements server.ServiceWithGateway.
func (s *Service) GetServiceHandlerRegisterFn() server.ServiceHandlerRegisterFn {
	return inferv1.RegisterInferServiceServiceHandler
}

// Migrate applies the infer schema through the components' database.
func (s *Service) Migrate(ctx context.Context) error {
	db, err := s.gormDB()
	if err != nil {
		return err
	}
	if err := db.WithContext(ctx).AutoMigrate(&InferenceService{}, &AutoscalingPolicy{}, &LoadTest{}, &DeploymentEvent{}, &RoutingPolicy{}, &RoutingPolicyRevision{}, &RoutingPolicyOutbox{}, &InferenceServiceAccess{}, &EngineParamTemplate{}); err != nil {
		return err
	}
	// Replace the legacy unique name index with the partial one so a
	// terminated service frees its name for reuse.
	if err := applyInferenceServiceNameIndex(db); err != nil {
		return err
	}
	// Seed the singleton global-default policy (feature #16, §4.3): the
	// global policy always exists.
	policyRepo := NewAutoscalingPolicyRepository(db)
	return policyRepo.SeedDefault(ctx)
}

// gormDB resolves the *gorm.DB handle from the components.
func (s *Service) gormDB() (*gorm.DB, error) {
	if s.components == nil || s.components.DB() == nil {
		return nil, apierrors.Newf(apierrors.CodeInternal, "infer: database component unavailable")
	}
	raw := s.components.DB().GormDB()
	db, ok := raw.(*gorm.DB)
	if !ok {
		return nil, apierrors.Newf(apierrors.CodeInternal, "infer: unexpected db handle type %T", raw)
	}
	return db, nil
}

// repository lazily resolves the inference service repository.
func (s *Service) repository() (*InferenceServiceRepository, error) {
	if s.repo != nil {
		return s.repo, nil
	}
	db, err := s.gormDB()
	if err != nil {
		return nil, err
	}
	s.repo = NewInferenceServiceRepository(db)
	return s.repo, nil
}

// modelRepository lazily resolves the model repository.
func (s *Service) modelRepository() (*model.Repository, error) {
	if s.modelRepo != nil {
		return s.modelRepo, nil
	}
	db, err := s.gormDB()
	if err != nil {
		return nil, err
	}
	s.modelRepo = model.NewRepository(db)
	return s.modelRepo, nil
}

// servedModelName resolves the catalog name of the model an inference
// service runs. Change events carry it because clients address the served
// endpoint by that name and the workload advertises it. A lookup failure
// falls back to the service name, which is always a valid serving name.
func servedModelName(ctx context.Context, repo *model.Repository, svc *InferenceService) string {
	if repo == nil || svc.ModelID == "" {
		return svc.Name
	}
	row, err := repo.GetModel(ctx, svc.ModelID)
	if err != nil || row.Name == "" {
		return svc.Name
	}
	return row.Name
}

// eventModelName resolves the served model name for a lifecycle event that
// does not otherwise need the full spec (stop/delete). The controller needs
// it to find the model's HTTPRoute: a route is named after the served model,
// not the service, so without it teardown can only rely on the label sweep.
// A lookup failure falls back to the service name, which buildChangeEvent
// uses anyway.
func (s *Service) eventModelName(ctx context.Context, svc *InferenceService) string {
	repo, err := s.modelRepository()
	if err != nil {
		return ""
	}
	return servedModelName(ctx, repo, svc)
}

// mqClientFor lazily resolves the MQ client.
func (s *Service) mqClientFor() (mq.Client, error) {
	if s.mqClient != nil {
		return s.mqClient, nil
	}
	if s.components == nil || s.components.MQ() == nil {
		return nil, apierrors.Newf(apierrors.CodeInternal, "infer: mq component unavailable")
	}
	client, ok := s.components.MQ().Client().(mq.Client)
	if !ok {
		return nil, apierrors.Newf(apierrors.CodeInternal, "infer: unexpected mq handle type %T", s.components.MQ().Client())
	}
	s.mqClient = client
	return client, nil
}

// deploymentEventRepository lazily resolves the deployment event
// repository (feature #34, AD2).
func (s *Service) deploymentEventRepository() (*DeploymentEventRepository, error) {
	if s.deploymentEventRepo != nil {
		return s.deploymentEventRepo, nil
	}
	db, err := s.gormDB()
	if err != nil {
		return nil, err
	}
	s.deploymentEventRepo = NewDeploymentEventRepository(db)
	return s.deploymentEventRepo, nil
}

// CreateInferenceService deploys a model with the given image and
// replicas. The change is published to the message queue and applied by
// the controller.
func (s *Service) CreateInferenceService(ctx context.Context, req *inferv1.CreateInferenceServiceRequest) (*inferv1.CreateInferenceServiceResponse, error) {
	orgID, err := s.resolveOrg(ctx)
	if err != nil {
		return nil, err
	}
	// A disabled organization cannot deploy new services (FR3.2,
	// 10017).
	if err := s.checkOrg(ctx, orgID, true); err != nil {
		return nil, err
	}

	// Validation order per architecture 4.3: name, replicas,
	// accelerator, model, version, image, compatibility. Nothing is
	// published unless every check passes (AC5).
	name := strings.TrimSpace(req.GetName())
	if !serviceNamePattern.MatchString(name) {
		return nil, apierrors.New(apierrors.CodeInferServiceStateInvalid)
	}
	// Service names are platform-unique: a service is a platform asset, so
	// two organizations must not be able to claim the same name — they
	// would share one Kubernetes Deployment and one serving-gateway route.
	{
		nameRepo, repoErr := s.repository()
		if repoErr != nil {
			return nil, repoErr
		}
		taken, nameErr := nameRepo.NameTaken(ctx, name)
		if nameErr != nil {
			return nil, nameErr
		}
		if taken {
			return nil, apierrors.Newf(apierrors.CodeInferServiceExists,
				"infer: a service named %q already exists; service names are platform-wide", name)
		}
	}
	replicas := int(req.GetReplicas())
	if replicas < minReplicas || replicas > maxReplicas {
		return nil, apierrors.New(apierrors.CodeInferReplicasInvalid)
	}
	// The accelerator is a deployment property, not a fixed list: any
	// vendor the fleet reports is valid, and the CPU marker (or nothing)
	// means the image needs no card at all.
	accelerator := strings.ToLower(strings.TrimSpace(req.GetAccelerator()))
	if accelerator == "" {
		accelerator = image.AcceleratorCPU
	}
	if !image.IsValidImageAccelerator(accelerator) {
		return nil, apierrors.New(apierrors.CodeInferEngineUnsupported)
	}

	modelRepo, err := s.modelRepository()
	if err != nil {
		return nil, err
	}
	// The catalog name is the name clients pass as `model`; the change
	// event carries it so the workload advertises it and the engine serves
	// under it.
	modelRow, err := modelRepo.GetModel(ctx, req.GetModelId())
	if err != nil {
		return nil, err
	}
	// An external model is served by its provider over that provider's own
	// API: the platform has no weights for it, so it cannot be deployed as an
	// inference service here (10107 MODEL_EXTERNAL).
	if modelRow.External {
		return nil, apierrors.Newf(apierrors.CodeModelExternal,
			"model %s is an external model served by its provider; it cannot be deployed as an inference service",
			modelRow.Name)
	}
	// The catalog manages one item per model: a model's version is an
	// internal storage detail, not something the deployer chooses any more.
	// An explicit version keeps working for scripts and for the version
	// update RPC; an empty one resolves to the model's latest version.
	var modelVersion *model.Version
	if requested := strings.TrimSpace(req.GetModelVersion()); requested != "" {
		modelVersion, err = modelRepo.FindVersion(ctx, req.GetModelId(), requested)
		if err != nil {
			return nil, err
		}
	} else {
		modelVersion, err = modelRepo.LatestVersion(ctx, req.GetModelId())
		if err != nil {
			return nil, err
		}
		if modelVersion == nil {
			return nil, apierrors.Newf(apierrors.CodeModelVersionNotFound,
				"model %s has no version to deploy", req.GetModelId())
		}
	}
	// Feature-13 control-plane gate (AC5): a restricted model may only be
	// deployed by a granted organization. The check runs before any
	// desired-state write, so a blocked deploy publishes nothing.
	authorized, err := modelRepo.IsModelAuthorized(ctx, req.GetModelId(), orgID)
	if err != nil {
		return nil, err
	}
	if !authorized {
		return nil, apierrors.New(apierrors.CodeModelUnauthorized)
	}
	img, err := image.Lookup(req.GetImageId())
	if err != nil {
		return nil, err
	}
	if img.Accelerator != accelerator {
		return nil, apierrors.New(apierrors.CodeImageIncompatible)
	}
	// Feature #19 (AD13): the deploy form consults the compatibility
	// matrix. An unsupported combination is blocked at deploy time; an
	// experimental combination deploys with a warning flag on the
	// response. The check runs before any desired-state write, so a
	// blocked deploy publishes nothing.
	//
	// A card type is optional (empty means "any card of this accelerator
	// family"), and the matrix is keyed by a concrete (model, engine,
	// card_type) triple. Without a card type there is no triple to look
	// up, so the gate is skipped rather than failed: a missing optional
	// field must never reject an otherwise valid deploy (10211).
	cardType := strings.TrimSpace(req.GetAcceleratorType())
	compatStatus := ""
	if s.compatibilityChecker != nil && cardType != "" {
		compatStatus, err = s.compatibilityChecker(ctx, req.GetModelId(), img.Engine, cardType)
		if err != nil {
			return nil, err
		}
		if compatStatus == image.StatusUnsupported {
			return nil, apierrors.Newf(apierrors.CodeCompatibilityUnsupported,
				"model %s is not supported on engine %s with card type %s; see the compatibility matrix",
				req.GetModelId(), img.Engine, cardType)
		}
	}
	// Feature #16: validate the explicit autoscaling policy synchronously
	// (AD10) before any write or publish.
	if err := validateAutoscalingPolicy(req.GetAutoscaling()); err != nil {
		return nil, err
	}

	// Engine parameters: validate the flag names and values before any
	// write, so a malformed flag cannot reach the container command line.
	engineArgs, err := normalizeEngineArgs(req.GetEngineArgs())
	if err != nil {
		return nil, err
	}
	extraArgs, err := normalizeExtraArgs(req.GetExtraArgs())
	if err != nil {
		return nil, err
	}
	// Per-role overrides: validated here, before any write, so a malformed
	// role flag never reaches a container command line.
	roleArgs, err := normalizeRoleEngineArgs(req.GetRoleEngineArgs())
	if err != nil {
		return nil, err
	}
	// Environment variables are validated with the engine parameters, before
	// any write: a malformed name must never reach a pod spec.
	env, err := normalizeEnv(req.GetEnv())
	if err != nil {
		return nil, err
	}
	// The RDMA request is validated with the pod shape: the device count and
	// DeviceClass must be usable before a claim template can be written.
	rdma, err := NormalizeRdma(req.GetRdma())
	if err != nil {
		return nil, err
	}
	// The two settings are independent except for one contradiction: an
	// RDMA request whose environment disables the fabric.
	if err := validateRdmaEnv(rdma, env, roleArgs); err != nil {
		return nil, err
	}

	// Feature #52 (AD13): the vGPU slice request is validated before any
	// write or publish. Both pool_id and slice_template_id must be
	// present together; absent = whole card. A slice request with a nil
	// validator fails closed (13403).
	poolID := strings.TrimSpace(req.GetPoolId())
	sliceTemplateID := strings.TrimSpace(req.GetSliceTemplateId())
	var sliceInfo SliceTemplateInfo
	if (poolID == "") != (sliceTemplateID == "") {
		return nil, apierrors.New(apierrors.CodeVGPUSliceUnavailable)
	}
	// Enflame S60 is a GCushare partition, not a whole-card resource. A
	// whole-card request would have no usable device resource, so reject it
	// before any desired-state write. Shared-GPU mode carries the pool and
	// slice template.
	if acceleratorpkg.RequiresPartitionMode(accelerator, cardType) && poolID == "" {
		target := strings.TrimSpace(strings.Join([]string{accelerator, cardType}, " "))
		return nil, sharedGpuViolation(
			"infer: %s inference services must use shared-GPU mode (a vGPU pool and slice template); whole-card deployment is not supported",
			target)
	}
	if poolID != "" {
		if s.sliceValidator == nil {
			return nil, apierrors.New(apierrors.CodeVGPUSliceUnavailable)
		}
		info, err := s.sliceValidator.ValidateSlice(ctx, orgID, poolID, sliceTemplateID)
		if err != nil {
			return nil, err
		}
		sliceInfo = info
	}
	if err := validateSharedGpuCreate(req); err != nil {
		return nil, err
	}

	// Serving topology: validate the layout (and the parallelism it implies)
	// before any write, so an impossible pod group never reaches the
	// controller. The engine decides whether PD disaggregation is available.
	topology, err := NormalizeTopology(
		req.GetTopology(),
		int(req.GetTensorParallelSize()),
		int(req.GetPipelineParallelSize()),
		int(req.GetPrefillReplicas()),
		int(req.GetDecodeReplicas()),
		img.Engine,
	)
	if err != nil {
		return nil, err
	}

	// Per-pod resources and priority: validated before any write, and
	// checked against the topology (a replica's devices must divide into
	// pods of the requested size).
	scheduling, err := NormalizePodScheduling(req.GetScheduling())
	if err != nil {
		return nil, err
	}
	scheduling, err = resolvePodsForTopology(topology, scheduling)
	if err != nil {
		return nil, err
	}
	if err := validateSGLangPDParallelism(img.Engine, topology.Topology, topology.TensorParallelSize, topology.PipelineParallelSize, scheduling.GPUPerPod, ExtraArgsList(extraArgs), engineArgs, roleArgs); err != nil {
		return nil, err
	}

	repo, err := s.repository()
	if err != nil {
		return nil, err
	}
	client, err := s.mqClientFor()
	if err != nil {
		return nil, err
	}

	// Feature #16: store the explicit policy, or {} to inherit the global
	// default (FR1.2).
	var autoscalingJSON datatypes.JSON
	if req.GetAutoscaling() != nil {
		autoscalingJSON, err = policyToJSON(policyFromProto(req.GetAutoscaling()))
		if err != nil {
			return nil, err
		}
	} else {
		autoscalingJSON = datatypes.JSON("{}")
	}

	// Feature #40 (AD7/AD8): resolve the cluster the service is placed
	// on. A requested cluster_id is validated; an empty request resolves
	// to the platform default cluster. Without a resolver (single-cluster
	// installs) the service is created without a cluster.
	clusterID := ""
	if s.clusterResolver != nil {
		clusterID, err = s.clusterResolver.ResolveCluster(ctx, strings.TrimSpace(req.GetClusterId()))
		if err != nil {
			return nil, err
		}
	}

	svc := &InferenceService{
		ID:                   NewServiceID(),
		OrganizationID:       orgID,
		Name:                 name,
		ModelID:              req.GetModelId(),
		ModelVersion:         modelVersion.Version,
		ImageID:              req.GetImageId(),
		Replicas:             replicas,
		Accelerator:          accelerator,
		AcceleratorType:      strings.TrimSpace(req.GetAcceleratorType()),
		State:                StatePending,
		EngineArgs:           engineArgs,
		ExtraArgs:            extraArgs,
		RoleEngineArgs:       roleArgs,
		Env:                  env,
		RdmaEnabled:          rdma.Enabled,
		RdmaDevices:          rdma.Devices,
		RdmaDeviceClass:      rdma.DeviceClass,
		Endpoints:            []string{},
		Autoscaling:          autoscalingJSON,
		PoolID:               poolID,
		SliceTemplateID:      sliceTemplateID,
		SliceGPUIndex:        -1,
		SliceMemoryGiB:       sliceInfo.MemoryGiB,
		SliceComputePct:      sliceInfo.ComputePct,
		SlicePoolLabelKey:    sliceInfo.PoolLabelKey,
		SlicePoolLabelValue:  sliceInfo.PoolLabelValue,
		SlicePlacementPolicy: sliceInfo.PlacementPolicy,
		GPUPerPod:            scheduling.GPUPerPod,
		CPUMilli:             scheduling.CPUMilli,
		MemoryMiB:            scheduling.MemoryMiB,
		Priority:             scheduling.Priority,
		ClusterID:            clusterID,
		Topology:             topology.Topology,
		TensorParallelSize:   topology.TensorParallelSize,
		PipelineParallelSize: topology.PipelineParallelSize,
		PrefillReplicas:      topology.PrefillReplicas,
		DecodeReplicas:       topology.DecodeReplicas,
	}
	if err := repo.Create(ctx, svc); err != nil {
		return nil, err
	}

	evt := buildChangeEvent(EventTypeUpsert, svc, modelRow.Name, modelVersion.WeightPath, img.Reference(), img.Engine)
	if evt, err = s.applyServingStorage(evt, modelVersion); err != nil {
		return nil, err
	}
	// Feature #16: the change event carries the effective policy (the
	// global default when the service stores {}).
	effective, err := repo.ResolveEffectivePolicy(ctx, svc)
	if err != nil {
		return nil, err
	}
	evt.Autoscaling = effective
	if err := publishChangeWithCompensation(ctx, client, repo, evt, svc.ID); err != nil {
		logger.S().Errorw("infer: publish create change failed",
			"service_id", svc.ID, "err", err)
		return nil, apierrors.Newf(apierrors.CodeInternal, "infer: publish change failed")
	}

	// Feature #15: record the successful deploy best-effort.
	s.recordAudit(ctx, &audit.AuditEvent{
		OrganizationID: orgID,
		ActorUserID:    orgID,
		ActorType:      "user",
		Action:         "inference_service.create",
		ResourceType:   "inference_service",
		ResourceID:     svc.ID,
		Result:         "success",
	})
	// Feature #34: record the create event in the deployment trail. The
	// before side is empty (nothing existed before the create).
	s.recordLifecycleEvent(ctx, nil, svc, DeploymentEventCreate, s.actorFor(ctx))

	return &inferv1.CreateInferenceServiceResponse{
		Response:  okResponse(),
		ServiceId: svc.ID,
		Warning:   experimentalWarning(compatStatus),
	}, nil
}

// experimentalWarning returns the warning banner text when the deployed
// combination is experimental, or "" otherwise (feature #19, AD13).
func experimentalWarning(compatStatus string) string {
	if compatStatus == image.StatusExperimental {
		return "This model/engine/card-type combination is experimental and not fully validated."
	}
	return ""
}

// ListInferenceServices returns the inference services of the caller's
// organization.
func (s *Service) ListInferenceServices(ctx context.Context, req *inferv1.ListInferenceServicesRequest) (*inferv1.ListInferenceServicesResponse, error) {
	orgID, err := s.resolveOrg(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkOrg(ctx, orgID, false); err != nil {
		return nil, err
	}
	repo, err := s.repository()
	if err != nil {
		return nil, err
	}

	offset, limit := normalizePagination(req.GetPage())
	// Inference services are platform assets, so the list is platform-wide
	// for everyone: there is no organization to scope it by. The legacy
	// organization_id request field is still honoured as a filter, which is
	// how an operator narrows the list by the creating organization.
	rows, total, err := repo.ListAll(ctx, strings.TrimSpace(req.GetOrganizationId()), offset, limit, false)
	if err != nil {
		return nil, err
	}

	// Feature #16: resolve the global default once so the list summary
	// can merge it for services that inherit ({}).
	globalDefault, err := s.globalAutoscalingDefault(ctx)
	if err != nil {
		return nil, err
	}

	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	restricted := s.restrictedServiceIDs(ctx, repo, ids)
	prefillSupport, err := prefillAutoscalingSupport(ctx, repo.db.DB(ctx), rows)
	if err != nil {
		return nil, err
	}
	services := make([]*inferv1.InferenceServiceSummary, 0, len(rows))
	for _, row := range rows {
		effective := effectivePolicyForRow(row, globalDefault)
		summary := summarizeService(row, effective)
		summary.PrefillAutoscalingSupported = prefillSupport[row.ID]
		summary.AccessRestricted = restricted[row.ID]
		s.withSharedGpu(ctx, summary, row)
		services = append(services, summary)
	}
	return &inferv1.ListInferenceServicesResponse{
		Response: okResponse(),
		Services: services,
		PageMeta: &commonv1.PageMeta{Total: total, Offset: int64(offset), Limit: clampToInt32(limit)},
	}, nil
}

// GetInferenceService returns one inference service with its status.
func (s *Service) GetInferenceService(ctx context.Context, req *inferv1.GetInferenceServiceRequest) (*inferv1.GetInferenceServiceResponse, error) {
	orgID, err := s.resolveOrg(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkOrg(ctx, orgID, false); err != nil {
		return nil, err
	}
	repo, err := s.repository()
	if err != nil {
		return nil, err
	}

	row, err := s.findService(ctx, repo, req.GetServiceId())
	if err != nil {
		return nil, err
	}

	// Feature #16: resolve the effective policy and the autoscaling
	// status block.
	effective, err := repo.ResolveEffectivePolicy(ctx, row)
	if err != nil {
		return nil, err
	}

	// Endpoints are only exposed while running, and they name the platform
	// inference gateway rather than this service's in-cluster address: the
	// gateway is what a caller actually talks to, and it routes to the
	// service by model name. The controller still stores the in-cluster
	// address, which stays useful for debugging.
	var endpoints []string
	if row.State == StateRunning {
		endpoints = s.clientEndpoints(ctx, row)
	}
	prefillSupport, err := prefillAutoscalingSupport(ctx, repo.db.DB(ctx), []*InferenceService{row})
	if err != nil {
		return nil, err
	}
	summary := summarizeService(row, effective)
	summary.PrefillAutoscalingSupported = prefillSupport[row.ID]
	summary.AccessRestricted = s.restrictedServiceIDs(ctx, repo, []string{row.ID})[row.ID]
	s.withSharedGpu(ctx, summary, row)
	slice := assignedSliceFromRow(row)
	if slice != nil {
		slice.PoolName = s.resolvePoolName(ctx, row.PoolID)
	}
	return &inferv1.GetInferenceServiceResponse{
		Response:          okResponse(),
		Service:           summary,
		Endpoints:         endpoints,
		Autoscaling:       policyToProto(effective),
		AutoscalingStatus: autoscalingStatusFromRow(row),
		AssignedSlice:     slice,
		EngineArgs:        EngineArgsMap(row.EngineArgs),
		ExtraArgs:         ExtraArgsList(row.ExtraArgs),
		RoleEngineArgs:    roleEngineArgsToProto(row.RoleEngineArgs),
		Env:               EnvMap(row.Env),
		Rdma:              protoRdma(rdmaSpecFromRow(row)),
	}, nil
}

// roleEngineArgsToProto maps the stored per-role overrides to the wire
// projection.
func roleEngineArgsToProto(stored datatypes.JSON) []*inferv1.RoleEngineArgs {
	roles := RoleEngineArgsList(stored)
	if len(roles) == 0 {
		return nil
	}
	out := make([]*inferv1.RoleEngineArgs, 0, len(roles))
	for _, r := range roles {
		out = append(out, &inferv1.RoleEngineArgs{
			Role:       r.Role,
			EngineArgs: r.EngineArgs,
			ExtraArgs:  r.ExtraArgs,
			Env:        r.Env,
		})
	}
	return out
}

// assignedSliceFromRow returns the assigned-slice projection for a
// shared-GPU service, or nil for a whole-card service or before
// scheduling (feature #52, AD14).
func assignedSliceFromRow(row *InferenceService) *inferv1.AssignedSlice {
	if row.PoolID == "" {
		return nil
	}
	return &inferv1.AssignedSlice{
		PoolId:       row.PoolID,
		TemplateName: row.SliceTemplateID,
		MemoryGib:    row.SliceMemoryGiB,
		ComputePct:   row.SliceComputePct,
		NodeId:       row.SliceNodeID,
		GpuIndex:     int64(row.SliceGPUIndex),
	}
}

// globalAutoscalingDefault resolves the global default policy, falling
// back to the shipped defaults when the singleton is not seeded.
func (s *Service) globalAutoscalingDefault(ctx context.Context) (*AutoscalingPolicy, error) {
	policyRepo, err := s.autoscalingPolicyRepository()
	if err != nil {
		return nil, err
	}
	policy, err := policyRepo.GetDefault(ctx)
	if err != nil {
		// The row is seeded at migration; a miss is an infrastructure
		// invariant violation, but fall back to defaults so reads still
		// work.
		return defaultAutoscalingPolicy(), nil
	}
	return policy, nil
}

// effectivePolicyForRow returns the effective policy for a row: the
// stored policy when present, otherwise the global default.
func effectivePolicyForRow(row *InferenceService, globalDefault *AutoscalingPolicy) *AutoscalingPolicy {
	if len(row.Autoscaling) > 0 && string(row.Autoscaling) != "{}" && string(row.Autoscaling) != "null" {
		var p AutoscalingPolicy
		if err := json.Unmarshal(row.Autoscaling, &p); err == nil {
			return &p
		}
	}
	return globalDefault
}

// autoscalingStatusFromRow maps a row's autoscaling status columns to the
// proto status block.
func autoscalingStatusFromRow(row *InferenceService) *inferv1.AutoscalingStatus {
	status := &inferv1.AutoscalingStatus{
		State:              autoscalingStateProto(row.AutoscalingState),
		CurrentReplicas:    clampToInt32(row.AutoscalingCurrentReplicas),
		DesiredReplicas:    clampToInt32(row.AutoscalingDesiredReplicas),
		CurrentConcurrency: clampToInt32(row.AutoscalingCurrentConcurrency),
		TargetConcurrency:  clampToInt32(row.AutoscalingTargetConcurrency),
		ErrorReason:        row.AutoscalingErrorReason,
	}
	if len(row.AutoscalingRoleStatus) > 0 {
		var roles map[string]autoscalingRoleStatusReport
		if err := json.Unmarshal(row.AutoscalingRoleStatus, &roles); err == nil && len(roles) > 0 {
			status.RoleStatus = make(map[string]*inferv1.AutoscalingRoleStatus, len(roles))
			for role, observed := range roles {
				status.RoleStatus[role] = &inferv1.AutoscalingRoleStatus{
					CurrentConcurrency: observed.CurrentConcurrency,
					DesiredGroups: observed.DesiredGroups, ReadyGroups: observed.ReadyGroups,
					DesiredPods: observed.DesiredPods, ReadyPods: observed.ReadyPods, UpdatedPods: observed.UpdatedPods,
				}
			}
		}
	}
	if row.AutoscalingLastScalingEventAt != nil { status.LastScalingEventAt = row.AutoscalingLastScalingEventAt.Unix() }
	return status
}

// ScaleInferenceService changes the replica count of an inference
// service.
func (s *Service) ScaleInferenceService(ctx context.Context, req *inferv1.ScaleInferenceServiceRequest) (*inferv1.ScaleInferenceServiceResponse, error) {
	orgID, err := s.resolveOrg(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkOrg(ctx, orgID, false); err != nil {
		return nil, err
	}
	replicas := int(req.GetReplicas())
	if replicas < minReplicas || replicas > maxReplicas {
		return nil, apierrors.New(apierrors.CodeInferReplicasInvalid)
	}

	repo, err := s.repository()
	if err != nil {
		return nil, err
	}
	client, err := s.mqClientFor()
	if err != nil {
		return nil, err
	}

	row, err := s.findService(ctx, repo, req.GetServiceId())
	if err != nil {
		return nil, err
	}
	if row.State == StateTerminated {
		return nil, apierrors.New(apierrors.CodeInferServiceStateInvalid)
	}
	if err := validateSharedGpuScale(row.PoolID, replicas); err != nil {
		return nil, err
	}

	// Spec-only update: the state is untouched (AC8).
	if err := repo.UpdateReplicas(ctx, orgID, req.GetServiceId(), replicas); err != nil {
		return nil, err
	}

	// Re-read the model and image to compose the resolved spec.
	modelRepo, err := s.modelRepository()
	if err != nil {
		return nil, err
	}
	modelVersion, err := modelRepo.FindVersion(ctx, row.ModelID, row.ModelVersion)
	if err != nil {
		return nil, err
	}
	img, err := image.Lookup(row.ImageID)
	if err != nil {
		return nil, err
	}

	scaled := *row
	scaled.Replicas = replicas
	evt := buildChangeEvent(EventTypeUpsert, &scaled, servedModelName(ctx, modelRepo, row),
		modelVersion.WeightPath, img.Reference(), img.Engine)
	if evt, err = s.applyServingStorage(evt, modelVersion); err != nil {
		return nil, err
	}
	if err := publishChange(ctx, client, evt); err != nil {
		logger.S().Errorw("infer: publish scale change failed",
			"service_id", req.GetServiceId(), "err", err)
		return nil, apierrors.Newf(apierrors.CodeInternal, "infer: publish change failed")
	}

	// Feature #15: record the successful scale best-effort.
	s.recordAudit(ctx, &audit.AuditEvent{
		OrganizationID: orgID,
		ActorUserID:    orgID,
		ActorType:      "user",
		Action:         "inference_service.scale",
		ResourceType:   "inference_service",
		ResourceID:     req.GetServiceId(),
		Result:         "success",
	})
	// Feature #34: record the scale event in the deployment trail with
	// the before (old replicas) and after (new replicas) states.
	scaledRow, _ := s.findService(ctx, repo, req.GetServiceId())
	if scaledRow != nil {
		s.recordLifecycleEvent(ctx, row, scaledRow, DeploymentEventScale, s.actorFor(ctx))
	}

	return &inferv1.ScaleInferenceServiceResponse{Response: okResponse()}, nil
}

// DeleteInferenceService removes an inference service.
func (s *Service) DeleteInferenceService(ctx context.Context, req *inferv1.DeleteInferenceServiceRequest) (*inferv1.DeleteInferenceServiceResponse, error) {
	orgID, err := s.resolveOrg(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkOrg(ctx, orgID, false); err != nil {
		return nil, err
	}
	repo, err := s.repository()
	if err != nil {
		return nil, err
	}
	client, err := s.mqClientFor()
	if err != nil {
		return nil, err
	}

	row, err := s.findService(ctx, repo, req.GetServiceId())
	if err != nil {
		return nil, err
	}

	// Idempotent delete: an already-terminated service succeeds. The
	// teardown event is re-published (best-effort) so a delete whose first
	// event was lost (a broker or controller restart) still converges the
	// k8s resources on retry instead of leaving them behind.
	modelName := s.eventModelName(ctx, row)
	if row.State == StateTerminated {
		// Same model-route failover as the stop path (see below).
		modelRepo, _ := s.modelRepository()
		republishSurvivors(ctx, client, repo, modelRepo, s.storageConfig, modelName, row.ID)
		if err := publishChange(ctx, client, buildChangeEvent(EventTypeDelete, row, modelName, "", "", "")); err != nil {
			logger.S().Warnw("infer: re-publish delete change failed",
				"service_id", req.GetServiceId(), "err", err)
		}
		return &inferv1.DeleteInferenceServiceResponse{Response: okResponse()}, nil
	}

	if err := repo.MarkTerminated(ctx, orgID, req.GetServiceId()); err != nil {
		return nil, err
	}

	// Keep the model routable through the teardown: another running service
	// of the same model takes over the model-scoped route.
	modelRepo, _ := s.modelRepository()
	republishSurvivors(ctx, client, repo, modelRepo, s.storageConfig, modelName, row.ID)

	// A publish failure only logs: the row is already terminated, so the
	// service is hidden from lists and the controller's periodic resync
	// (feature #4) eventually tears the resources down.
	if err := publishChange(ctx, client, buildChangeEvent(EventTypeDelete, row, modelName, "", "", "")); err != nil {
		logger.S().Warnw("infer: publish delete change failed",
			"service_id", req.GetServiceId(), "err", err)
	}

	// Feature #15: record the successful delete best-effort.
	s.recordAudit(ctx, &audit.AuditEvent{
		OrganizationID: orgID,
		ActorUserID:    orgID,
		ActorType:      "user",
		Action:         "inference_service.delete",
		ResourceType:   "inference_service",
		ResourceID:     req.GetServiceId(),
		Result:         "success",
	})
	// Feature #34: record the delete event in the deployment trail. The
	// after side is empty (nothing remains after the delete).
	s.recordLifecycleEvent(ctx, row, nil, DeploymentEventDelete, s.actorFor(ctx))

	return &inferv1.DeleteInferenceServiceResponse{Response: okResponse()}, nil
}

// StopInferenceService stops a running inference service: the controller
// deletes its Kubernetes resources (StormService, Service, autoscaler)
// while the catalog row stays so the service can be started again. The
// service transitions running → stopped.
func (s *Service) StopInferenceService(ctx context.Context, req *inferv1.StopInferenceServiceRequest) (*inferv1.StopInferenceServiceResponse, error) {
	orgID, err := s.resolveOrg(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkOrg(ctx, orgID, false); err != nil {
		return nil, err
	}
	repo, err := s.repository()
	if err != nil {
		return nil, err
	}
	client, err := s.mqClientFor()
	if err != nil {
		return nil, err
	}

	row, err := s.findService(ctx, repo, req.GetServiceId())
	if err != nil {
		return nil, err
	}
	if row.State == StateTerminated {
		return nil, apierrors.New(apierrors.CodeInferServiceStateInvalid)
	}
	// Only a running (or starting/deploying) service can be stopped. A
	// stopped service is idempotent: stopping it again succeeds and
	// re-publishes the teardown (best-effort) so a lost event still
	// converges the k8s resources on retry.
	modelName := s.eventModelName(ctx, row)
	if row.State == StateStopped {
		// A model we no longer serve may still be served by a sibling
		// service: re-point its route before this service's teardown runs.
		modelRepo, _ := s.modelRepository()
		republishSurvivors(ctx, client, repo, modelRepo, s.storageConfig, modelName, row.ID)
		if err := publishChange(ctx, client, buildChangeEvent(EventTypeStop, row, modelName, "", "", "")); err != nil {
			logger.S().Warnw("infer: re-publish stop change failed",
				"service_id", req.GetServiceId(), "err", err)
		}
		return &inferv1.StopInferenceServiceResponse{
			Response:  okResponse(),
			ServiceId: req.GetServiceId(),
			State:     StateStopped,
		}, nil
	}

	if err := repo.MarkStopped(ctx, orgID, req.GetServiceId()); err != nil {
		return nil, err
	}

	// The model route is model-scoped: if another running service serves the
	// same model, re-point the route at it before the teardown removes this
	// service's resources. Otherwise the survivor would answer 503 until
	// something reconciled it.
	modelRepo, _ := s.modelRepository()
	republishSurvivors(ctx, client, repo, modelRepo, s.storageConfig, modelName, row.ID)

	// A publish failure only logs: the row is already stopped, so the
	// service is hidden from the running set and the controller's periodic
	// resync eventually tears the resources down.
	if err := publishChange(ctx, client, buildChangeEvent(EventTypeStop, row, modelName, "", "", "")); err != nil {
		logger.S().Warnw("infer: publish stop change failed",
			"service_id", req.GetServiceId(), "err", err)
	}

	s.recordAudit(ctx, &audit.AuditEvent{
		OrganizationID: orgID,
		ActorUserID:    orgID,
		ActorType:      "user",
		Action:         "inference_service.stop",
		ResourceType:   "inference_service",
		ResourceID:     req.GetServiceId(),
		Result:         "success",
	})
	s.recordLifecycleEvent(ctx, row, nil, DeploymentEventStop, s.actorFor(ctx))

	return &inferv1.StopInferenceServiceResponse{
		Response:  okResponse(),
		ServiceId: req.GetServiceId(),
		State:     StateStopped,
	}, nil
}

// StartInferenceService starts a stopped inference service: the
// controller recreates its Kubernetes resources from the stored spec.
// The service transitions stopped → pending → running.
func (s *Service) StartInferenceService(ctx context.Context, req *inferv1.StartInferenceServiceRequest) (*inferv1.StartInferenceServiceResponse, error) {
	orgID, err := s.resolveOrg(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkOrg(ctx, orgID, false); err != nil {
		return nil, err
	}
	repo, err := s.repository()
	if err != nil {
		return nil, err
	}
	client, err := s.mqClientFor()
	if err != nil {
		return nil, err
	}

	row, err := s.findService(ctx, repo, req.GetServiceId())
	if err != nil {
		return nil, err
	}
	if row.State == StateTerminated {
		return nil, apierrors.New(apierrors.CodeInferServiceStateInvalid)
	}
	// Start is the recovery action: a stopped service is started, and a failed
	// one is re-applied from the catalog (its object is rewritten, so a load
	// that never came up, or an object edited out of band, is repaired). A
	// service that is already being brought up, or is already serving, is
	// idempotent: starting it again succeeds without republishing.
	if row.State != StateStopped && row.State != StateFailed {
		return &inferv1.StartInferenceServiceResponse{
			Response:  okResponse(),
			ServiceId: req.GetServiceId(),
			State:     row.State,
		}, nil
	}

	if err := repo.MarkPending(ctx, orgID, req.GetServiceId()); err != nil {
		return nil, err
	}

	// Re-read the model and image to compose the resolved spec.
	modelRepo, err := s.modelRepository()
	if err != nil {
		return nil, err
	}
	modelVersion, err := modelRepo.FindVersion(ctx, row.ModelID, row.ModelVersion)
	if err != nil {
		return nil, err
	}
	img, err := image.Lookup(row.ImageID)
	if err != nil {
		return nil, err
	}

	started := *row
	started.State = StatePending
	evt := buildChangeEvent(EventTypeStart, &started, servedModelName(ctx, modelRepo, row),
		modelVersion.WeightPath, img.Reference(), img.Engine)
	if evt, err = s.applyServingStorage(evt, modelVersion); err != nil {
		return nil, err
	}
	if err := publishChange(ctx, client, evt); err != nil {
		logger.S().Errorw("infer: publish start change failed",
			"service_id", req.GetServiceId(), "err", err)
		return nil, apierrors.Newf(apierrors.CodeInternal, "infer: publish change failed")
	}

	s.recordAudit(ctx, &audit.AuditEvent{
		OrganizationID: orgID,
		ActorUserID:    orgID,
		ActorType:      "user",
		Action:         "inference_service.start",
		ResourceType:   "inference_service",
		ResourceID:     req.GetServiceId(),
		Result:         "success",
	})
	s.recordLifecycleEvent(ctx, row, &started, DeploymentEventStart, s.actorFor(ctx))

	return &inferv1.StartInferenceServiceResponse{
		Response:  okResponse(),
		ServiceId: req.GetServiceId(),
		State:     StatePending,
	}, nil
}

// UpdateInferenceServiceVersion changes a service's model_version in
// place, keeping the same service_id and endpoints (feature #32, AC3).
// The service transitions running → deploying → running. Validation
// order: service exists (10301), state updatable (10303), target version
// registered for the service's model (10103).
func (s *Service) UpdateInferenceServiceVersion(ctx context.Context, req *inferv1.UpdateInferenceServiceVersionRequest) (*inferv1.UpdateInferenceServiceVersionResponse, error) {
	orgID, err := s.resolveOrg(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkOrg(ctx, orgID, false); err != nil {
		return nil, err
	}
	repo, err := s.repository()
	if err != nil {
		return nil, err
	}
	client, err := s.mqClientFor()
	if err != nil {
		return nil, err
	}

	row, err := s.findService(ctx, repo, req.GetServiceId())
	if err != nil {
		return nil, err
	}
	if row.State == StateTerminated {
		return nil, apierrors.New(apierrors.CodeInferServiceStateInvalid)
	}
	targetVersion := strings.TrimSpace(req.GetModelVersion())
	if targetVersion == "" {
		return nil, apierrors.New(apierrors.CodeModelVersionNotFound)
	}
	modelRepo, err := s.modelRepository()
	if err != nil {
		return nil, err
	}
	// The target version must be a registered version of the service's
	// model (10103).
	target, err := modelRepo.FindVersion(ctx, row.ModelID, targetVersion)
	if err != nil {
		return nil, err
	}

	// Spec-only update: change model_version and transition to deploying.
	if err := repo.UpdateModelVersion(ctx, orgID, req.GetServiceId(), target.Version); err != nil {
		return nil, err
	}

	// Re-read the image to compose the resolved spec.
	img, err := image.Lookup(row.ImageID)
	if err != nil {
		return nil, err
	}

	updated := *row
	updated.ModelVersion = target.Version
	updated.State = StateDeploying
	evt := buildChangeEvent(EventTypeUpdateVersion, &updated, servedModelName(ctx, modelRepo, row),
		target.WeightPath, img.Reference(), img.Engine)
	if evt, err = s.applyServingStorage(evt, target); err != nil {
		return nil, err
	}
	if err := publishChange(ctx, client, evt); err != nil {
		logger.S().Errorw("infer: publish version-change failed",
			"service_id", req.GetServiceId(), "err", err)
		return nil, apierrors.Newf(apierrors.CodeInternal, "infer: publish change failed")
	}

	// Feature #15: record the successful version change best-effort.
	s.recordAudit(ctx, &audit.AuditEvent{
		OrganizationID: orgID,
		ActorUserID:    orgID,
		ActorType:      "user",
		Action:         "inference_service.update_version",
		ResourceType:   "inference_service",
		ResourceID:     req.GetServiceId(),
		Result:         "success",
	})

	// Feature #34: record the update event in the deployment trail with
	// the before (old version) and after (new version) states.
	s.recordLifecycleEvent(ctx, row, &updated, DeploymentEventUpdate, s.actorFor(ctx))

	return &inferv1.UpdateInferenceServiceVersionResponse{
		Response:  okResponse(),
		ServiceId: req.GetServiceId(),
		State:     StateDeploying,
	}, nil
}

// UpdateInferenceServiceTopology changes the serving layout of an existing
// service in place: single-node, distributed (tensor/pipeline parallelism)
// or PD-disaggregated. The service keeps its identity and endpoints and
// returns to pending, so the controller rolls the new layout out in place.
//
// Validation order: service exists (10301), state updatable (10303), image
// readable, topology valid (10319). Nothing is written when a check fails.
func (s *Service) UpdateInferenceServiceTopology(ctx context.Context, req *inferv1.UpdateInferenceServiceTopologyRequest) (*inferv1.UpdateInferenceServiceTopologyResponse, error) {
	orgID, err := s.resolveOrg(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkOrg(ctx, orgID, false); err != nil {
		return nil, err
	}
	repo, err := s.repository()
	if err != nil {
		return nil, err
	}
	client, err := s.mqClientFor()
	if err != nil {
		return nil, err
	}

	row, err := s.findService(ctx, repo, req.GetServiceId())
	if err != nil {
		return nil, err
	}
	if row.State == StateTerminated {
		return nil, apierrors.New(apierrors.CodeInferServiceStateInvalid)
	}

	// The engine of the service's image decides whether PD disaggregation is
	// available, so it is read before the layout is validated.
	img, err := image.Lookup(row.ImageID)
	if err != nil {
		return nil, err
	}
	topology, err := NormalizeTopology(
		req.GetTopology(),
		int(req.GetTensorParallelSize()),
		int(req.GetPipelineParallelSize()),
		int(req.GetPrefillReplicas()),
		int(req.GetDecodeReplicas()),
		img.Engine,
	)
	if err != nil {
		return nil, err
	}
	if err := validateSharedGpuTopology(row.PoolID, topology); err != nil {
		return nil, err
	}

	replicas := int(req.GetReplicas())
	if err := validateSharedGpuScale(row.PoolID, replicas); err != nil {
		return nil, err
	}
	if replicas != 0 && (replicas < minReplicas || replicas > maxReplicas) {
		return nil, apierrors.New(apierrors.CodeInferReplicasInvalid)
	}

	// The per-role engine arguments travel with the layout: changing the
	// roles usually means changing how each role is tuned. A request that
	// omits them keeps the stored ones.
	var roleArgs datatypes.JSON
	if len(req.GetRoleEngineArgs()) > 0 {
		roleArgs, err = normalizeRoleEngineArgs(req.GetRoleEngineArgs())
		if err != nil {
			return nil, err
		}
	}

	// The per-pod shape rides with the layout too, and an omitted shape
	// keeps the stored one. A change is validated against the new layout:
	// shrinking the parallelism below the pod size would leave a pod with
	// devices the engine does not shard across.
	var scheduling *PodScheduling
	if req.GetScheduling() != nil {
		normalized, err := NormalizePodScheduling(req.GetScheduling())
		if err != nil {
			return nil, err
		}
		normalized, err = resolvePodsForTopology(topology, normalized)
		if err != nil {
			return nil, err
		}
		scheduling = &normalized
	} else if topology.Topology == TopologySingle {
		// A single-node pod owns the whole replica, so its device count is
		// derived from the layout. It has to be rewritten even when the
		// request omits the shape: a stored 1 would otherwise linger while
		// the engine's world size grew, and the pod would be admitted with
		// fewer devices than the engine needs.
		derived, err := resolvePodsForTopology(topology, PodScheduling{
			GPUPerPod: row.GPUPerPod,
			CPUMilli:  row.CPUMilli,
			MemoryMiB: row.MemoryMiB,
			Priority:  row.Priority,
		})
		if err != nil {
			return nil, err
		}
		scheduling = &derived
	}

	// The RDMA request rides with the pod shape for the same reason: it is a
	// property of the pod, not of the layout, and a layout change must not
	// silently drop the devices a distributed service depends on. Omitted
	// keeps the stored request.
	var rdma *RdmaSpec
	if req.GetRdma() != nil {
		normalized, err := NormalizeRdma(req.GetRdma())
		if err != nil {
			return nil, err
		}
		rdma = &normalized
	}
	if err := validateSharedGpuPodShape(row.PoolID, scheduling, rdma); err != nil {
		return nil, err
	}
	// The stored environment still applies after the layout change, so a new
	// RDMA request has to be checked against it.
	effectiveEnv := row.Env
	effectiveRoles := row.RoleEngineArgs
	if len(roleArgs) > 0 {
		effectiveRoles = roleArgs
	}
	if rdma != nil {
		if err := validateRdmaEnv(*rdma, effectiveEnv, effectiveRoles); err != nil {
			return nil, err
		}
	}
	effectiveRoleArgs := row.RoleEngineArgs
	if len(roleArgs) > 0 {
		effectiveRoleArgs = roleArgs
	}
	effectiveGPUPerPod := row.GPUPerPod
	if scheduling != nil {
		effectiveGPUPerPod = scheduling.GPUPerPod
	}
	if err := validateSGLangPDParallelism(img.Engine, topology.Topology, topology.TensorParallelSize, topology.PipelineParallelSize, effectiveGPUPerPod, ExtraArgsList(row.ExtraArgs), row.EngineArgs, effectiveRoleArgs); err != nil {
		return nil, err
	}
	if err := repo.UpdateTopology(ctx, orgID, req.GetServiceId(), topology, replicas, roleArgs, scheduling, rdma); err != nil {
		return nil, err
	}

	updated := *row
	updated.State = StatePending
	updated.Topology = topology.Topology
	updated.TensorParallelSize = topology.TensorParallelSize
	updated.PipelineParallelSize = topology.PipelineParallelSize
	updated.PrefillReplicas = topology.PrefillReplicas
	updated.DecodeReplicas = topology.DecodeReplicas
	if len(roleArgs) > 0 {
		updated.RoleEngineArgs = roleArgs
	}
	if replicas > 0 {
		updated.Replicas = replicas
	}
	if scheduling != nil {
		updated.GPUPerPod = scheduling.GPUPerPod
		updated.CPUMilli = scheduling.CPUMilli
		updated.MemoryMiB = scheduling.MemoryMiB
		updated.Priority = scheduling.Priority
	}
	if rdma != nil {
		updated.RdmaEnabled = rdma.Enabled
		updated.RdmaDevices = rdma.Devices
		updated.RdmaDeviceClass = rdma.DeviceClass
	}

	modelRepo, err := s.modelRepository()
	if err != nil {
		return nil, err
	}
	modelVersion, err := modelRepo.FindVersion(ctx, row.ModelID, row.ModelVersion)
	if err != nil {
		return nil, err
	}
	evt := buildChangeEvent(EventTypeUpsert, &updated, servedModelName(ctx, modelRepo, row),
		modelVersion.WeightPath, img.Reference(), img.Engine)
	if evt, err = s.applyServingStorage(evt, modelVersion); err != nil {
		return nil, err
	}
	effective, err := repo.ResolveEffectivePolicy(ctx, &updated)
	if err != nil {
		return nil, err
	}
	evt.Autoscaling = effective
	if err := publishChange(ctx, client, evt); err != nil {
		logger.S().Errorw("infer: publish topology change failed",
			"service_id", req.GetServiceId(), "err", err)
		return nil, apierrors.Newf(apierrors.CodeInternal, "infer: publish change failed")
	}

	// Feature #15: record the successful layout change best-effort.
	s.recordAudit(ctx, &audit.AuditEvent{
		OrganizationID: orgID,
		ActorUserID:    orgID,
		ActorType:      "user",
		Action:         "inference_service.update_topology",
		ResourceType:   "inference_service",
		ResourceID:     req.GetServiceId(),
		Result:         "success",
	})
	// Feature #34: record the update in the deployment trail, so the
	// before/after parallelism is visible next to the other rollouts.
	s.recordLifecycleEvent(ctx, row, &updated, DeploymentEventUpdate, s.actorFor(ctx))

	return &inferv1.UpdateInferenceServiceTopologyResponse{
		Response:  okResponse(),
		ServiceId: req.GetServiceId(),
		State:     StatePending,
	}, nil
}

// UpdateInferenceServiceEngineArgs changes the serving-engine startup
// parameters of an existing service. It works on a stopped service (the
// new args are used when it starts again) and on a running service (the
// controller recreates the pods with the new args — a hot update). The
// service keeps its identity and endpoints.
//
// Validation order: service exists (10301), state updatable (10303),
// engine args valid (10320). Nothing is written when a check fails.
func (s *Service) UpdateInferenceServiceEngineArgs(ctx context.Context, req *inferv1.UpdateInferenceServiceEngineArgsRequest) (*inferv1.UpdateInferenceServiceEngineArgsResponse, error) {
	orgID, err := s.resolveOrg(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkOrg(ctx, orgID, false); err != nil {
		return nil, err
	}
	repo, err := s.repository()
	if err != nil {
		return nil, err
	}
	client, err := s.mqClientFor()
	if err != nil {
		return nil, err
	}

	row, err := s.findService(ctx, repo, req.GetServiceId())
	if err != nil {
		return nil, err
	}
	if row.State == StateTerminated {
		return nil, apierrors.New(apierrors.CodeInferServiceStateInvalid)
	}

	// Validate the new parameters before any write.
	engineArgs, err := normalizeEngineArgs(req.GetEngineArgs())
	if err != nil {
		return nil, err
	}
	extraArgs, err := normalizeExtraArgs(req.GetExtraArgs())
	if err != nil {
		return nil, err
	}
	roleArgs, err := normalizeRoleEngineArgs(req.GetRoleEngineArgs())
	if err != nil {
		return nil, err
	}
	env, err := normalizeEnv(req.GetEnv())
	if err != nil {
		return nil, err
	}
	if err := validateRdmaEnv(rdmaSpecFromRow(row), env, roleArgs); err != nil {
		return nil, err
	}

	// A running service transitions to pending so the controller recreates
	// the pods with the new args (a hot update). A stopped service stays
	// stopped and uses the new args when it starts again.
	nextState := row.State
	if row.State == StateRunning || row.State == StateStarting || row.State == StateDeploying {
		nextState = StatePending
	}
	// Resolve the engine before persisting so role-local SGLang TP/PP and
	// PD transfer settings can be checked against the effective topology.
	modelRepo, err := s.modelRepository()
	if err != nil {
		return nil, err
	}
	modelVersion, err := modelRepo.FindVersion(ctx, row.ModelID, row.ModelVersion)
	if err != nil {
		return nil, err
	}
	img, err := image.Lookup(row.ImageID)
	if err != nil {
		return nil, err
	}
	if err := validateSGLangPDParallelism(img.Engine, row.Topology, row.TensorParallelSize, row.PipelineParallelSize, row.GPUPerPod, ExtraArgsList(extraArgs), engineArgs, roleArgs); err != nil {
		return nil, err
	}
	if err := repo.UpdateEngineArgs(ctx, orgID, req.GetServiceId(), engineArgs, extraArgs, roleArgs, env, nextState); err != nil {
		return nil, err
	}

	updated := *row
	updated.EngineArgs = engineArgs
	updated.ExtraArgs = extraArgs
	updated.RoleEngineArgs = roleArgs
	updated.Env = env
	updated.State = nextState
	evt := buildChangeEvent(EventTypeUpdateEngineArgs, &updated, servedModelName(ctx, modelRepo, row),
		modelVersion.WeightPath, img.Reference(), img.Engine)
	if evt, err = s.applyServingStorage(evt, modelVersion); err != nil {
		return nil, err
	}
	if err := publishChange(ctx, client, evt); err != nil {
		logger.S().Errorw("infer: publish engine-args change failed",
			"service_id", req.GetServiceId(), "err", err)
		return nil, apierrors.Newf(apierrors.CodeInternal, "infer: publish change failed")
	}

	s.recordAudit(ctx, &audit.AuditEvent{
		OrganizationID: orgID,
		ActorUserID:    orgID,
		ActorType:      "user",
		Action:         "inference_service.update_engine_args",
		ResourceType:   "inference_service",
		ResourceID:     req.GetServiceId(),
		Result:         "success",
	})
	s.recordLifecycleEvent(ctx, row, &updated, DeploymentEventUpdate, s.actorFor(ctx))

	return &inferv1.UpdateInferenceServiceEngineArgsResponse{
		Response:  okResponse(),
		ServiceId: req.GetServiceId(),
		State:     nextState,
	}, nil
}

// ListServiceLogPods returns the service's pods/containers masked as
// replica indices (feature #33, AC1). Unknown service → 10301.
func (s *Service) ListServiceLogPods(ctx context.Context, req *inferv1.ListServiceLogPodsRequest) (*inferv1.ListServiceLogPodsResponse, error) {
	orgID, err := s.resolveOrg(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkOrg(ctx, orgID, false); err != nil {
		return nil, err
	}
	// The admin log RPCs are gated by the caller's org role (feature
	// #33, §3.3): a non-member admin session receives 10036.
	if surfaceFromContext(ctx) == SurfaceAdmin {
		if err := s.requireAdminRole(ctx, orgID); err != nil {
			return nil, err
		}
	}
	repo, err := s.repository()
	if err != nil {
		return nil, err
	}
	if _, err := s.findService(ctx, repo, req.GetServiceId()); err != nil {
		return nil, err
	}
	if s.logFetcher == nil {
		return nil, apierrors.Newf(apierrors.CodeInferLogsUnavailable,
			"infer: service logs are unavailable; the server has no Kubernetes client")
	}
	pods, err := s.logFetcher.ListServiceLogPods(ctx, req.GetServiceId())
	if err != nil {
		return nil, apierrors.Newf(apierrors.CodeInferLogsUnavailable, "infer: %v", err)
	}
	out := make([]*inferv1.ServiceLogPod, 0, len(pods))
	for _, p := range pods {
		out = append(out, &inferv1.ServiceLogPod{
			ReplicaIndex: p.ReplicaIndex,
			Container:    p.Container,
			State:        p.State,
		})
	}
	return &inferv1.ListServiceLogPodsResponse{
		Response: okResponse(),
		Pods:     out,
	}, nil
}

// GetServiceLogs returns a bounded window of log lines for a chosen
// pod/container (feature #33, AC2/AC3). Validation order: service exists
// (10301), tail/since valid (10404), pod/container known (10304).
func (s *Service) GetServiceLogs(ctx context.Context, req *inferv1.GetServiceLogsRequest) (*inferv1.GetServiceLogsResponse, error) {
	orgID, err := s.resolveOrg(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkOrg(ctx, orgID, false); err != nil {
		return nil, err
	}
	// The admin log RPCs are gated by the caller's org role (feature
	// #33, §3.3): a non-member admin session receives 10036.
	if surfaceFromContext(ctx) == SurfaceAdmin {
		if err := s.requireAdminRole(ctx, orgID); err != nil {
			return nil, err
		}
	}
	repo, err := s.repository()
	if err != nil {
		return nil, err
	}
	if _, err := s.findService(ctx, repo, req.GetServiceId()); err != nil {
		return nil, err
	}
	tail := int(req.GetTail())
	if tail == 0 {
		tail = 500
	}
	if tail < 1 || tail > 5000 {
		return nil, apierrors.New(apierrors.CodeMeteringRangeInvalid)
	}
	if since := strings.TrimSpace(req.GetSince()); since != "" {
		if _, err := time.Parse(time.RFC3339, since); err != nil {
			return nil, apierrors.New(apierrors.CodeMeteringRangeInvalid)
		}
	}
	if s.logFetcher == nil {
		return nil, apierrors.Newf(apierrors.CodeInferLogsUnavailable,
			"infer: service logs are unavailable; the server has no Kubernetes client")
	}
	window, err := s.logFetcher.GetServiceLogs(
		ctx, req.GetServiceId(), strings.TrimSpace(req.GetPod()),
		strings.TrimSpace(req.GetContainer()), tail, strings.TrimSpace(req.GetSince()),
		strings.TrimSpace(req.GetNextOffset()),
	)
	if err != nil {
		// The fetcher's errors are actionable ("unknown replica", "no
		// pods") and a bare "internal error" leaves the operator with
		// nothing to act on.
		return nil, apierrors.Newf(apierrors.CodeInferLogsUnavailable,
			"infer: %v", err)
	}
	lines := make([]*inferv1.ServiceLogLine, 0, len(window.Lines))
	for _, l := range window.Lines {
		lines = append(lines, &inferv1.ServiceLogLine{
			Timestamp: l.Timestamp,
			Level:     l.Level,
			Message:   l.Message,
		})
	}
	return &inferv1.GetServiceLogsResponse{
		Response:   okResponse(),
		Lines:      lines,
		NextOffset: window.NextOffset,
		HasMore:    window.HasMore,
	}, nil
}

// actorLabels resolves the distinct actor ids of a page to display names.
// A failed or unavailable resolver leaves the ids in place rather than
// failing the history read.
func (s *Service) actorLabels(ctx context.Context, rows []*DeploymentEvent) map[string]string {
	if len(rows) == 0 || (s.userLabelResolver == nil && s.subjectLabeller == nil) {
		return nil
	}
	seen := make(map[string]struct{}, len(rows))
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		if row.Actor == "" || row.Actor == ActorSystem {
			continue
		}
		if _, ok := seen[row.Actor]; ok {
			continue
		}
		seen[row.Actor] = struct{}{}
		ids = append(ids, row.Actor)
	}
	if len(ids) == 0 {
		return nil
	}
	labels := map[string]string{}
	if s.userLabelResolver != nil {
		if resolved, err := s.userLabelResolver.ResolveUserLabels(ctx, ids); err == nil {
			for id, label := range resolved {
				labels[id] = label
			}
		}
	}
	// Trail rows written before the actor fix stored the organization id. They
	// still deserve a readable label, so any id the user directory does not
	// know is looked up as an organization.
	remaining := make([]string, 0, len(ids))
	for _, id := range ids {
		if _, ok := labels[id]; !ok {
			remaining = append(remaining, id)
		}
	}
	if len(remaining) > 0 && s.subjectLabeller != nil {
		if resolved, err := s.subjectLabeller.LabelSubjects(ctx, AccessSubjectOrg, remaining); err == nil {
			for id, label := range resolved {
				labels[id] = label
			}
		}
	}
	if len(labels) == 0 {
		return nil
	}
	return labels
}

// ListDeploymentEvents returns the deployment event trail, newest first,
// with field-level diffs, filtered by service/event type/actor/time range
// (feature #34, AC1). Unknown service_id → 10301; invalid range → 10404.
func (s *Service) ListDeploymentEvents(ctx context.Context, req *inferv1.ListDeploymentEventsRequest) (*inferv1.ListDeploymentEventsResponse, error) {
	orgID, err := s.resolveOrg(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkOrg(ctx, orgID, false); err != nil {
		return nil, err
	}
	// The admin deployment RPCs are gated by the caller's org role
	// (feature #34, §3.3): a non-member admin session receives 10036.
	if surfaceFromContext(ctx) == SurfaceAdmin {
		if err := s.requireAdminRole(ctx, orgID); err != nil {
			return nil, err
		}
	}
	repo, err := s.repository()
	if err != nil {
		return nil, err
	}
	evtRepo, err := s.deploymentEventRepository()
	if err != nil {
		return nil, err
	}
	serviceID := strings.TrimSpace(req.GetServiceId())
	if serviceID != "" {
		if _, err := s.findService(ctx, repo, serviceID); err != nil {
			return nil, err
		}
	}
	since, until := req.GetSince(), req.GetUntil()
	if since > 0 && until > 0 && since > until {
		return nil, apierrors.New(apierrors.CodeMeteringRangeInvalid)
	}
	offset, limit := normalizePagination(req.GetPage())
	rows, total, err := evtRepo.ListEvents(ctx, DeploymentEventFilter{
		ServiceID: serviceID,
		EventType: strings.TrimSpace(req.GetEventType()),
		Actor:     strings.TrimSpace(req.GetActor()),
		Since:     since,
		Until:     until,
	}, offset, limit)
	if err != nil {
		return nil, err
	}
	actorLabels := s.actorLabels(ctx, rows)
	events := make([]*inferv1.DeploymentEvent, 0, len(rows))
	for _, row := range rows {
		events = append(events, &inferv1.DeploymentEvent{
			EventId:          row.ID,
			ServiceId:        row.ServiceID,
			ServiceName:      row.ServiceName,
			EventType:        row.EventType,
			Actor:            row.Actor,
			ActorDisplayName: actorLabels[row.Actor],
			Before:           string(row.Before),
			After:            string(row.After),
			CreatedAt:        row.CreatedAt.Unix(),
		})
	}
	return &inferv1.ListDeploymentEventsResponse{
		Response: okResponse(),
		Events:   events,
		PageMeta: &commonv1.PageMeta{Total: total, Offset: int64(offset), Limit: clampToInt32(limit)},
	}, nil
}

// RollbackDeployment reverts a service to a selected historical state
// (the before of a chosen event), keeping the same service_id and
// endpoints (feature #34, AC3). Validation order: service exists (10301),
// state updatable (10303), event exists and belongs to the service
// (10304).
func (s *Service) RollbackDeployment(ctx context.Context, req *inferv1.RollbackDeploymentRequest) (*inferv1.RollbackDeploymentResponse, error) {
	orgID, err := s.resolveOrg(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkOrg(ctx, orgID, false); err != nil {
		return nil, err
	}
	// The admin deployment RPCs are gated by the caller's org role
	// (feature #34, §3.3): a non-member admin session receives 10036.
	if surfaceFromContext(ctx) == SurfaceAdmin {
		if err := s.requireAdminRole(ctx, orgID); err != nil {
			return nil, err
		}
	}
	repo, err := s.repository()
	if err != nil {
		return nil, err
	}
	evtRepo, err := s.deploymentEventRepository()
	if err != nil {
		return nil, err
	}
	client, err := s.mqClientFor()
	if err != nil {
		return nil, err
	}

	row, err := s.findService(ctx, repo, req.GetServiceId())
	if err != nil {
		return nil, err
	}
	if row.State == StateTerminated {
		return nil, apierrors.New(apierrors.CodeInferServiceStateInvalid)
	}
	evt, err := evtRepo.GetEvent(ctx, req.GetEventId())
	if err != nil {
		return nil, err
	}
	if evt.ServiceID != row.ID {
		return nil, apierrors.New(apierrors.CodeInferEndpointNotFound)
	}

	// The rollback target is the event's before state. The before diff
	// omits unchanged fields, so the target is merged onto the current
	// state: only the fields the target event changed are restored.
	target, err := specFromJSON(evt.Before)
	if err != nil {
		return nil, apierrors.Newf(apierrors.CodeInternal, "infer: malformed rollback target")
	}
	if target.isEmpty() {
		return nil, apierrors.New(apierrors.CodeInferServiceStateInvalid)
	}
	modelRepo, err := s.modelRepository()
	if err != nil {
		return nil, err
	}
	// The target version, when present, must be a registered version of
	// the service's model.
	if target.ModelVersion != "" {
		if _, err := modelRepo.FindVersion(ctx, row.ModelID, target.ModelVersion); err != nil {
			return nil, err
		}
	}

	// Apply the target as the new desired state.
	if err := repo.ApplyRollbackState(ctx, orgID, row.ID, target); err != nil {
		return nil, err
	}

	// Compose the rolled-back desired state by merging the target onto
	// the current row.
	updated := *row
	if target.ModelVersion != "" {
		updated.ModelVersion = target.ModelVersion
	}
	if target.ImageID != "" {
		updated.ImageID = target.ImageID
	}
	if target.Replicas != 0 {
		updated.Replicas = target.Replicas
	}
	if target.Accelerator != "" {
		updated.Accelerator = target.Accelerator
	}
	if target.AcceleratorType != "" {
		updated.AcceleratorType = target.AcceleratorType
	}
	updated.State = StateDeploying
	img, err := image.Lookup(updated.ImageID)
	if err != nil {
		return nil, err
	}
	rollbackVersion, err := modelRepo.FindVersion(ctx, updated.ModelID, updated.ModelVersion)
	if err != nil {
		return nil, err
	}
	evtChange := buildChangeEvent(EventTypeRollback, &updated, servedModelName(ctx, modelRepo, row),
		target.WeightPath, img.Reference(), img.Engine)
	if evtChange, err = s.applyServingStorage(evtChange, rollbackVersion); err != nil {
		return nil, err
	}
	if err := publishChange(ctx, client, evtChange); err != nil {
		logger.S().Errorw("infer: publish rollback change failed",
			"service_id", req.GetServiceId(), "err", err)
		return nil, apierrors.Newf(apierrors.CodeInternal, "infer: publish change failed")
	}

	// Record the rollback event (FR2.3): the diff is from the current
	// state to the rolled-back state.
	s.recordLifecycleEvent(ctx, row, &updated, DeploymentEventRollback, s.actorFor(ctx))

	// Feature #15: record the successful rollback best-effort.
	s.recordAudit(ctx, &audit.AuditEvent{
		OrganizationID: orgID,
		ActorUserID:    orgID,
		ActorType:      "user",
		Action:         "inference_service.rollback",
		ResourceType:   "inference_service",
		ResourceID:     req.GetServiceId(),
		Result:         "success",
	})

	return &inferv1.RollbackDeploymentResponse{
		Response:  okResponse(),
		ServiceId: req.GetServiceId(),
		State:     StateDeploying,
	}, nil
}

// recordLifecycleEvent records a deployment event in the trail
// (feature #34, AD2). before/after are the service states on either side
// of the mutation; a nil side renders as an empty diff (the "before" of
// a create or the "after" of a delete). Best-effort: a recorder failure
// is logged and never fails the mutation.
func (s *Service) recordLifecycleEvent(ctx context.Context, before, after *InferenceService, eventType, actor string) {
	evtRepo, err := s.deploymentEventRepository()
	if err != nil {
		logger.S().Warnw("infer: deployment event repo unavailable", "err", err)
		return
	}
	svc := after
	if svc == nil {
		svc = before
	}
	if svc == nil {
		return
	}
	beforeJSON, afterJSON := specDiff(before, after)
	_ = evtRepo.RecordEvent(ctx, &DeploymentEvent{
		ServiceID:   svc.ID,
		ServiceName: svc.Name,
		EventType:   eventType,
		Actor:       actor,
		Before:      beforeJSON,
		After:       afterJSON,
	})
}

// actorFor names the operator a deployment event is attributed to. It is the
// signed-in user's id, never the organization id: the org is provenance, not a
// person, and showing it in the history column read as an opaque UUID. A change
// with no session (a scheduled recovery) records "system".
func (s *Service) actorFor(ctx context.Context) string {
	userID, ok, err := s.resolveSessionActor(ctx)
	if err != nil || !ok || userID == "" {
		return ActorSystem
	}
	return userID
}

// RecordDeploymentEvent implements the fault module's DeploymentTrail
// seam (feature #53, AD16). It records a recovery action in the
// deployment-history trail. Best-effort: a failure is logged and never
// fails the recovery.
func (s *Service) RecordDeploymentEvent(ctx context.Context, serviceID, eventType, actor, _ string) error {
	repo, err := s.repository()
	if err != nil {
		return err
	}
	row, err := repo.FindByID(ctx, serviceID)
	if err != nil {
		return err
	}
	evtRepo, err := s.deploymentEventRepository()
	if err != nil {
		return err
	}
	beforeJSON, afterJSON := specDiff(row, row)
	_ = evtRepo.RecordEvent(ctx, &DeploymentEvent{
		ServiceID:   row.ID,
		ServiceName: row.Name,
		EventType:   eventType,
		Actor:       actor,
		Before:      beforeJSON,
		After:       afterJSON,
	})
	return nil
}

// resolveOrganizationID reads the organization id from the incoming
// gRPC metadata (set by the gateway from X-Organization-Id).
func resolveOrganizationID(ctx context.Context) (string, error) {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return "", apierrors.New(apierrors.CodeUnauthorized)
	}
	values := md.Get(organizationMetadataKey)
	if len(values) == 0 || values[0] == "" {
		return "", apierrors.New(apierrors.CodeUnauthorized)
	}
	return values[0], nil
}

// PoolNameResolver resolves a vGPU pool's display name for a service
// projection. It is a seam so the inference module does not depend on the
// pool repository: the vgpu service implements it and the composing layer
// wires it in.
type PoolNameResolver interface {
	PoolName(ctx context.Context, poolID string) (string, error)
}

// SetPoolNameResolver installs the vGPU pool name resolver.
func (s *Service) SetPoolNameResolver(r PoolNameResolver) { s.poolNameResolver = r }

// imageReferenceOf resolves a service's image as "name:tag". An image that is
// no longer in the registry (deleted after the service was created) returns
// "", so the caller keeps the id the row still carries.
func imageReferenceOf(imageID string) string {
	img, err := image.Lookup(imageID)
	if err != nil || img == nil {
		return ""
	}
	return img.Reference()
}

// withSharedGpu fills the projection the console needs but the row does not
// carry: the catalog image reference and, for a vGPU service, the pool id and
// its display name.
func (s *Service) withSharedGpu(ctx context.Context, summary *inferv1.InferenceServiceSummary, row *InferenceService) {
	summary.ImageReference = imageReferenceOf(row.ImageID)
	if row.PoolID == "" {
		return
	}
	summary.SharedGpu = true
	summary.PoolId = row.PoolID
	summary.PoolName = s.resolvePoolName(ctx, row.PoolID)
}

// resolvePoolName returns the pool's display name, or "" when the resolver is
// absent or the pool cannot be read (the caller falls back to the id).
func (s *Service) resolvePoolName(ctx context.Context, poolID string) string {
	if s.poolNameResolver == nil || strings.TrimSpace(poolID) == "" {
		return ""
	}
	name, err := s.poolNameResolver.PoolName(ctx, poolID)
	if err != nil {
		logger.S().Warnw("infer: resolve vGPU pool name failed", "pool_id", poolID, "err", err)
		return ""
	}
	return name
}

// prefillAutoscalingSupport resolves the engine capability for a page of
// services in one query. PD topology is also supported by vLLM, but the
// controller's independent Prefill autoscaler is currently native-SGLang-only.
func prefillAutoscalingSupport(ctx context.Context, db *gorm.DB, rows []*InferenceService) (map[string]bool, error) {
	out := make(map[string]bool, len(rows))
	imageIDs := make([]string, 0, len(rows))
	seen := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		if row == nil || storedTopologyName(row.Topology) != TopologyPD || row.ImageID == "" {
			continue
		}
		if _, ok := seen[row.ImageID]; ok {
			continue
		}
		seen[row.ImageID] = struct{}{}
		imageIDs = append(imageIDs, row.ImageID)
	}
	if len(imageIDs) == 0 {
		return out, nil
	}
	engines, err := image.NewRepository(db).EnginesByIDs(ctx, imageIDs)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		if row != nil && storedTopologyName(row.Topology) == TopologyPD {
			out[row.ID] = supportsPrefillAutoscaling(row.Topology, engines[row.ImageID])
		}
	}
	return out, nil
}

// supportsPrefillAutoscaling reports whether the independent Prefill
// autoscaler is available for the service's engine and topology.
func supportsPrefillAutoscaling(topology, engine string) bool {
	return storedTopologyName(topology) == TopologyPD && strings.EqualFold(strings.TrimSpace(engine), "sglang")
}

// summarizeService maps a row to the API summary. effective is the
// resolved effective autoscaling policy (the global default when the
// service stores {}).
func summarizeService(row *InferenceService, effective *AutoscalingPolicy) *inferv1.InferenceServiceSummary {
	enabled := false
	min, max := 0, 0
	if effective != nil {
		enabled = effective.Enabled
		min = effective.MinReplicas
		max = effective.MaxReplicas
	}
	return &inferv1.InferenceServiceSummary{
		ServiceId:          row.ID,
		Name:               row.Name,
		ModelId:            row.ModelID,
		ModelVersion:       row.ModelVersion,
		ImageId:            row.ImageID,
		Replicas:           clampToInt32(row.Replicas),
		State:              row.State,
		UpdatedAt:          row.UpdatedAt.Unix(),
		AutoscalingEnabled: enabled,
		PrefillEnabled:     effective != nil && effective.PrefillEnabled,
		CurrentReplicas:    clampToInt32(row.AutoscalingCurrentReplicas),
		MinReplicas:        clampToInt32(min),
		MaxReplicas:        clampToInt32(max),
		AutoscalingState:   autoscalingStateProto(row.AutoscalingState),
		OrganizationId:     row.OrganizationID,
		// The accelerator the service was created for. It is what the console
		// shows as "accelerator", and it was missing from the summary
		// entirely — the detail page read a field the API never sent, so the
		// row rendered empty even though the column was populated.
		Accelerator:          row.Accelerator,
		AcceleratorType:      row.AcceleratorType,
		Topology:             storedTopologyName(row.Topology),
		TensorParallelSize:   clampToInt32(maxInt(row.TensorParallelSize, 1)),
		PipelineParallelSize: clampToInt32(maxInt(row.PipelineParallelSize, 1)),
		PrefillReplicas:      clampToInt32(row.PrefillReplicas),
		DecodeReplicas:       clampToInt32(row.DecodeReplicas),
		Scheduling:           schedulingToProto(row),
		Rdma:                 protoRdma(rdmaSpecFromRow(row)),
	}
}

// restrictedServiceIDs returns which of the given services carry an access
// policy. One query, so a page of 20 services does not cost 20 round trips.
func (s *Service) restrictedServiceIDs(ctx context.Context, repo *InferenceServiceRepository, serviceIDs []string) map[string]bool {
	out := make(map[string]bool, len(serviceIDs))
	if len(serviceIDs) == 0 {
		return out
	}
	restricted, err := repo.RestrictedServiceIDs(ctx, serviceIDs)
	if err != nil {
		// A policy read failure must not hide the list; the console shows
		// the row as unrestricted, which is the safe default for display
		// only (the enforcement path reads the policy directly).
		return out
	}
	for _, id := range restricted {
		out[id] = true
	}
	return out
}

// autoscalingStateProto maps the stored autoscaling state string to the
// proto enum.
func autoscalingStateProto(state string) inferv1.AutoscalingState {
	switch state {
	case "disabled":
		return inferv1.AutoscalingState_AUTOSCALING_STATE_DISABLED
	case "steady":
		return inferv1.AutoscalingState_AUTOSCALING_STATE_STEADY
	case "scaling-up":
		return inferv1.AutoscalingState_AUTOSCALING_STATE_SCALING_UP
	case "scaling-down":
		return inferv1.AutoscalingState_AUTOSCALING_STATE_SCALING_DOWN
	case "scaled-to-zero":
		return inferv1.AutoscalingState_AUTOSCALING_STATE_SCALED_TO_ZERO
	case "cold-starting":
		return inferv1.AutoscalingState_AUTOSCALING_STATE_COLD_STARTING
	case "error":
		return inferv1.AutoscalingState_AUTOSCALING_STATE_ERROR
	default:
		return inferv1.AutoscalingState_AUTOSCALING_STATE_UNSPECIFIED
	}
}

// clampToInt32 bounds v to the int32 range proto fields accept.
func clampToInt32(v int) int32 {
	if v > math.MaxInt32 {
		return math.MaxInt32
	}
	if v < 0 {
		return 0
	}
	return int32(v)
}

// normalizePagination clamps the page request: offset >= 0, limit
// defaults to 20 when unset or non-positive, capped at 100.
func normalizePagination(page *commonv1.PageRequest) (offset, limit int) {
	offset = 0
	if page != nil && page.GetOffset() > 0 {
		offset = int(page.GetOffset())
	}
	limit = listDefaultLimit
	if page != nil && page.GetLimit() > 0 {
		limit = int(page.GetLimit())
	}
	if limit > listMaxLimit {
		limit = listMaxLimit
	}
	return offset, limit
}

// okResponse is the shared success response envelope.
func okResponse() *commonv1.Response {
	return &commonv1.Response{Code: 0, Message: "ok"}
}

// ClusterPlacementBackfiller assigns a default cluster to services that
// predate multi-cluster placement (feature #40, AD8). It is a one-time
// startup migration so existing single-cluster deployments keep their
// placement view.
type ClusterPlacementBackfiller struct {
	svc *Service
}

// NewClusterPlacementBackfiller builds a ClusterPlacementBackfiller.
func NewClusterPlacementBackfiller(svc *Service) *ClusterPlacementBackfiller {
	return &ClusterPlacementBackfiller{svc: svc}
}

// Run implements server.Runner: it resolves the default cluster and
// backfills services with an empty cluster_id once, then returns.
func (b *ClusterPlacementBackfiller) Run(ctx context.Context) error {
	if b.svc == nil || b.svc.clusterResolver == nil {
		return nil
	}
	clusterID, err := b.svc.clusterResolver.ResolveCluster(ctx, "")
	if err != nil {
		logger.S().Warnw("infer: cluster placement backfill skipped, resolve failed", "err", err)
		return nil
	}
	if clusterID == "" {
		return nil
	}
	repo, err := b.svc.repository()
	if err != nil {
		logger.S().Warnw("infer: cluster placement backfill skipped, repository unavailable", "err", err)
		return nil
	}
	n, err := repo.BackfillClusterPlacement(ctx, clusterID)
	if err != nil {
		logger.S().Warnw("infer: cluster placement backfill failed", "err", err)
		return nil
	}
	if n > 0 {
		logger.S().Infow("infer: backfilled cluster placement", "cluster_id", clusterID, "services", n)
	}
	return nil
}

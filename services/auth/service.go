// Package auth implements the authentication and authorization service:
// local accounts, API keys and the gateway-facing key verification used
// to authenticate inference traffic.
package auth

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	goredis "github.com/redis/go-redis/v9"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"gorm.io/gorm"

	authv1 "github.com/go-taas/go-taas/proto/taas/auth/v1"
	commonv1 "github.com/go-taas/go-taas/proto/taas/common/v1"

	"github.com/go-taas/go-taas/pkg/config"
	apierrors "github.com/go-taas/go-taas/pkg/errors"
	"github.com/go-taas/go-taas/pkg/logger"
	"github.com/go-taas/go-taas/pkg/server"
	"github.com/go-taas/go-taas/services/audit"
	"github.com/go-taas/go-taas/services/tenancy"
)

// ServiceName is the unique name of this service.
const ServiceName = "auth"

// apiKeyRole is the role bound to every API key until per-key roles
// exist (features #6/#7).
const apiKeyRole = "agent"

// Pagination bounds for ListAPIKeys.
const (
	listDefaultLimit = 20
	listMaxLimit     = 100
)

// organizationMetadataKey is the gRPC metadata key carrying the
// transitional caller organization, set by the gateway from the
// X-Organization-Id HTTP header. Replaced by session-derived identity
// in feature #7.
const organizationMetadataKey = "x-organization-id"

// Service implements the auth gRPC service.
type Service struct {
	authv1.UnimplementedAuthServiceServer

	components server.Components
	repo       *APIKeyRepository
	cache      verdictCache
	hashParams config.Argon2Params

	// orgGuard validates the transitional organization context against
	// the organizations table (feature #6). Nil until wired: unit tests
	// skip validation; main.go and FVT always wire it.
	orgGuard *tenancy.OrgGuard

	// orgQuotaReader reads an org's resource quotas for the VerifyAPIKey
	// verdict (feature #51, AD12). Nil until wired: the verdict's quota
	// fields read 0 = unlimited (the transitional seam convention).
	orgQuotaReader tenancy.OrgQuotaReader

	// quotaResolver resolves the three-level (organization, project,
	// personal) effective limits that ride the verdict. When wired it
	// supersedes orgQuotaReader; nil keeps the organization-only rule.
	quotaResolver tenancy.QuotaResolver

	// limiter enforces the cross-request data-plane budgets (concurrency,
	// tokens per minute) in Redis. Nil until lazily wired from the shared
	// components; a nil limiter with no configured limits is a no-op.
	limiter dataPlaneLimiter

	// projectLookup resolves project facts for API key ownership
	// validation and display. Nil until wired: project assignment is
	// validated for shape only.
	projectLookup ProjectLookup

	// roleGuard resolves the caller's organization role for API key
	// management. Nil until wired: the transitional organization
	// boundary is the only gate.
	roleGuard *tenancy.RoleGuard

	// ssoRepo persists SSO providers, identity bindings, and users
	// (feature #7). Wired lazily from the shared components.
	ssoRepo *SSORepository

	// sessionStore is the Redis-backed session store (feature #7). Nil
	// until wired: session RPCs return 10027; main.go and FVT wire it.
	sessionStore *SessionStore

	// sessionReaper revokes every session an account holds, so a role change
	// takes effect at once instead of at token expiry. Nil until wired: the
	// role still changes, and the next login reflects it.
	sessionReaper SessionReaper

	// membershipResolver derives session roles/accessible orgs from
	// org_members (feature #10, AD2/AD11). Nil until wired: unit tests
	// fall back to IdP claims; main.go and FVT wire it.
	membershipResolver *tenancy.MembershipResolver

	// modelAuthorizer resolves whether an organization may use a model
	// (feature-13, AD5): the data-plane half of the per-tenant model
	// authorization gate. Nil until wired: the model field of
	// VerifyAPIKey stays accepted-but-ignored.
	modelAuthorizer ModelAuthorizer

	// modelExistenceChecker resolves whether a model ID exists in the
	// catalog (feature #46, AD6): the write-time half of the key scope
	// validation. Nil until wired: scope writes containing unknown
	// model IDs are accepted (transitional fail-open).
	modelExistenceChecker ModelExistenceChecker

	// groupExistenceChecker resolves whether a routing group ID exists
	// (feature #49, AD13): the widened write-time validation of key
	// scope lists, which may now carry group ids. Nil until wired:
	// catalog-only validation.
	groupExistenceChecker GroupExistenceChecker

	// modelAuthCache caches the per-(org, model) authorization verdict
	// (feature-13, AD6). Wired lazily from the Redis component, or
	// directly by unit tests; nil means the check runs uncached.
	modelAuthCache modelAuthCache

	// pluginFactory builds the IdP plugin for a provider type. It is
	// the injection point for tests to substitute a fake plugin.
	pluginFactory func(string) (IDPPlugin, error)

	// auditRecorder is the best-effort audit recorder (feature #15,
	// AD3). Nil until wired: no audit events are produced. Mutating
	// RPCs call it after the mutation succeeds and ignore its failure.
	auditRecorder AuditRecorder

	// systemCredential is the plaintext synthetic platform credential
	// held in memory for the load-test runner (feature #20, AD11). It
	// is seeded by Migrate and never persisted; empty means "not
	// seeded" and GetSystemCredential fails closed.
	systemCredential string

	// fundsGate is the billing-side balance and spend-cap check the data
	// plane asks after a key verifies (feature #8's CheckFunds). Nil
	// until wired: verification then runs ungated.
	fundsGate FundsGate

	// fundsCache short-circuits the gate for a few seconds so a burst of
	// requests costs one account read, not one per request.
	fundsCache fundsGateCache
}

// AuditRecorder is the best-effort, non-fatal audit recorder seam
// (feature #15, AD3). It is implemented by the audit module and injected
// at wiring time. A failure is logged and never fails the mutation.
type AuditRecorder interface {
	// Record writes one audit event best-effort; it never returns an
	// error.
	Record(ctx context.Context, ev *audit.AuditEvent)
}

// New constructs the auth service. The repository and cache are wired
// lazily on first use from the shared components (the database and
// Redis components are initialized by server Init, which runs after
// service construction).
func New(components server.Components) *Service {
	return &Service{components: components}
}

// NewWithRepositoryAndCache constructs an auth service bound directly to
// a repository and verdict cache. It is the injection point used by
// tests and by any embedding that bypasses the shared components.
func NewWithRepositoryAndCache(repo *APIKeyRepository, cache verdictCache, hashParams config.Argon2Params) *Service {
	return &Service{repo: repo, cache: cache, hashParams: hashParams}
}

// NewForFVT constructs an auth service bound to a caller-provided GORM
// database with the in-memory verdict cache and fast test hash
// parameters. It exists so full-verification tests can wire the real
// service stack against a disposable database.
func NewForFVT(db *gorm.DB) *Service {
	repo := NewAPIKeyRepository(db)
	return &Service{
		repo:          repo,
		cache:         newFakeVerdictCache(),
		hashParams:    config.Argon2Params{Algorithm: "argon2id", Time: 1, MemoryMiB: 16, Parallelism: 1},
		ssoRepo:       NewSSORepository(db),
		pluginFactory: NewPlugin,
	}
}

// MigrateSchemaForFVT applies the auth schema (api_keys, sso_providers,
// identity_bindings, users) onto a caller-provided database for
// full-verification tests.
func MigrateSchemaForFVT(db *gorm.DB) error {
	return db.AutoMigrate(&APIKey{}, &SSOProvider{}, &IdentityBinding{}, &User{})
}

// AttachToServer implements server.Service.
func (s *Service) AttachToServer(grpcServer *grpc.Server) {
	authv1.RegisterAuthServiceServer(grpcServer, s)
}

// ServiceName implements server.Service.
func (s *Service) ServiceName() string { return ServiceName }

// GetServiceHandlerRegisterFn implements server.ServiceWithGateway.
func (s *Service) GetServiceHandlerRegisterFn() server.ServiceHandlerRegisterFn {
	return authv1.RegisterAuthServiceHandler
}

// Migrate implements server.Migrator: it creates/updates the api_keys,
// sso_providers, identity_bindings, and users tables via GORM
// AutoMigrate. The GORM model is the single source of truth for the
// schema.
func (s *Service) Migrate(ctx context.Context) error {
	db, err := s.gormDB()
	if err != nil {
		return err
	}
	if err := db.WithContext(ctx).AutoMigrate(&APIKey{}, &SSOProvider{}, &IdentityBinding{}, &User{}); err != nil {
		return err
	}
	// Feature #20 (AD11): seed the synthetic platform credential used by
	// the load-test runner. The plaintext stays in memory only.
	if err := s.seedSystemCredential(ctx, NewAPIKeyRepository(db)); err != nil {
		return err
	}
	// Feature-22 (AD6/AD10): seed the compose Keycloak provider, the
	// admin user, and the admin user's identity binding idempotently.
	return s.seedComposeProviderAndAdmin(ctx)
}

// gormDB resolves the *gorm.DB from the wired repository or the shared
// components.
func (s *Service) gormDB() (*gorm.DB, error) {
	if s.repo != nil {
		return s.repo.db.DB(context.Background()), nil
	}
	if s.components == nil || s.components.DB() == nil {
		return nil, apierrors.Newf(apierrors.CodeInternal, "auth: database component unavailable")
	}
	raw := s.components.DB().GormDB()
	db, ok := raw.(*gorm.DB)
	if !ok {
		return nil, apierrors.Newf(apierrors.CodeInternal, "auth: unexpected database handle type %T", raw)
	}
	return db, nil
}

// repository lazily wires and returns the API key repository.
func (s *Service) repository() (*APIKeyRepository, error) {
	if s.repo != nil {
		return s.repo, nil
	}
	db, err := s.gormDB()
	if err != nil {
		return nil, err
	}
	s.repo = NewAPIKeyRepository(db)
	return s.repo, nil
}

// ValidateActiveAPIKey checks that keyID is active and owned by orgID without returning secret material.
func (s *Service) ValidateActiveAPIKey(ctx context.Context, orgID, keyID string) error {
	repo, err := s.repository()
	if err != nil {
		return err
	}
	_, err = repo.FindActiveByIDAndOrganization(ctx, orgID, keyID, time.Now().UTC())
	return err
}

// verdictCacheFor lazily wires and returns the verdict cache.
func (s *Service) verdictCacheFor() (verdictCache, error) {
	if s.cache != nil {
		return s.cache, nil
	}
	if s.components == nil || s.components.Redis() == nil {
		// No Redis component: fail closed with an explicit error rather
		// than silently skipping the cache.
		return nil, apierrors.Newf(apierrors.CodeInternal, "auth: redis component unavailable")
	}
	raw := s.components.Redis().Client()
	client, ok := raw.(*goredis.Client)
	if !ok {
		return nil, apierrors.Newf(apierrors.CodeInternal, "auth: unexpected redis handle type %T", raw)
	}
	s.cache = newRedisVerdictCache(client, s.apiKeyCacheTTL())
	return s.cache, nil
}

// apiKeyCacheTTL returns the configured positive-cache TTL, defaulting
// to 30s (aligned to the Wasm local cache TTL so the revoke propagation
// bound holds even when the Redis delete fails).
func (s *Service) apiKeyCacheTTL() time.Duration {
	if cfg := config.GetConfig(); cfg != nil && cfg.Auth.APIKeyCacheTTL > 0 {
		return cfg.Auth.APIKeyCacheTTL
	}
	return 30 * time.Second
}

// hashParamsFor returns the Argon2id parameters, falling back to the
// shipped defaults for zero values.
func (s *Service) hashParamsFor() config.Argon2Params {
	if s.hashParams != (config.Argon2Params{}) {
		return s.hashParams
	}
	if cfg := config.GetConfig(); cfg != nil {
		return cfg.Auth.APIKeyHash.WithDefaults()
	}
	return config.Argon2Params{}.WithDefaults()
}

// resolveOrganizationID reads the transitional caller organization from
// the x-organization-id gRPC metadata (set by the gateway from the
// X-Organization-Id HTTP header). Missing or empty values are
// unauthorized. Replaced by session-derived identity in feature #7.
func resolveOrganizationID(ctx context.Context) (string, error) {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return "", apierrors.New(apierrors.CodeUnauthorized)
	}
	values := md.Get(organizationMetadataKey)
	if len(values) == 0 || strings.TrimSpace(values[0]) == "" {
		return "", apierrors.New(apierrors.CodeUnauthorized)
	}
	return strings.TrimSpace(values[0]), nil
}

// SetOrgGuard injects the tenancy read guard (the SetDeleteModelGuard
// pattern). Production and FVT wire it; unit tests leave it nil so
// checkOrg no-ops.
func (s *Service) SetOrgGuard(g *tenancy.OrgGuard) { s.orgGuard = g }

// SetOrgQuotaReader injects the tenancy org-quota reader (feature #51,
// AD12). Nil reads as unlimited (existing FVT setups unchanged).
func (s *Service) SetOrgQuotaReader(r tenancy.OrgQuotaReader) { s.orgQuotaReader = r }

// SetSessionStore injects the Redis-backed session store (feature #7).
// Production and FVT wire it; unit tests leave it nil so session RPCs
// return 10027.
func (s *Service) SetSessionStore(st *SessionStore) { s.sessionStore = st }

// SessionStoreClient returns the session store's Redis client, or nil
// when no session store is wired. It is a test seam for FVT to read
// verification codes directly.
func (s *Service) SessionStoreClient() *goredis.Client {
	if s.sessionStore == nil {
		return nil
	}
	return s.sessionStore.client
}

// SetMembershipResolver injects the org_members membership resolver
// (feature #10, AD2/AD11). Production and FVT wire it; unit tests leave
// it nil so session derivation falls back to IdP claims.
func (s *Service) SetMembershipResolver(r *tenancy.MembershipResolver) { s.membershipResolver = r }

// SetAuditRecorder injects the best-effort audit recorder (feature #15,
// AD3). Production and FVT wire it; unit tests leave it nil so no audit
// events are produced.
func (s *Service) SetAuditRecorder(r AuditRecorder) { s.auditRecorder = r }

// CreateSessionForTest creates a session in the store directly. It is
// used by FVT to seed a session without going through the SSO flow.
func (s *Service) CreateSessionForTest(ctx context.Context, sess *Session, accessToken string) error {
	if s.sessionStore == nil {
		return apierrors.New(apierrors.CodeSessionInvalid)
	}
	return s.sessionStore.Create(ctx, sess, accessToken)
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

// ListAPIKeys returns the API keys of the caller's organization.
func (s *Service) ListAPIKeys(ctx context.Context, req *authv1.ListAPIKeysRequest) (*authv1.ListAPIKeysResponse, error) {
	orgID, err := s.resolveOrgContext(ctx)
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

	access, err := s.resolveKeyAccess(ctx, orgID)
	if err != nil {
		return nil, err
	}
	offset, limit := normalizePagination(req.GetPage())
	filter := APIKeyFilter{
		OrganizationID: orgID,
		ActiveOnly:     req.GetActiveOnly(),
		ProjectID:      strings.TrimSpace(req.GetProjectId()),
	}
	switch scope := strings.TrimSpace(req.GetScope()); scope {
	case "", "mine":
		if access.hasSession {
			owner := access.userID
			filter.OwnerUserID = &owner
		}
	case "shared":
		filter.SharedOnly = true
	case "all":
		if access.hasSession && !access.admin {
			return nil, apierrors.New(apierrors.CodeForbidden)
		}
	default:
		return nil, apierrors.Newf(apierrors.CodeAPIKeyInvalid, "auth: unknown scope %q", scope)
	}
	if requestedOwner := strings.TrimSpace(req.GetOwnerUserId()); requestedOwner != "" {
		if access.hasSession && !access.admin && requestedOwner != access.userID {
			return nil, apierrors.New(apierrors.CodeForbidden)
		}
		filter.OwnerUserID = &requestedOwner
		filter.SharedOnly = false
	}
	rows, total, err := repo.ListByFilter(ctx, filter, offset, limit, time.Now())
	if err != nil {
		return nil, err
	}

	keys := make([]*authv1.APIKeySummary, 0, len(rows))
	for _, row := range rows {
		keys = append(keys, s.summarizeAPIKeyWithLookup(ctx, row))
	}
	return &authv1.ListAPIKeysResponse{
		Response: okResponse(),
		Keys:     keys,
		PageMeta: &commonv1.PageMeta{Total: total, Offset: int64(offset), Limit: clampInt32(limit)},
	}, nil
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

// clampInt32 clamps v into the int32 range so proto fields never
// overflow on 32-bit hosts.
func clampInt32(v int) int32 {
	if v < math.MinInt32 {
		return math.MinInt32
	}
	if v > math.MaxInt32 {
		return math.MaxInt32
	}
	return int32(v)
}

// summarizeAPIKey maps a row to the masked summary. It never carries the
// secret or the hash.
func summarizeAPIKey(row *APIKey) *authv1.APIKeySummary {
	summary := &authv1.APIKeySummary{
		KeyId:        row.ID,
		Name:         row.Name,
		Prefix:       row.Prefix,
		CreatedAt:    row.CreatedAt.Unix(),
		Revoked:      row.Revoked,
		RateLimitRpm: row.RateLimitRPM,
		RateLimitTpm: row.RateLimitTPM,
		Models:       decodeModelIDs(row.Models),
		// Ownership is always present on the wire: the ids are the
		// stable reference, the names are display sugar.
		OrganizationId: row.OrganizationID,
		Shared:         row.OwnerUserID == nil,
	}
	if row.OwnerUserID != nil {
		summary.OwnerUserId = *row.OwnerUserID
	}
	if row.ProjectID != nil {
		summary.ProjectId = *row.ProjectID
	}
	if row.ExpiresAt != nil {
		summary.ExpiresAt = row.ExpiresAt.Unix()
	}
	if row.RevokedAt != nil {
		summary.RevokedAt = row.RevokedAt.Unix()
	}
	return summary
}

// maxKeyScopeModels bounds a key's model allow-list (feature #46, AD1).
const maxKeyScopeModels = 50

// validateKeyScope validates a model allow-list for CreateAPIKey and
// UpdateAPIKeyScope (feature #46, §5.2): each ID is trimmed and must be
// non-empty, duplicates are rejected, the list is capped at 50, and —
// when the existence checker is wired — every ID must exist in the
// catalog. An empty list is valid and clears the scope.
func (s *Service) validateKeyScope(ctx context.Context, models []string) ([]string, error) {
	if len(models) == 0 {
		return nil, nil
	}
	if len(models) > maxKeyScopeModels {
		return nil, apierrors.Newf(apierrors.CodeAPIKeyInvalid, "auth: at most %d models are allowed", maxKeyScopeModels)
	}
	seen := make(map[string]struct{}, len(models))
	trimmed := make([]string, 0, len(models))
	for _, m := range models {
		id := strings.TrimSpace(m)
		if id == "" {
			return nil, apierrors.Newf(apierrors.CodeAPIKeyInvalid, "auth: model id must not be empty")
		}
		if _, dup := seen[id]; dup {
			return nil, apierrors.Newf(apierrors.CodeAPIKeyInvalid, "auth: duplicate model id %q", id)
		}
		seen[id] = struct{}{}
		trimmed = append(trimmed, id)
	}
	if err := s.checkModelsExist(ctx, trimmed); err != nil {
		return nil, err
	}
	return trimmed, nil
}

// CreateAPIKey issues a new API key. The plaintext key is returned
// exactly once; only its salted hash is stored.
func (s *Service) CreateAPIKey(ctx context.Context, req *authv1.CreateAPIKeyRequest) (*authv1.CreateAPIKeyResponse, error) {
	orgID, err := s.resolveOrgContext(ctx)
	if err != nil {
		return nil, err
	}
	// A disabled organization cannot accrue new keys (FR3.2, 10017).
	if err := s.checkOrg(ctx, orgID, true); err != nil {
		return nil, err
	}

	// Validate the name: 1-64 characters after trimming.
	name := strings.TrimSpace(req.GetName())
	if name == "" || len(name) > 64 {
		return nil, apierrors.Newf(apierrors.CodeAPIKeyInvalid, "auth: name must be 1-64 characters")
	}

	// Optional expiry must be strictly in the future.
	var expiresAt *time.Time
	if req.GetExpiresAt() != 0 {
		t := time.Unix(req.GetExpiresAt(), 0).UTC()
		if !t.After(time.Now()) {
			return nil, apierrors.Newf(apierrors.CodeAPIKeyInvalid, "auth: expires_at must be in the future")
		}
		expiresAt = &t
	}

	// Rate limits must be non-negative (0 = unlimited, feature #11).
	if req.GetRateLimitRpm() < 0 || req.GetRateLimitTpm() < 0 {
		return nil, apierrors.Newf(apierrors.CodeAPIKeyInvalid, "auth: rate limits must be non-negative")
	}

	// Optional model allow-list (feature #46, AD1): validated against
	// the same rules as scope edits; empty = unrestricted.
	models, err := s.validateKeyScope(ctx, req.GetModels())
	if err != nil {
		return nil, err
	}

	// Ownership (organization + optional project + personal owner). A
	// member's key is their own; an administrator may create a shared
	// key or assign another member.
	access, err := s.resolveKeyAccess(ctx, orgID)
	if err != nil {
		return nil, err
	}
	owner, err := s.resolveRequestedOwner(ctx, orgID, access, req.GetOwnerUserId(), req.GetShared())
	if err != nil {
		return nil, err
	}
	project, err := s.resolveRequestedProject(ctx, orgID, access, req.GetProjectId())
	if err != nil {
		return nil, err
	}

	repo, err := s.repository()
	if err != nil {
		return nil, err
	}

	// Generate the key material. The plaintext never leaves this scope
	// except in the response below; it is never logged.
	plaintext, err := GenerateAPIKey()
	if err != nil {
		return nil, apierrors.Wrap(apierrors.CodeInternal, err, "auth: generate api key")
	}
	digest := KeyDigest(plaintext)
	salt, err := NewSalt()
	if err != nil {
		return nil, apierrors.Wrap(apierrors.CodeInternal, err, "auth: generate salt")
	}
	saltedHash := HashKey(digest, salt, s.hashParamsFor())

	row := &APIKey{
		ID:             uuid.NewString(),
		Name:           name,
		Prefix:         plaintext[:8],
		LookupHash:     digest,
		Salt:           salt,
		SaltedHash:     saltedHash,
		OrganizationID: orgID,
		OwnerUserID:    owner,
		ProjectID:      project,
		CreatedAt:      time.Now().UTC(),
		ExpiresAt:      expiresAt,
		Revoked:        false,
		RateLimitRPM:   req.GetRateLimitRpm(),
		RateLimitTPM:   req.GetRateLimitTpm(),
		Models:         encodeModelIDs(models),
	}
	if err := repo.Create(ctx, row); err != nil {
		return nil, err
	}
	s.recordAudit(ctx, &audit.AuditEvent{
		OrganizationID: orgID,
		ActorUserID:    actorIDFor(access),
		ActorType:      actorTypeFor(access),
		Action:         "api_key.create",
		ResourceType:   "api_key",
		ResourceID:     row.ID,
		Result:         "success",
		Metadata:       ownershipMetadata(owner, project),
	})

	return &authv1.CreateAPIKeyResponse{
		Response: okResponse(),
		ApiKey:   plaintext,
		KeyId:    row.ID,
	}, nil
}

// RevokeAPIKey revokes an API key. Revocation takes effect after the
// gateway-side cache TTL expires.
func (s *Service) RevokeAPIKey(ctx context.Context, req *authv1.RevokeAPIKeyRequest) (*authv1.RevokeAPIKeyResponse, error) {
	orgID, err := s.resolveOrgContext(ctx)
	if err != nil {
		return nil, err
	}
	// Revocation stays allowed under a disabled organization: it
	// reduces risk, it never accrues spend.
	if err := s.checkOrg(ctx, orgID, false); err != nil {
		return nil, err
	}
	if req.GetKeyId() == "" {
		return nil, apierrors.Newf(apierrors.CodeAPIKeyInvalid, "auth: key_id is required")
	}

	row, access, err := s.requireKeyManage(ctx, orgID, req.GetKeyId())
	if err != nil {
		return nil, err
	}
	repo, err := s.repository()
	if err != nil {
		return nil, err
	}
	lookupHash, err := repo.RevokeByIDAndOrganization(ctx, orgID, row.ID, time.Now().UTC())
	if err != nil {
		return nil, err
	}

	// Invalidate the positive-cache entry. A failure only degrades the
	// propagation bound to the Redis TTL; it must not fail the revoke.
	cache, err := s.verdictCacheFor()
	if err == nil {
		if delErr := cache.Delete(ctx, lookupHash); delErr != nil {
			logger.S().Warnw("auth: delete api key cache entry failed",
				"key_id", req.GetKeyId(), "err", delErr)
		}
	} else {
		logger.S().Warnw("auth: verdict cache unavailable during revoke", "err", err)
	}

	// Feature #15: record the successful revoke best-effort (AC1/AC3).
	s.recordAudit(ctx, &audit.AuditEvent{
		OrganizationID: orgID,
		ActorUserID:    actorIDFor(access),
		ActorType:      actorTypeFor(access),
		Action:         "api_key.revoke",
		ResourceType:   "api_key",
		ResourceID:     req.GetKeyId(),
		Result:         "success",
	})

	return &authv1.RevokeAPIKeyResponse{Response: okResponse()}, nil
}

// RestoreAPIKey lifts a soft revocation on a key that has not expired.
// Revocation only flips a flag, so the same secret works again; an
// expired key cannot be restored because expiry is an independent check
// the caller can only change through UpdateAPIKey.
func (s *Service) RestoreAPIKey(ctx context.Context, req *authv1.RestoreAPIKeyRequest) (*authv1.RestoreAPIKeyResponse, error) {
	orgID, err := s.resolveOrgContext(ctx)
	if err != nil {
		return nil, err
	}
	// Restoring a key under a disabled organization would re-enable
	// spend, so it needs an active tenant like a create does.
	if err := s.checkOrg(ctx, orgID, true); err != nil {
		return nil, err
	}
	if req.GetKeyId() == "" {
		return nil, apierrors.Newf(apierrors.CodeAPIKeyInvalid, "auth: key_id is required")
	}
	row, access, err := s.requireKeyManage(ctx, orgID, req.GetKeyId())
	if err != nil {
		return nil, err
	}
	if row.ExpiresAt != nil && time.Now().After(*row.ExpiresAt) {
		return nil, apierrors.New(apierrors.CodeAPIKeyExpired)
	}

	repo, err := s.repository()
	if err != nil {
		return nil, err
	}
	restored, lookupHash, err := repo.RestoreByIDAndOrganization(ctx, orgID, row.ID)
	if err != nil {
		return nil, err
	}
	if restored == nil {
		return nil, apierrors.New(apierrors.CodeAPIKeyNotFound)
	}

	// Drop the negative/positive cache entry so the key verifies again on
	// the next request rather than after the TTL.
	if cache, cacheErr := s.verdictCacheFor(); cacheErr == nil {
		if delErr := cache.Delete(ctx, lookupHash); delErr != nil {
			logger.S().Warnw("auth: delete api key cache entry failed on restore",
				"key_id", restored.ID, "err", delErr)
		}
	}

	s.recordAudit(ctx, &audit.AuditEvent{
		OrganizationID: orgID,
		ActorUserID:    actorIDFor(access),
		ActorType:      actorTypeFor(access),
		Action:         "api_key.restore",
		ResourceType:   "api_key",
		ResourceID:     restored.ID,
		Result:         "success",
	})
	return &authv1.RestoreAPIKeyResponse{
		Response: okResponse(),
		Key:      s.summarizeAPIKeyWithLookup(ctx, restored),
	}, nil
}

// recordAudit writes one audit event best-effort (feature #15, AD3). A
// recorder failure is logged and never fails or rolls back the mutation.
func (s *Service) recordAudit(ctx context.Context, ev *audit.AuditEvent) {
	if s.auditRecorder == nil {
		return
	}
	s.auditRecorder.Record(ctx, ev)
}

// UpdateAPIKey edits a key's name, expiry and rate limits post-creation
// (feature #11, AD4). It never returns the plaintext and never changes
// the secret.
func (s *Service) UpdateAPIKey(ctx context.Context, req *authv1.UpdateAPIKeyRequest) (*authv1.UpdateAPIKeyResponse, error) {
	orgID, err := s.resolveOrgContext(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.checkOrg(ctx, orgID, false); err != nil {
		return nil, err
	}
	if req.GetKeyId() == "" {
		return nil, apierrors.Newf(apierrors.CodeAPIKeyInvalid, "auth: key_id is required")
	}

	// Validate the name: 1-64 characters after trimming.
	name := strings.TrimSpace(req.GetName())
	if name == "" || len(name) > 64 {
		return nil, apierrors.Newf(apierrors.CodeAPIKeyInvalid, "auth: name must be 1-64 characters")
	}

	// Optional expiry must be strictly in the future; 0 clears it.
	var expiresAt *time.Time
	if req.GetExpiresAt() != 0 {
		t := time.Unix(req.GetExpiresAt(), 0).UTC()
		if !t.After(time.Now()) {
			return nil, apierrors.Newf(apierrors.CodeAPIKeyInvalid, "auth: expires_at must be in the future")
		}
		expiresAt = &t
	}

	// Rate limits must be non-negative (0 = unlimited).
	if req.GetRateLimitRpm() < 0 || req.GetRateLimitTpm() < 0 {
		return nil, apierrors.Newf(apierrors.CodeAPIKeyInvalid, "auth: rate limits must be non-negative")
	}

	if _, _, err := s.requireKeyManage(ctx, orgID, req.GetKeyId()); err != nil {
		return nil, err
	}
	repo, err := s.repository()
	if err != nil {
		return nil, err
	}
	row, err := repo.UpdateByIDAndOrganization(ctx, orgID, req.GetKeyId(), name, expiresAt, req.GetRateLimitRpm(), req.GetRateLimitTpm())
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, apierrors.New(apierrors.CodeAPIKeyNotFound)
	}

	// Invalidate the positive-cache entry so the new limits propagate
	// within the cache TTL (AD1). A failure only degrades the bound.
	cache, err := s.verdictCacheFor()
	if err == nil {
		if delErr := cache.Delete(ctx, row.LookupHash); delErr != nil {
			logger.S().Warnw("auth: delete api key cache entry failed on update",
				"key_id", req.GetKeyId(), "err", delErr)
		}
	}

	return &authv1.UpdateAPIKeyResponse{
		Response: okResponse(),
		Key:      summarizeAPIKey(row),
	}, nil
}

// UpdateAPIKeyScope replaces a key's model allow-list (feature #46,
// AD5). The list is the complete replacement: empty clears the scope.
// It never changes the secret, never returns the plaintext, and is
// user-surface only (no admin binding exists).
func (s *Service) UpdateAPIKeyScope(ctx context.Context, req *authv1.UpdateAPIKeyScopeRequest) (*authv1.UpdateAPIKeyScopeResponse, error) {
	orgID, err := s.resolveOrgContext(ctx)
	if err != nil {
		return nil, err
	}
	// Scope edits stay allowed under a disabled organization: they
	// tighten or clear a key's reach, they never accrue spend.
	if err := s.checkOrg(ctx, orgID, false); err != nil {
		return nil, err
	}
	if req.GetKeyId() == "" {
		return nil, apierrors.Newf(apierrors.CodeAPIKeyInvalid, "auth: key_id is required")
	}

	// Validate the replacement list (feature #46, §5.2): trimmed
	// non-empty IDs, no duplicates, ≤ 50, catalog existence when the
	// checker is wired. Empty clears the scope.
	models, err := s.validateKeyScope(ctx, req.GetModels())
	if err != nil {
		return nil, err
	}
	if _, _, err := s.requireKeyManage(ctx, orgID, req.GetKeyId()); err != nil {
		return nil, err
	}

	repo, err := s.repository()
	if err != nil {
		return nil, err
	}
	row, before, err := repo.UpdateScopeByIDAndOrganization(ctx, orgID, req.GetKeyId(), encodeModelIDs(models))
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, apierrors.New(apierrors.CodeAPIKeyNotFound)
	}
	if row.Revoked {
		return nil, apierrors.New(apierrors.CodeAPIKeyRevoked)
	}

	// Invalidate the positive-cache entry so the new scope propagates
	// within the cache TTL (AD5). A failure only degrades the bound.
	cache, err := s.verdictCacheFor()
	if err == nil {
		if delErr := cache.Delete(ctx, row.LookupHash); delErr != nil {
			logger.S().Warnw("auth: delete api key cache entry failed on scope update",
				"key_id", req.GetKeyId(), "err", delErr)
		}
	}

	// Feature #46, AD9: record the scope change best-effort with the
	// before/after lists so the change is attributable and reviewable.
	// The actor is the session user when a session is present, else
	// "system" (the api_key.revoke precedent).
	actor := "system"
	if uid, err := s.SessionUserID(ctx); err == nil && uid != "" {
		actor = uid
	}
	if meta, mErr := json.Marshal(map[string]any{"before": before, "after": models}); mErr == nil {
		s.recordAudit(ctx, &audit.AuditEvent{
			OrganizationID: orgID,
			ActorUserID:    actor,
			ActorType:      "user",
			Action:         "api_key.scope_updated",
			ResourceType:   "api_key",
			ResourceID:     req.GetKeyId(),
			Result:         "success",
			Metadata:       string(meta),
		})
	}

	return &authv1.UpdateAPIKeyScopeResponse{
		Response: okResponse(),
		Key:      summarizeAPIKey(row),
	}, nil
}

// APIKeyModels returns the key's model-scope list (feature #49, the
// routing module's KeyScopeLister seam): the ids the key is restricted
// to — catalog model ids and, since feature #49, routing group ids.
// Empty means unscoped. An unknown key id returns an empty list (the
// resolver treats it as unscoped; the data plane rejects the key
// itself).
func (s *Service) APIKeyModels(ctx context.Context, apiKeyID string) ([]string, error) {
	if apiKeyID == "" {
		return nil, nil
	}
	repo, err := s.repository()
	if err != nil {
		return nil, err
	}
	var row APIKey
	if err := repo.DB(ctx).Select("models").Where("id = ?", apiKeyID).First(&row).Error; err != nil {
		// A miss or a soft-deleted key behaves as unscoped to the
		// resolver; the data plane rejects the key itself.
		return nil, nil
	}
	return decodeModelIDs(row.Models), nil
}

// VerifyAPIKey authenticates an inference request by its API key digest.
// It is called by the gateway on the data-plane request path.
func (s *Service) VerifyAPIKey(ctx context.Context, req *authv1.VerifyAPIKeyRequest) (*authv1.VerifyAPIKeyResponse, error) {
	digest := req.GetKeyDigest()
	if digest == "" {
		return nil, status.Error(codes.InvalidArgument, "auth: key digest is required")
	}
	if !IsValidDigest(digest) {
		return nil, apierrors.Newf(apierrors.CodeAPIKeyInvalid, "auth: key digest must be 64 lowercase hex characters")
	}

	cache, err := s.verdictCacheFor()
	if err != nil {
		return nil, err
	}

	// Positive cache hit: return the cached verdict.
	verdict, err := cache.Get(ctx, digest)
	if err != nil {
		// Cache read failure fails closed: reject rather than risk an
		// unverified accept.
		return nil, apierrors.Wrap(apierrors.CodeInternal, err, "auth: cache read failed")
	}
	if verdict == nil {
		repo, err := s.repository()
		if err != nil {
			return nil, err
		}
		row, err := repo.FindByLookupHash(ctx, digest)
		if err != nil {
			return nil, err
		}

		// Lazy status checks: no background job is involved.
		if row.Revoked {
			return nil, apierrors.New(apierrors.CodeAPIKeyRevoked)
		}
		if row.ExpiresAt != nil && time.Now().After(*row.ExpiresAt) {
			return nil, apierrors.New(apierrors.CodeAPIKeyExpired)
		}

		// Constant-time hash comparison. A mismatch after a lookup hit is an
		// integrity alert (SHA-256 collision or tampering).
		if !VerifyKeyHash(digest, row.Salt, row.SaltedHash, s.hashParamsFor()) {
			logger.S().Errorw("auth: api key hash mismatch after lookup hit", "key_id", row.ID)
			return nil, apierrors.New(apierrors.CodeAPIKeyInvalid)
		}

		verdict = &keyVerdict{
			OrganizationID: row.OrganizationID,
			KeyID:          row.ID,
			Role:           apiKeyRole,
			RateLimitRPM:   row.RateLimitRPM,
			RateLimitTPM:   row.RateLimitTPM,
			Models:         decodeModelIDs(row.Models),
			OwnerUserID:    derefString(row.OwnerUserID),
			ProjectID:      derefString(row.ProjectID),
			IsSystem:       row.IsSystem,
		}
		// The effective hot-path caps (the minimum of the non-zero
		// organization, project and personal limits) ride the verdict. A
		// read error logs a warning and degrades to the organization-only
		// rule (fail-open): an auth outage over a quota-display hiccup
		// would stop all inference.
		hotPath := s.effectiveHotPathLimits(ctx, row)
		verdict.MaxConcurrentRequests = hotPath.MaxConcurrentRequests
		verdict.MaxOutputTokensPerRequest = hotPath.MaxOutputTokensPerRequest
		verdict.MaxTokensPerMinute = hotPath.MaxTokensPerMinute
		verdict.MaxInputTokens = hotPath.MaxInputTokens
		if err := cache.Set(ctx, digest, verdict, s.apiKeyCacheTTL()); err != nil {
			// A cache write failure only costs performance, not security.
			logger.S().Warnw("auth: cache verdict write failed", "key_id", row.ID, "err", err)
		}
	}

	// Key-level model scope (feature #46, AD2/AD3): a scoped key may
	// only call the models in its allow-list. Enforced from the verdict
	// on both cache paths, before the org-level authorization so a
	// key-scope denial is distinguishable from an org denial (10039 vs
	// 10105). An empty list skips the check entirely: an unscoped key
	// behaves exactly as before (AC3).
	if len(verdict.Models) > 0 && req.GetModel() != "" {
		// The scope stores catalog ids while the data plane carries the
		// served name, so both sides are resolved to the catalog id before
		// comparing; a name that is not in the catalog can only match a
		// scope entry stored as that name.
		requested := strings.TrimSpace(req.GetModel())
		if s.modelAuthorizer != nil {
			if resolved, err := s.modelAuthorizer.ResolveModelRef(ctx, requested); err == nil && resolved != "" {
				requested = resolved
			}
		}
		allowed := false
		for _, m := range verdict.Models {
			if m == requested || m == strings.TrimSpace(req.GetModel()) {
				allowed = true
				break
			}
		}
		if !allowed {
			return nil, apierrors.New(apierrors.CodeAPIKeyModelNotAllowed)
		}
	}

	// The model field is the data-plane half of per-tenant model
	// authorization (feature-13, AC7): a restricted model the key's
	// organization is not granted is rejected here. source_ip stays
	// accepted-but-ignored in v1.
	if err := s.checkModelAuthorization(ctx, req.GetModel(), verdict.OrganizationID); err != nil {
		return nil, err
	}

	// Funds gate: a verified key still needs an account that can pay for
	// the call. Metering settles closed hours, so without this check a
	// drained prepaid balance would keep serving inference until the next
	// settlement pass (and then overdraw). Denial is 10502 → HTTP 402.
	if err := s.checkInferenceFunds(ctx, verdict, req.GetModel()); err != nil {
		return nil, err
	}

	return &authv1.VerifyAPIKeyResponse{
		Response:                  okResponse(),
		OrganizationId:            verdict.OrganizationID,
		KeyId:                     verdict.KeyID,
		Role:                      verdict.Role,
		RateLimitRpm:              verdict.RateLimitRPM,
		RateLimitTpm:              verdict.RateLimitTPM,
		MaxConcurrentRequests:     verdict.MaxConcurrentRequests,
		MaxOutputTokensPerRequest: verdict.MaxOutputTokensPerRequest,
		MaxTokensPerMinute:        verdict.MaxTokensPerMinute,
		MaxInputTokens:            verdict.MaxInputTokens,
		OwnerUserId:               verdict.OwnerUserID,
		ProjectId:                 verdict.ProjectID,
	}, nil
}

// hotPathLimits are the limits that ride the key verdict and are enforced on
// the data plane. Zero means unlimited for that dimension.
type hotPathLimits struct {
	MaxConcurrentRequests     int64
	MaxOutputTokensPerRequest int64
	MaxTokensPerMinute        int64
	MaxInputTokens            int64
}

// effectiveHotPathLimits resolves the caps the data plane enforces. The
// three-level resolver wins when wired; the organization-only reader is the
// fallback; both degrade to unlimited on a read error (a quota read must not
// stop authentication; the Redis admission controller still fails closed when
// it cannot answer).
func (s *Service) effectiveHotPathLimits(ctx context.Context, row *APIKey) hotPathLimits {
	if s.quotaResolver != nil {
		q, err := s.quotaResolver.EffectiveQuota(ctx, row.OrganizationID,
			derefString(row.ProjectID), derefString(row.OwnerUserID))
		if err == nil {
			return hotPathLimits{
				MaxConcurrentRequests:     q.MaxConcurrentRequests,
				MaxOutputTokensPerRequest: q.MaxOutputTokensPerRequest,
				MaxTokensPerMinute:        q.MaxTokensPerMinute,
				MaxInputTokens:            q.MaxInputTokens,
			}
		}
		logger.S().Warnw("auth: effective quota read failed, degrading to the organization rule",
			"org", row.OrganizationID, "key", row.ID, "err", err)
	}
	if s.orgQuotaReader == nil {
		return hotPathLimits{}
	}
	q, err := s.orgQuotaReader.OrgQuota(ctx, row.OrganizationID)
	if err != nil {
		logger.S().Warnw("auth: org quota read failed, degrading to unlimited",
			"org", row.OrganizationID, "err", err)
		return hotPathLimits{}
	}
	return hotPathLimits{
		MaxConcurrentRequests:     q.MaxConcurrentRequests,
		MaxOutputTokensPerRequest: q.MaxOutputTokensPerRequest,
		MaxTokensPerMinute:        q.MaxTokensPerMinute,
		MaxInputTokens:            q.MaxInputTokens,
	}
}

// derefString returns "" for a nil pointer and the value otherwise.
func derefString(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

// okResponse builds the success envelope.
func okResponse() *commonv1.Response {
	return &commonv1.Response{Code: 0, Message: "OK"}
}

// DeleteAPIKey removes an API key permanently, unlike RevokeAPIKey which keeps
// the row for the audit trail. The console offers both: an operator tidying up
// a leaked test key deletes it, while a production key is revoked so its
// history stays readable.
func (s *Service) DeleteAPIKey(ctx context.Context, req *authv1.DeleteAPIKeyRequest) (*authv1.DeleteAPIKeyResponse, error) {
	orgID, err := s.resolveOrgContext(ctx)
	if err != nil {
		return nil, err
	}
	// Deleting stays allowed under a disabled organization: it reduces
	// exposure and never accrues spend.
	if err := s.checkOrg(ctx, orgID, false); err != nil {
		return nil, err
	}
	if req.GetKeyId() == "" {
		return nil, apierrors.Newf(apierrors.CodeAPIKeyInvalid, "auth: key_id is required")
	}

	row, access, err := s.requireKeyManage(ctx, orgID, req.GetKeyId())
	if err != nil {
		return nil, err
	}
	repo, err := s.repository()
	if err != nil {
		return nil, err
	}
	lookupHash, err := repo.DeleteByIDAndOrganization(ctx, orgID, row.ID)
	if err != nil {
		return nil, err
	}

	// Drop the positive-cache entry so the key stops verifying immediately
	// rather than after the cache TTL. A cache failure only degrades that
	// bound and must not fail the delete.
	if cache, cacheErr := s.verdictCacheFor(); cacheErr == nil {
		if delErr := cache.Delete(ctx, lookupHash); delErr != nil {
			logger.S().Warnw("auth: delete api key cache entry failed",
				"key_id", req.GetKeyId(), "err", delErr)
		}
	} else {
		logger.S().Warnw("auth: verdict cache unavailable during delete", "err", cacheErr)
	}

	s.recordAudit(ctx, &audit.AuditEvent{
		OrganizationID: orgID,
		ActorUserID:    actorIDFor(access),
		ActorType:      actorTypeFor(access),
		Action:         "api_key.delete",
		ResourceType:   "api_key",
		ResourceID:     req.GetKeyId(),
		Result:         "success",
	})

	return &authv1.DeleteAPIKeyResponse{Response: okResponse()}, nil
}

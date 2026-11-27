// Package image implements the inference engine image registry service:
// registering engine images, the compatibility catalog and warmup
// (pre-pull) tasks.
package image

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"gorm.io/datatypes"
	"gorm.io/gorm"

	commonv1 "github.com/go-taas/go-taas/proto/taas/common/v1"
	imagev1 "github.com/go-taas/go-taas/proto/taas/image/v1"

	"github.com/go-taas/go-taas/pkg/authctx"
	"github.com/go-taas/go-taas/pkg/config"
	"github.com/go-taas/go-taas/pkg/errors"
	"github.com/go-taas/go-taas/pkg/logger"
	"github.com/go-taas/go-taas/pkg/mq"
	"github.com/go-taas/go-taas/pkg/registry"
	"github.com/go-taas/go-taas/pkg/server"
	"github.com/go-taas/go-taas/services/audit"
	"github.com/go-taas/go-taas/services/model"
)

// ServiceName is the unique name of this service.
const ServiceName = "image"

// DeleteGuard blocks the deletion of an image. It returns a non-nil
// error (10206 CodeImageInUse with a detail naming the blocking
// services) when the image is still referenced.
type DeleteGuard func(ctx context.Context, imageID string) error

// InUseProvider lists the non-terminated inference services referencing
// an image (service_id, name, state). It is injected at wiring time so
// the image module stays free of an infer dependency.
type InUseProvider func(ctx context.Context, imageID string) ([]*imagev1.InUseService, error)

// SessionOrgResolver resolves the session's active organization
// (feature #19, AD7). It is implemented by the auth module and injected
// at wiring time. Nil until wired: the transitional X-Organization-Id
// header is used.
type SessionOrgResolver interface {
	// SessionActiveOrg returns the session's active organization, or
	// ("", nil) when no session is present (transitional access).
	SessionActiveOrg(ctx context.Context) (string, error)
}

// PlatformAdminGuard answers whether the caller is a platform
// administrator. The image catalog is a platform-owned asset, so its
// mutations answer to the platform, never to an organization
// administrator. It is implemented by tenancy.Service.
type PlatformAdminGuard interface {
	RequirePlatformAdmin(ctx context.Context) error
}

// organizationMetadataKey is the gRPC metadata key carrying the
// transitional caller organization (set by the gateway from the
// X-Organization-Id header).
const organizationMetadataKey = "x-organization-id"

// resolveOrganizationID reads the transitional caller organization from
// the x-organization-id gRPC metadata. Missing or empty values are
// unauthorized.
func resolveOrganizationID(ctx context.Context) (string, error) {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return "", errors.New(errors.CodeUnauthorized)
	}
	values := md.Get(organizationMetadataKey)
	if len(values) == 0 || strings.TrimSpace(values[0]) == "" {
		return "", errors.New(errors.CodeUnauthorized)
	}
	return strings.TrimSpace(values[0]), nil
}

// Service implements the image registry gRPC service.
type Service struct {
	imagev1.UnimplementedImageServiceServer

	components server.Components

	// repo and tasks are the injection points used by tests and FVT;
	// production resolves them lazily from the shared components.
	repo  *Repository
	tasks *WarmupTaskRepository

	// importTasks is the asynchronous image import task repository.
	// Production resolves it lazily from the shared components; tests
	// and FVT inject it directly.
	importTasks *ImportTaskRepository

	// uploadTasks is the archive upload history repository. Production
	// resolves it lazily from the shared components; tests and FVT inject
	// it directly.
	uploadTasks *UploadTaskRepository

	// compatRepo is the compatibility matrix repository (feature #19).
	// Production resolves it lazily from the shared components; tests
	// and FVT inject it directly.
	compatRepo *CompatibilityRepository

	// cardTypesProvider returns the live card-type set from the
	// accelerator inventory (feature #19, AD11). Nil until wired: the
	// card-type axis is empty.
	cardTypesProvider CardTypesProvider

	// compatLazyDefault is the configured lazy-seed default status
	// (feature #19, AD3). Empty falls back to experimental.
	compatLazyDefault string

	// modelRepo is the model repository used by the user-realm masked
	// projection (feature #19, AD7). Production resolves it lazily.
	modelRepo *model.Repository

	// sessionOrgResolver resolves the session's active organization for
	// the user-realm masked projection (feature #19, AD7). Nil until
	// wired: the transitional X-Organization-Id header is used.
	sessionOrgResolver SessionOrgResolver

	// publisher is the optional direct MQ client injection point used
	// by FVT; production resolves the client from the components.
	publisher mq.Client

	deleteGuard DeleteGuard
	inUse       InUseProvider

	// importer copies an engine image from a source registry into the
	// internal Harbor project (feature: import image). Nil until wired:
	// the import RPC fails closed.
	importer Importer

	// deleter removes registry artifacts; set when the internal Harbor is
	// configured. Deletion runs in a background worker so the HTTP delete can
	// answer before the registry round-trip finishes.
	deleter Deleter

	// nodeMatcher validates a warmup node selector against the live node
	// set so a selector that matches nothing fails fast with the labels
	// the cluster actually carries. Nil until wired: no pre-check.
	nodeMatcher NodeMatcher

	// auditRecorder is the best-effort audit recorder (feature #15, AD3).
	// Nil until wired: no audit events are produced.
	auditRecorder AuditRecorder
	// platformAdminGuard gates the image catalog mutations on the platform
	// administrator role: the catalog belongs to the platform. Nil until
	// wired, which leaves the mutations ungated for unit tests.
	platformAdminGuard PlatformAdminGuard
}

// NodeMatcher validates an image-warmup node selector against the live
// node set. It is implemented in the server wiring layer (which owns the
// cluster's Kubernetes client) and injected here.
type NodeMatcher interface {
	// MatchNodes returns how many nodes match the selector and, when the
	// selector matches nothing, the accelerator label pairs the cluster
	// carries ("key=value").
	MatchNodes(ctx context.Context, selector map[string]string) (int, []string, error)
}

// SetNodeMatcher injects the warmup selector validator.
func (s *Service) SetNodeMatcher(m NodeMatcher) { s.nodeMatcher = m }

// Importer copies a container image from a source reference to a
// destination reference. It is implemented by the registry package and
// injected at wiring time, keeping the image module free of a registry
// dependency.
type Importer interface {
	// Import copies the image at srcRef to dstRef, authenticating with
	// the given credentials.
	Import(ctx context.Context, srcRef string, srcCreds *registry.Credentials, dstRef string, dstCreds *registry.Credentials) error
}

// Deleter removes one image reference from the registry that holds it. It
// is implemented by the registry package (skopeo delete) and injected at
// wiring time so the image module never shells out itself.
type Deleter interface {
	// Delete removes the manifest the reference points at. The reference
	// is "host/project/name:tag"; creds are the registry account.
	Delete(ctx context.Context, ref string, creds *registry.Credentials) error
}

// AuditRecorder is the best-effort, non-fatal audit recorder seam
// (feature #15, AD3). It is implemented by the audit module and injected
// at wiring time.
type AuditRecorder interface {
	// Record writes one audit event best-effort; it never returns an
	// error.
	Record(ctx context.Context, ev *audit.AuditEvent)
}

// New constructs the image registry service. The repositories are
// wired lazily on first use from the shared components (the database
// component is initialized by server Init, which runs after service
// construction).
func New(components server.Components) *Service {
	return &Service{components: components}
}

// SetAuditRecorder injects the best-effort audit recorder (feature #15,
// AD3). Production wires the audit module; unit tests may inject a fake.
func (s *Service) SetAuditRecorder(r AuditRecorder) { s.auditRecorder = r }

// recordAudit writes one audit event best-effort (feature #15, AD3). A
// recorder failure is logged and never fails or rolls back the mutation.
func (s *Service) recordAudit(ctx context.Context, ev *audit.AuditEvent) {
	if s.auditRecorder == nil {
		return
	}
	s.auditRecorder.Record(ctx, ev)
}

// NewWithRepositories constructs an image service bound directly to
// repositories. It is the injection point used by tests and by any
// embedding that bypasses the shared components.
func NewWithRepositories(repo *Repository, tasks *WarmupTaskRepository) *Service {
	return &Service{repo: repo, tasks: tasks}
}

// SetPlatformAdminGuard injects the platform-administrator gate. When
// it is wired (production and FVT) the catalog mutations answer to the
// platform alone.
func (s *Service) SetPlatformAdminGuard(g PlatformAdminGuard) { s.platformAdminGuard = g }

// CheckDeleteGuard re-runs the injected reference guard. The deletion worker
// calls it right before it removes an artifact, so a service created after
// the delete request cannot lose the image it references.
func (s *Service) CheckDeleteGuard(ctx context.Context, imageID string) error {
	if s.deleteGuard == nil {
		return nil
	}
	return s.deleteGuard(ctx, imageID)
}

// SetDeleteGuard installs the delete-image reference guard (D7). It
// must be called before the service starts serving.
func (s *Service) SetDeleteGuard(guard DeleteGuard) {
	s.deleteGuard = guard
}

// SetInUseProvider installs the in-use services provider (GetImage and
// the list in_use_count). It must be called before serving.
func (s *Service) SetInUseProvider(provider InUseProvider) {
	s.inUse = provider
}

// SetImporter installs the image importer used by the import RPC. It
// must be called before serving.
func (s *Service) SetImporter(imp Importer) {
	s.importer = imp
}

// Importer returns the configured image importer, or nil when none is
// wired. It lets the server wiring decide whether to start the import
// worker.
func (s *Service) Importer() Importer { return s.importer }

// SetDeleter injects the registry deleter used by the asynchronous image
// deletion. Nil leaves the platform unable to remove registry artifacts, so
// DeleteImage falls back to removing only the catalog row.
func (s *Service) SetDeleter(d Deleter) { s.deleter = d }

// Deleter returns the injected registry deleter (nil when unconfigured).
func (s *Service) Deleter() Deleter { return s.deleter }

// SetCardTypesProvider installs the live card-type provider from the
// accelerator inventory (feature #19, AD11). It must be called before
// serving.
func (s *Service) SetCardTypesProvider(p CardTypesProvider) {
	s.cardTypesProvider = p
}

// SetCompatibilityLazyDefault sets the lazy-seed default status
// (feature #19, AD3). Empty falls back to experimental.
func (s *Service) SetCompatibilityLazyDefault(v string) {
	s.compatLazyDefault = v
}

// SetModelRepository injects the model repository used by the user-realm
// masked projection (feature #19, AD7). Production resolves it lazily
// from the shared components; tests and FVT inject it directly.
func (s *Service) SetModelRepository(r *model.Repository) {
	s.modelRepo = r
}

// SetSessionOrgResolver injects the session-organization resolver used
// by the user-realm masked projection (feature #19, AD7). Production
// wires the auth service; unit tests may inject a fake.
func (s *Service) SetSessionOrgResolver(r SessionOrgResolver) {
	s.sessionOrgResolver = r
}

// compatibilityRepository lazily wires and returns the compatibility
// matrix repository.
func (s *Service) compatibilityRepository() (*CompatibilityRepository, error) {
	if s.compatRepo != nil {
		return s.compatRepo, nil
	}
	db, err := s.gormDB()
	if err != nil {
		return nil, err
	}
	s.compatRepo = NewCompatibilityRepository(db)
	return s.compatRepo, nil
}

// modelRepository lazily wires and returns the model repository.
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

// resolveOrg returns the organization context for the user-realm masked
// projection (feature #19, AD7): the session's active org when a session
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

// NewForFVT constructs an image service bound to a caller-provided GORM
// database and MQ client. It exists so full-verification tests can
// wire the real service stack against a disposable database and bus.
func NewForFVT(db *gorm.DB, publisher mq.Client) *Service {
	svc := &Service{
		repo:        NewRepository(db),
		tasks:       NewWarmupTaskRepository(db),
		importTasks: NewImportTaskRepository(db),
		uploadTasks: NewUploadTaskRepository(db),
		compatRepo:  NewCompatibilityRepository(db),
		modelRepo:   model.NewRepository(db),
		publisher:   publisher,
	}
	wireRegistry(db)
	return svc
}

// WarmupTasksForNodeProvider returns warmup tasks that targeted a node
// (feature #18, Section 5.3). It is the narrow cross-module read seam
// the accelerator service consumes.
type WarmupTasksForNodeProvider interface {
	ListWarmupTasksForNode(ctx context.Context, nodeID string, limit int) ([]*WarmupTask, error)
}

// NewWarmupTasksForNodeProvider builds a WarmupTasksForNodeProvider over
// the shared database. It mirrors the infer.NewDeleteImageGuard narrow-
// interface constructor pattern.
func NewWarmupTasksForNodeProvider(db *gorm.DB) WarmupTasksForNodeProvider {
	return NewWarmupTaskRepository(db)
}

// MigrateSchemaForFVT applies the image schema (images, warmup_tasks,
// compatibility_cells, image_import_tasks) onto a caller-provided
// database for full-verification tests.
func MigrateSchemaForFVT(db *gorm.DB) error {
	if err := db.AutoMigrate(&Image{}, &WarmupTask{}, &CompatibilityCell{}, &ImportTask{}, &UploadTask{}); err != nil {
		return err
	}
	return db.Exec(oneActivePartialIndex).Error
}

// AttachToServer implements server.Service.
func (s *Service) AttachToServer(grpcServer *grpc.Server) {
	imagev1.RegisterImageServiceServer(grpcServer, s)
}

// ServiceName implements server.Service.
func (s *Service) ServiceName() string { return ServiceName }

// GetServiceHandlerRegisterFn implements server.ServiceWithGateway.
func (s *Service) GetServiceHandlerRegisterFn() server.ServiceHandlerRegisterFn {
	return imagev1.RegisterImageServiceHandler
}

// Migrate implements server.Migrator: it creates/updates the images and
// warmup_tasks tables via GORM AutoMigrate, creates the one-active-task
// partial unique index, and runs the first-boot seed from the
// image.registry config (D2: insert-only, never re-runs on a non-empty
// table).
func (s *Service) Migrate(ctx context.Context) error {
	db, err := s.gormDB()
	if err != nil {
		return err
	}
	if err := db.WithContext(ctx).AutoMigrate(&Image{}, &WarmupTask{}, &CompatibilityCell{}, &ImportTask{}, &UploadTask{}); err != nil {
		return err
	}
	if err := db.WithContext(ctx).Exec(oneActivePartialIndex).Error; err != nil {
		return err
	}
	// Warmup tasks are driven by the controller; a task left pending or
	// running by a previous process can never finish, and its active
	// state would block every new warmup for the same image.
	if n, err := NewWarmupTaskRepository(db).
		RecoverInterruptedTasks(ctx, "interrupted by a platform restart"); err != nil {
		return err
	} else if n > 0 {
		logger.S().Infow("image: recovered interrupted warmup tasks", "count", n)
	}

	// First-boot seed: an empty table gets the config entries as rows
	// preserving their imageId values; a non-empty table is never
	// re-seeded (deletions stick, edits win).
	repo, err := s.repository()
	if err != nil {
		return err
	}
	count, err := repo.CountAll(ctx)
	if err != nil {
		return err
	}
	if count > 0 {
		logger.S().Infow("image: table non-empty, skipping first-boot seed", "rows", count)
	} else {
		cfg := config.GetConfig()
		if cfg != nil && len(cfg.Image.Registry) > 0 {
			if err := repo.SeedFromConfig(ctx, cfg.Image.Registry); err != nil {
				return fmt.Errorf("image: first-boot seed failed: %w", err)
			}
			logger.S().Infow("image: first-boot seed complete", "seeded", len(cfg.Image.Registry))
		}
	}

	// Feature #19: the compatibility matrix first-boot seed (AD3). It
	// runs when the compatibility_cells table is empty and the
	// compatibility.seedOnBoot config is enabled.
	return s.seedCompatibility(ctx)
}

// seedCompatibility runs the compatibility matrix first-boot seed when
// the table is empty and seedOnBoot is enabled (feature #19, AD3).
func (s *Service) seedCompatibility(ctx context.Context) error {
	cfg := config.GetConfig()
	if cfg != nil && !cfg.Image.Compatibility.SeedOnBoot {
		return nil
	}
	repo, err := s.compatibilityRepository()
	if err != nil {
		return err
	}
	cardTypes, err := s.cardTypes()
	if err != nil {
		return err
	}
	seeded, err := repo.SeedIfEmpty(ctx, cardTypes, s.lazySeedDefault())
	if err != nil {
		return fmt.Errorf("image: compatibility first-boot seed failed: %w", err)
	}
	if seeded > 0 {
		logger.S().Infow("image: compatibility matrix first-boot seed complete", "seeded", seeded)
	}
	return nil
}

// gormDB resolves the *gorm.DB from the wired repositories or the
// shared components.
func (s *Service) gormDB() (*gorm.DB, error) {
	if s.repo != nil {
		return s.repo.db.DB(context.Background()), nil
	}
	if s.components == nil || s.components.DB() == nil {
		return nil, errors.Newf(errors.CodeInternal, "image: database component unavailable")
	}
	raw := s.components.DB().GormDB()
	db, ok := raw.(*gorm.DB)
	if !ok {
		return nil, errors.Newf(errors.CodeInternal, "image: unexpected database handle type %T", raw)
	}
	return db, nil
}

// repository lazily wires and returns the image repository. The first
// resolution also binds the package-level Lookup/List helpers to the
// database (D1: the infer module consumes them unchanged).
func (s *Service) repository() (*Repository, error) {
	if s.repo != nil {
		return s.repo, nil
	}
	db, err := s.gormDB()
	if err != nil {
		return nil, err
	}
	s.repo = NewRepository(db)
	wireRegistry(db)
	return s.repo, nil
}

// taskRepository lazily wires and returns the warmup task repository.
func (s *Service) taskRepository() (*WarmupTaskRepository, error) {
	if s.tasks != nil {
		return s.tasks, nil
	}
	db, err := s.gormDB()
	if err != nil {
		return nil, err
	}
	s.tasks = NewWarmupTaskRepository(db)
	return s.tasks, nil
}

// importTaskRepository lazily wires and returns the image import task
// repository.
func (s *Service) importTaskRepository() (*ImportTaskRepository, error) {
	if s.importTasks != nil {
		return s.importTasks, nil
	}
	db, err := s.gormDB()
	if err != nil {
		return nil, err
	}
	s.importTasks = NewImportTaskRepository(db)
	return s.importTasks, nil
}

// mqClient resolves the mq.Client from the direct injection point or
// the shared components.
func (s *Service) mqClient() (mq.Client, error) {
	if s.publisher != nil {
		return s.publisher, nil
	}
	if s.components == nil || s.components.MQ() == nil {
		return nil, errors.Newf(errors.CodeInternal, "image: mq component unavailable")
	}
	client, ok := s.components.MQ().Client().(mq.Client)
	if !ok {
		return nil, errors.Newf(errors.CodeInternal, "image: unexpected mq handle type %T", s.components.MQ().Client())
	}
	return client, nil
}

// Field length and syntax limits (architecture Section 4.3).
const (
	maxNameLen        = 255
	maxTagLen         = 128
	maxEngineLen      = 64
	maxDescriptionLen = 1024
	// maxSourcePasswordLen bounds the source registry password a private pull
	// may carry. It matches the source_password column: a longer secret cannot
	// be stored, so it is rejected here as invalid input instead of failing in
	// the database with an opaque 500.
	maxSourcePasswordLen = 2048
	// maxSourceUsernameLen and maxSourceReferenceLen match their columns for
	// the same reason: a value the row cannot hold is a bad request.
	maxSourceUsernameLen  = 255
	maxSourceReferenceLen = 512
)

// namePattern accepts a lowercase repository reference without tag:
// registry host and path segments, no colon, no whitespace.
var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]*[a-z0-9]$|^[a-z0-9]$`)

// tagPattern accepts a non-empty tag without whitespace.
var tagPattern = regexp.MustCompile(`^[^\s]+$`)

// digestPattern accepts sha256 followed by a colon and 64 hex chars.
var digestPattern = regexp.MustCompile(`^sha256:[a-fA-F0-9]{64}$`)

// requirePlatformAdmin enforces the platform-administrator gate on the
// catalog mutations. Nil until wired: a unit test that exercises the
// catalog directly is not an operator.
func (s *Service) requirePlatformAdmin(ctx context.Context) error {
	if s.platformAdminGuard == nil {
		return nil
	}
	return s.platformAdminGuard.RequirePlatformAdmin(ctx)
}

// RegisterImage registers an inference engine image (architecture
// Section 4.3 validation matrix; the first failure returns immediately
// and nothing is written).
func (s *Service) RegisterImage(ctx context.Context, req *imagev1.RegisterImageRequest) (*imagev1.RegisterImageResponse, error) {
	if err := s.requirePlatformAdmin(ctx); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(req.GetName())
	tag := strings.TrimSpace(req.GetTag())
	digest := strings.TrimSpace(req.GetDigest())
	accelerator := strings.ToLower(strings.TrimSpace(req.GetAccelerator()))
	engine := strings.TrimSpace(req.GetEngine())
	description := strings.TrimSpace(req.GetDescription())

	if len(name) < 1 || len(name) > maxNameLen || strings.Contains(name, ":") || !namePattern.MatchString(name) {
		return nil, errors.Newf(errors.CodeImageReferenceInvalid, "image: name must be a lowercase reference without tag, 1-%d characters", maxNameLen)
	}
	if len(tag) < 1 || len(tag) > maxTagLen || !tagPattern.MatchString(tag) {
		return nil, errors.Newf(errors.CodeImageReferenceInvalid, "image: tag must be 1-%d characters without whitespace", maxTagLen)
	}
	if digest != "" && !digestPattern.MatchString(digest) {
		return nil, errors.New(errors.CodeImageDigestInvalid)
	}
	if !IsValidImageAccelerator(accelerator) {
		return nil, errors.New(errors.CodeImageIncompatible)
	}
	if accelerator == "" {
		// An image that names no vendor is a CPU-only image.
		accelerator = AcceleratorCPU
	}
	if len(engine) < 1 || len(engine) > maxEngineLen {
		return nil, errors.Newf(errors.CodeImageReferenceInvalid, "image: engine must be 1-%d characters", maxEngineLen)
	}
	if len(description) > maxDescriptionLen {
		return nil, errors.Newf(errors.CodeImageReferenceInvalid, "image: description must be at most %d characters", maxDescriptionLen)
	}

	repo, err := s.repository()
	if err != nil {
		return nil, err
	}
	if _, err := repo.FindByTriple(ctx, name, tag, accelerator); err == nil {
		return nil, errors.New(errors.CodeImageExists)
	}

	img := &Image{
		ID:          uuid.NewString(),
		Name:        name,
		Tag:         tag,
		Digest:      digest,
		Accelerator: accelerator,
		Engine:      engine,
		Description: description,
	}
	if err := repo.CreateImage(ctx, img); err != nil {
		return nil, err
	}
	// Feature #15: record the successful registration best-effort.
	s.recordAudit(ctx, &audit.AuditEvent{
		OrganizationID: "",
		ActorUserID:    "admin",
		ActorType:      "user",
		Action:         "image.register",
		ResourceType:   "image",
		ResourceID:     img.ID,
		Result:         "success",
	})
	return &imagev1.RegisterImageResponse{Response: okResponse(), ImageId: img.ID}, nil
}

// ImportImage enqueues an asynchronous import of an engine image from a
// source registry into the internal Harbor project. It validates the
// request, writes a pending ImportTask row and returns immediately with
// the task id; the ImportWorker copies the image and registers the
// catalog row in the background. The console polls ListImportTasks /
// GetImportTask for progress. All imported images land in the configured
// Harbor project (default "taas"). The import fails closed when the
// Harbor registry or the importer is not configured.
func (s *Service) ImportImage(ctx context.Context, req *imagev1.ImportImageRequest) (*imagev1.ImportImageResponse, error) {
	if err := s.requirePlatformAdmin(ctx); err != nil {
		return nil, err
	}
	sourceRef := strings.TrimSpace(req.GetSourceReference())
	accelerator := strings.ToLower(strings.TrimSpace(req.GetAccelerator()))
	engine := strings.TrimSpace(req.GetEngine())
	description := strings.TrimSpace(req.GetDescription())
	srcUser := strings.TrimSpace(req.GetSourceUsername())
	srcPass := req.GetSourcePassword()

	if sourceRef == "" {
		return nil, errors.Newf(errors.CodeImageReferenceInvalid, "image: source_reference is required")
	}
	if !IsValidImageAccelerator(accelerator) {
		return nil, errors.New(errors.CodeImageIncompatible)
	}
	if accelerator == "" {
		accelerator = AcceleratorCPU
	}
	if len(engine) < 1 || len(engine) > maxEngineLen {
		return nil, errors.Newf(errors.CodeImageReferenceInvalid, "image: engine must be 1-%d characters", maxEngineLen)
	}
	if len(description) > maxDescriptionLen {
		return nil, errors.Newf(errors.CodeImageReferenceInvalid, "image: description must be at most %d characters", maxDescriptionLen)
	}
	if len(sourceRef) > maxSourceReferenceLen {
		return nil, errors.Newf(errors.CodeImageReferenceInvalid,
			"image: source_reference must be at most %d characters", maxSourceReferenceLen)
	}
	if len(srcUser) > maxSourceUsernameLen {
		return nil, errors.Newf(errors.CodeImageReferenceInvalid,
			"image: source_username must be at most %d characters", maxSourceUsernameLen)
	}
	if len(srcPass) > maxSourcePasswordLen {
		return nil, errors.Newf(errors.CodeImageReferenceInvalid,
			"image: source_password must be at most %d characters", maxSourcePasswordLen)
	}

	cfg := config.GetConfig()
	if cfg == nil || cfg.Image.Harbor.URL == "" {
		return nil, errors.Newf(errors.CodeImageReferenceInvalid, "image: internal Harbor registry is not configured")
	}
	if s.importer == nil {
		return nil, errors.Newf(errors.CodeImageReferenceInvalid, "image: image import is not configured")
	}

	// Derive the destination reference: only the image name and tag are
	// preserved. The source registry host and its namespace tree are
	// dropped, so "docker.io/library/a/b/hello:1.0.0" becomes
	// "<harbor>/<project>/hello:1.0.0" - one flat project, no mirrored
	// namespaces to keep in sync.
	destRef, name, tag, err := deriveImportTarget(cfg.Image.Harbor, sourceRef)
	if err != nil {
		return nil, err
	}

	repoHandle, err := s.repository()
	if err != nil {
		return nil, err
	}
	if _, err := repoHandle.FindByTriple(ctx, name, tag, accelerator); err == nil {
		return nil, errors.New(errors.CodeImageExists)
	}

	taskRepo, err := s.importTaskRepository()
	if err != nil {
		return nil, err
	}
	// Reject an import already in flight to the same destination: the
	// catalog row does not exist yet, so the images-table check above
	// cannot see it.
	active, err := taskRepo.HasActiveByDestination(ctx, destRef)
	if err != nil {
		return nil, err
	}
	if active {
		return nil, errors.New(errors.CodeImageExists)
	}
	task := &ImportTask{
		ID:                 uuid.NewString(),
		SourceReference:    sourceRef,
		DestinationReference: destRef,
		Accelerator:        accelerator,
		Engine:             engine,
		Description:        description,
		SourceUsername:     srcUser,
		SourcePassword:     srcPass,
		State:              ImportStatePending,
	}
	if err := taskRepo.Create(ctx, task); err != nil {
		return nil, err
	}
	return &imagev1.ImportImageResponse{
		Response:  okResponse(),
		TaskId:    task.ID,
		Reference: destRef,
	}, nil
}

// deriveImportTarget computes the destination Harbor reference, the
// catalog name and the tag from a source reference and the Harbor
// config. It is shared by the import RPC and the import worker.
func deriveImportTarget(harbor config.HarborConfig, sourceRef string) (destRef, name, tag string, err error) {
	_, repo, tag, err := registry.ParseReference(sourceRef)
	if err != nil {
		return "", "", "", errors.Newf(errors.CodeImageReferenceInvalid, "image: %v", err)
	}
	leaf := registry.LastRepoName(repo)
	if leaf == "" {
		return "", "", "", errors.Newf(errors.CodeImageReferenceInvalid, "image: %q has no image name", sourceRef)
	}
	localRepo := harbor.Project + "/" + leaf
	destRef = registry.JoinReference(harbor.URL, localRepo, tag)
	// The catalog name is the Harbor reference (host/project/name) so the
	// deployed pods pull from the internal registry.
	name = harbor.URL + "/" + localRepo
	return destRef, name, tag, nil
}

// ListImportTasks returns one page of image import tasks, newest first.
func (s *Service) ListImportTasks(ctx context.Context, req *imagev1.ListImportTasksRequest) (*imagev1.ListImportTasksResponse, error) {
	if err := s.requirePlatformAdmin(ctx); err != nil {
		return nil, err
	}
	taskRepo, err := s.importTaskRepository()
	if err != nil {
		return nil, err
	}
	offset, limit := normalizePage(req.GetPage())
	rows, total, err := taskRepo.List(ctx, offset, limit)
	if err != nil {
		return nil, err
	}
	tasks := make([]*imagev1.ImportTaskSummary, 0, len(rows))
	for _, row := range rows {
		tasks = append(tasks, importTaskProjection(row))
	}
	return &imagev1.ListImportTasksResponse{
		Response: okResponse(),
		Tasks:    tasks,
		PageMeta: &commonv1.PageMeta{Total: total, Offset: int64(offset), Limit: clampToInt32(limit)},
	}, nil
}

// GetImportTask returns one image import task.
func (s *Service) GetImportTask(ctx context.Context, req *imagev1.GetImportTaskRequest) (*imagev1.GetImportTaskResponse, error) {
	if err := s.requirePlatformAdmin(ctx); err != nil {
		return nil, err
	}
	taskRepo, err := s.importTaskRepository()
	if err != nil {
		return nil, err
	}
	row, err := taskRepo.FindByID(ctx, strings.TrimSpace(req.GetTaskId()))
	if err != nil {
		return nil, err
	}
	return &imagev1.GetImportTaskResponse{
		Response: okResponse(),
		Task:     importTaskProjection(row),
	}, nil
}

// importTaskProjection maps an import task row to its API projection.
func importTaskProjection(task *ImportTask) *imagev1.ImportTaskSummary {
	return &imagev1.ImportTaskSummary{
		TaskId:               task.ID,
		SourceReference:      task.SourceReference,
		DestinationReference: task.DestinationReference,
		Accelerator:          task.Accelerator,
		Engine:               task.Engine,
		Description:          task.Description,
		State:                task.State,
		FailureReason:        task.FailureReason,
		ImageId:              task.ImageID,
		CreatedAt:            task.CreatedAt.Unix(),
		UpdatedAt:            task.UpdatedAt.Unix(),
	}
}

// GetImageRegistryConfig reports the internal Harbor registry the import flow
// pushes to. The console renders the real host and project instead of
// assuming one, so an operator can see where an imported image will land
// before starting the transfer. Unconfigured installs report
// configured=false and the console disables the import action.
func (s *Service) GetImageRegistryConfig(_ context.Context, _ *imagev1.GetImageRegistryConfigRequest) (*imagev1.GetImageRegistryConfigResponse, error) {
	cfg := config.GetConfig()
	if cfg == nil || cfg.Image.Harbor.URL == "" {
		return &imagev1.GetImageRegistryConfigResponse{Response: okResponse()}, nil
	}
	project := cfg.Image.Harbor.Project
	return &imagev1.GetImageRegistryConfigResponse{
		Response:   okResponse(),
		Configured: true,
		Hostname:   cfg.Image.Harbor.URL,
		Project:    project,
		// The example is the shape every import produces: the source
		// registry's namespace tree is flattened away.
		ExampleReference: cfg.Image.Harbor.URL + "/" + project + "/<image>:<tag>",
	}, nil
}

// ListImages returns registered images, optionally filtered by the
// accelerator and engine they support.
func (s *Service) ListImages(ctx context.Context, req *imagev1.ListImagesRequest) (*imagev1.ListImagesResponse, error) {
	offset, limit := normalizePage(req.GetPage())
	repo, err := s.repository()
	if err != nil {
		return nil, err
	}
	rows, total, err := repo.ListImages(ctx, req.GetAccelerator(), req.GetEngine(), offset, limit)
	if err != nil {
		return nil, err
	}

	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	inUseCounts, err := s.inUseCounts(ctx, ids)
	if err != nil {
		return nil, err
	}
	tasksRepo, err := s.taskRepository()
	if err != nil {
		return nil, err
	}
	latest, err := tasksRepo.LatestByImageIDs(ctx, ids)
	if err != nil {
		return nil, err
	}

	images := make([]*imagev1.ImageSummary, 0, len(rows))
	for _, row := range rows {
		summary := rowToSummary(row)
		summary.InUseCount = inUseCounts[row.ID]
		if task, ok := latest[row.ID]; ok {
			summary.LastWarmupState = task.State
			summary.LastWarmupAt = task.UpdatedAt.Unix()
		}
		images = append(images, summary)
	}
	return &imagev1.ListImagesResponse{
		Response: okResponse(),
		Images:   images,
		//nolint:gosec // G115: limit is capped at 100 by normalizePage.
		PageMeta: &commonv1.PageMeta{Total: total, Offset: int64(offset), Limit: int32(limit)},
	}, nil
}

// GetImage returns one image with the non-terminated inference services
// referencing it.
func (s *Service) GetImage(ctx context.Context, req *imagev1.GetImageRequest) (*imagev1.GetImageResponse, error) {
	repo, err := s.repository()
	if err != nil {
		return nil, err
	}
	row, err := repo.FindByID(ctx, req.GetImageId())
	if err != nil {
		return nil, err
	}

	summary := rowToSummary(row)
	inUse := []*imagev1.InUseService{}
	if s.inUse != nil {
		inUse, err = s.inUse(ctx, row.ID)
		if err != nil {
			return nil, err
		}
	}
	summary.InUseCount = int64(len(inUse))

	tasksRepo, err := s.taskRepository()
	if err != nil {
		return nil, err
	}
	latest, err := tasksRepo.LatestByImageIDs(ctx, []string{row.ID})
	if err != nil {
		return nil, err
	}
	if task, ok := latest[row.ID]; ok {
		summary.LastWarmupState = task.State
		summary.LastWarmupAt = task.UpdatedAt.Unix()
	}

	return &imagev1.GetImageResponse{
		Response:      okResponse(),
		Image:         summary,
		InUseServices: inUse,
	}, nil
}

// UpdateImage edits the description only (D6): the request carries no
// identity or compatibility fields, making immutability structural.
func (s *Service) UpdateImage(ctx context.Context, req *imagev1.UpdateImageRequest) (*imagev1.UpdateImageResponse, error) {
	if err := s.requirePlatformAdmin(ctx); err != nil {
		return nil, err
	}
	description := strings.TrimSpace(req.GetDescription())
	if len(description) > maxDescriptionLen {
		return nil, errors.Newf(errors.CodeImageReferenceInvalid, "image: description must be at most %d characters", maxDescriptionLen)
	}
	repo, err := s.repository()
	if err != nil {
		return nil, err
	}
	if _, err := repo.FindByID(ctx, req.GetImageId()); err != nil {
		return nil, err
	}
	if err := repo.UpdateDescription(ctx, req.GetImageId(), description); err != nil {
		return nil, err
	}
	return &imagev1.UpdateImageResponse{Response: okResponse()}, nil
}

// DeleteImage removes a catalog entry, guarded while non-terminated
// inference services reference the image (D7): the guard returns 10206
// naming the blocking services.
func (s *Service) DeleteImage(ctx context.Context, req *imagev1.DeleteImageRequest) (*imagev1.DeleteImageResponse, error) {
	if err := s.requirePlatformAdmin(ctx); err != nil {
		return nil, err
	}
	repo, err := s.repository()
	if err != nil {
		return nil, err
	}
	if _, err := repo.FindByID(ctx, req.GetImageId()); err != nil {
		return nil, err
	}
	if s.deleteGuard != nil {
		if err := s.deleteGuard(ctx, req.GetImageId()); err != nil {
			return nil, err
		}
	}
	img, err := repo.FindByID(ctx, req.GetImageId())
	if err != nil {
		return nil, err
	}
	// An image the platform pushed into its own Harbor must be removed from
	// the registry before the catalog row goes away, otherwise the row
	// disappears while the artifact stays behind. The row turns "deleting"
	// now and the background worker removes the artifact, then the row.
	if s.needsRegistryRemoval(img) {
		if err := repo.MarkDeleting(ctx, img.ID); err != nil {
			return nil, err
		}
		s.recordAudit(ctx, &audit.AuditEvent{
			OrganizationID: "",
			ActorUserID:    "admin",
			ActorType:      "user",
			Action:         "image.delete",
			ResourceType:   "image",
			ResourceID:     img.ID,
			Result:         "accepted",
		})
		return &imagev1.DeleteImageResponse{Response: okResponse()}, nil
	}
	// An external reference (seeded from config) has no artifact inside the
	// platform's Harbor, so dropping the row is the whole deletion.
	if err := repo.Delete(ctx, req.GetImageId()); err != nil {
		return nil, err
	}
	// Feature #15: record the successful deletion best-effort.
	s.recordAudit(ctx, &audit.AuditEvent{
		OrganizationID: "",
		ActorUserID:    "admin",
		ActorType:      "user",
		Action:         "image.delete",
		ResourceType:   "image",
		ResourceID:     req.GetImageId(),
		Result:         "success",
	})
	return &imagev1.DeleteImageResponse{Response: okResponse()}, nil
}

// needsRegistryRemoval reports whether the image's reference points into the
// platform's own Harbor project, i.e. whether the platform owns the artifact
// and must delete it before dropping the row.
func (s *Service) needsRegistryRemoval(img *Image) bool {
	if s.deleter == nil {
		return false
	}
	cfg := config.GetConfig()
	if cfg == nil || strings.TrimSpace(cfg.Image.Harbor.URL) == "" {
		return false
	}
	project := strings.TrimSpace(cfg.Image.Harbor.Project)
	if project == "" {
		project = "taas"
	}
	// Imported and uploaded images are catalogued as
	// "<harbor host>/<project>/<name>" (see deriveImportTarget), so the
	// prefix is what tells an owned artifact from an external reference.
	host := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(cfg.Image.Harbor.URL), "/"), ":443")
	host = strings.TrimPrefix(strings.TrimPrefix(host, "https://"), "http://")
	return strings.HasPrefix(img.Name, host+"/"+project+"/")
}

// HarborCredentials returns the registry account the platform pushes and
// deletes with. Empty when the Harbor is not configured.
func (s *Service) HarborCredentials() *registry.Credentials {
	cfg := config.GetConfig()
	if cfg == nil || strings.TrimSpace(cfg.Image.Harbor.URL) == "" {
		return nil
	}
	return &registry.Credentials{
		Username: cfg.Image.Harbor.Username,
		Password: cfg.Image.Harbor.Password,
	}
}

// TriggerWarmup enqueues a pre-pull task: it writes the task row
// (state=pending), publishes the dispatch event and returns the
// task_id immediately (D8). A second trigger while a task is active
// returns 10205; the partial unique index is the race-free backstop.
func (s *Service) TriggerWarmup(ctx context.Context, req *imagev1.TriggerWarmupRequest) (*imagev1.TriggerWarmupResponse, error) {
	repo, err := s.repository()
	if err != nil {
		return nil, err
	}
	img, err := repo.FindByID(ctx, req.GetImageId())
	if err != nil {
		return nil, err
	}
	tasksRepo, err := s.taskRepository()
	if err != nil {
		return nil, err
	}
	if active, err := tasksRepo.HasActiveByImageID(ctx, img.ID); err != nil {
		return nil, err
	} else if active {
		return nil, errors.Newf(errors.CodeImageWarmupFailed, "image: a warmup task is already active for this image")
	}

	selector := map[string]string{}
	for k, v := range req.GetNodeSelector() {
		selector[k] = v
	}
	// Validate the selector against the live node set: a selector no node
	// carries would fail the task in the controller after the fact, so
	// reject it here with the label keys the cluster actually has.
	if err := s.checkWarmupSelector(ctx, selector); err != nil {
		return nil, err
	}
	selectorJSON, err := json.Marshal(selector)
	if err != nil {
		return nil, err
	}
	task := &WarmupTask{
		ImageID:      img.ID,
		State:        TaskStatePending,
		NodeSelector: datatypes.JSON(selectorJSON),
	}
	if err := tasksRepo.Create(ctx, task); err != nil {
		return nil, err
	}

	client, clientErr := s.mqClient()
	if clientErr == nil {
		evt := buildWarmupTaskEvent(task, img.Name+":"+img.Tag, selector)
		clientErr = publishWarmupTask(ctx, client, evt)
	}
	if clientErr != nil {
		// Compensate: the task row is marked failed with the publish
		// error as the reason, mirroring infer's publish compensation.
		if markErr := tasksRepo.MarkFailed(ctx, task.ID, "publish failed: "+clientErr.Error()); markErr != nil {
			logger.S().Errorw("image: compensating mark-failed after publish failure failed",
				"task_id", task.ID, "err", markErr)
		}
		return nil, errors.Newf(errors.CodeInternal, "image: publish warmup task failed")
	}
	return &imagev1.TriggerWarmupResponse{Response: okResponse(), TaskId: task.ID}, nil
}

// checkWarmupSelector rejects a warmup node selector that matches no
// node, reporting the accelerator labels the cluster actually carries so
// the operator can correct the selector. An empty selector means "every
// node" and is always accepted. A missing matcher, or a matcher error,
// skips the pre-check (the controller still validates).
func (s *Service) checkWarmupSelector(ctx context.Context, selector map[string]string) error {
	if s.nodeMatcher == nil || len(selector) == 0 {
		return nil
	}
	matched, available, err := s.nodeMatcher.MatchNodes(ctx, selector)
	if err != nil {
		return nil
	}
	if matched > 0 {
		return nil
	}
	return errors.Newf(errors.CodeImageIncompatible,
		"image: no node matches the node selector %v; accelerator labels in this cluster: %s",
		selector, strings.Join(available, ", "))
}

// ListWarmupTasks returns the warmup task history of one image, newest
// first.
func (s *Service) ListWarmupTasks(ctx context.Context, req *imagev1.ListWarmupTasksRequest) (*imagev1.ListWarmupTasksResponse, error) {
	repo, err := s.repository()
	if err != nil {
		return nil, err
	}
	if _, err := repo.FindByID(ctx, req.GetImageId()); err != nil {
		return nil, err
	}
	offset, limit := normalizePage(req.GetPage())
	tasksRepo, err := s.taskRepository()
	if err != nil {
		return nil, err
	}
	rows, total, err := tasksRepo.ListByImageID(ctx, req.GetImageId(), offset, limit)
	if err != nil {
		return nil, err
	}
	tasks := make([]*imagev1.WarmupTaskSummary, 0, len(rows))
	for _, row := range rows {
		tasks = append(tasks, taskToSummary(row))
	}
	return &imagev1.ListWarmupTasksResponse{
		Response: okResponse(),
		Tasks:    tasks,
		//nolint:gosec // G115: limit is capped at 100 by normalizePage.
		PageMeta: &commonv1.PageMeta{Total: total, Offset: int64(offset), Limit: int32(limit)},
	}, nil
}

// GetWarmupTask returns one warmup task with per-node results.
func (s *Service) GetWarmupTask(ctx context.Context, req *imagev1.GetWarmupTaskRequest) (*imagev1.GetWarmupTaskResponse, error) {
	tasksRepo, err := s.taskRepository()
	if err != nil {
		return nil, err
	}
	row, err := tasksRepo.FindByID(ctx, req.GetTaskId())
	if err != nil {
		return nil, err
	}
	return &imagev1.GetWarmupTaskResponse{Response: okResponse(), Task: taskToSummary(row)}, nil
}

// inUseCounts counts non-terminated inference services per image id
// through the injected provider. When no provider is wired (unit
// tests), every image reports zero.
func (s *Service) inUseCounts(ctx context.Context, imageIDs []string) (map[string]int64, error) {
	out := map[string]int64{}
	if s.inUse == nil || len(imageIDs) == 0 {
		return out, nil
	}
	for _, id := range imageIDs {
		services, err := s.inUse(ctx, id)
		if err != nil {
			return nil, err
		}
		out[id] = int64(len(services))
	}
	return out, nil
}

// rowToSummary maps a DB row to the API summary.
func rowToSummary(row *Image) *imagev1.ImageSummary {
	return &imagev1.ImageSummary{
		ImageId:     row.ID,
		Name:        row.Name,
		Tag:         row.Tag,
		Digest:      row.Digest,
		Accelerator: row.Accelerator,
		Engine:      row.Engine,
		CreatedAt:   row.CreatedAt.Unix(),
		Description: row.Description,
		State:       row.State,
	}
}

// taskToSummary maps a task row to the API summary.
func taskToSummary(row *WarmupTask) *imagev1.WarmupTaskSummary {
	results := []NodeResult{}
	if len(row.NodeResults) > 0 {
		_ = json.Unmarshal(row.NodeResults, &results)
	}
	nodeResults := make([]*imagev1.NodeResult, 0, len(results))
	for _, r := range results {
		nodeResults = append(nodeResults, &imagev1.NodeResult{Node: r.Node, State: r.State, Message: r.Message})
	}
	failureReason := ""
	if row.FailureReason != nil {
		failureReason = *row.FailureReason
	}
	return &imagev1.WarmupTaskSummary{
		TaskId:        row.ID,
		ImageId:       row.ImageID,
		State:         row.State,
		NodeResults:   nodeResults,
		FailureReason: failureReason,
		CreatedAt:     row.CreatedAt.Unix(),
		UpdatedAt:     row.UpdatedAt.Unix(),
	}
}

// normalizePage applies the pagination defaults: limit 20, cap 100,
// negative offset clamped to 0.
func normalizePage(page *commonv1.PageRequest) (offset, limit int) {
	offset = int(page.GetOffset())
	limit = int(page.GetLimit())
	if offset < 0 {
		offset = 0
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	return offset, limit
}

// okResponse builds the success envelope.
func okResponse() *commonv1.Response {
	return &commonv1.Response{Code: 0, Message: "OK"}
}

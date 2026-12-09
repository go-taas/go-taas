// Command taas-server runs the unified control-plane gRPC server hosting
// all microservices (auth, model, image, infer, metering, billing) behind
// one gRPC endpoint, with the grpc-gateway HTTP frontend and the monitor
// port besides it.
package main

import (
	"context"
	"time"

	goredis "github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"github.com/go-taas/go-taas/pkg/config"
	"github.com/go-taas/go-taas/pkg/k8s"
	"github.com/go-taas/go-taas/pkg/logger"
	"github.com/go-taas/go-taas/pkg/modelhub"
	"github.com/go-taas/go-taas/pkg/mq"
	"github.com/go-taas/go-taas/pkg/registry"
	"github.com/go-taas/go-taas/pkg/server"

	"github.com/go-taas/go-taas/internal/controller"
	"github.com/go-taas/go-taas/services/accelerator"
	"github.com/go-taas/go-taas/services/account"
	"github.com/go-taas/go-taas/services/audit"
	"github.com/go-taas/go-taas/services/auth"
	"github.com/go-taas/go-taas/services/batch"
	"github.com/go-taas/go-taas/services/billing"
	"github.com/go-taas/go-taas/services/cluster"
	"github.com/go-taas/go-taas/services/docs"
	"github.com/go-taas/go-taas/services/evaluation"
	"github.com/go-taas/go-taas/services/fault"
	"github.com/go-taas/go-taas/services/image"
	"github.com/go-taas/go-taas/services/infer"
	"github.com/go-taas/go-taas/services/metering"
	"github.com/go-taas/go-taas/services/model"
	"github.com/go-taas/go-taas/services/notification"
	"github.com/go-taas/go-taas/services/observability"
	"github.com/go-taas/go-taas/services/optimization"
	"github.com/go-taas/go-taas/services/prompt"
	"github.com/go-taas/go-taas/services/provider"
	"github.com/go-taas/go-taas/services/resourcemetrics"
	"github.com/go-taas/go-taas/services/routing"
	"github.com/go-taas/go-taas/services/runtime"
	"github.com/go-taas/go-taas/services/tenancy"
	"github.com/go-taas/go-taas/services/tracing"
	"github.com/go-taas/go-taas/services/vgpu"
	"github.com/go-taas/go-taas/services/webhook"
)

var (
	version   = "dev"
	commit    = "unknown"
	buildTime = "unknown"
)

var _, _, _ = version, commit, buildTime

func main() {
	args := (&config.Arguments{
		ServicePort: 9090,
		MonitorPort: 9092,
		GatewayPort: 9091,
		ConfigPath:  config.DefaultConfigPath(),
	}).Parse()

	config.ParseConfigs(args.ConfigPath)
	cfg := config.GetConfig()
	if err := logger.Init(logger.Config{
		Level:    server.LogLevelFromConfig(cfg.Log.Level),
		Encoding: cfg.Log.Encoding,
	}); err != nil {
		panic(err)
	}

	srv, err := server.NewServer(&server.Options{
		Name:                 "taas-server",
		BindingHost:          args.BindingHost,
		ServicePort:          args.ServicePort,
		MonitorPort:          args.MonitorPort,
		GatewayPort:          args.GatewayPort,
		EnableGateway:        true,
		EnableComponentDB:    !args.NoDatabase,
		EnableComponentRedis: true,
		EnableComponentMQ:    true,
		ConfigPath:           args.ConfigPath,
		EnablePprof:          args.EnablePprof,
		// The data-plane gateway's Wasm plugin calls back into this process
		// to verify keys and report usage (feature #54). Disabled unless
		// configured: a fresh install must not start rejecting inference
		// traffic on upgrade.
		GatewayPlugin: server.GatewayPluginOptions{
			Enabled:    cfg.GatewayPlugin.Enabled,
			Token:      cfg.GatewayPlugin.Token,
			PluginPath: cfg.GatewayPlugin.PluginPath,
		},
	})
	if err != nil {
		logger.S().Fatalw("build server failed", "err", err)
	}

	// The tenancy service is registered first so its Migrate (which
	// creates the organizations/projects tables and seeds the default
	// organization) runs before the consumers' migrates — order is only
	// tidy, not functionally required (feature #6).
	tenancySvc := tenancy.New(srv.Components())
	srv.RegisterService(tenancySvc)
	authSvc := auth.New(srv.Components())
	srv.RegisterService(authSvc)
	// The caller's session roles ride on the request context, so any
	// service can tell a platform administrator - who owns no tenant -
	// from an ordinary caller without a resolver of its own.
	srv.SetSessionRolesResolver(authSvc)
	// One role guard serves every service. It recognises the
	// platform-administrator session role, which lives on the account
	// rather than in an organization roster, so the platform console works
	// with no organization of its own. gormDB is resolved lazily below.
	var roleGuard *tenancy.RoleGuard
	modelSvc := model.New(srv.Components())
	modelSvc.SetStorageConfig(cfg.Storage)
	modelSvc.SetTransferSettings(model.TransferSettings{
		Mode:      cfg.Transfer.Mode,
		Namespace: cfg.Transfer.Namespace,
		Image:     cfg.Transfer.Image,
	})
	modelSvc.SetWarmupSettings(cfg.Warmup.Enabled)
	srv.RegisterService(modelSvc)
	// Feature: model download from a model hub (ModelScope/HuggingFace).
	// The downloader writes into the JuiceFS-mounted weights directory so
	// inference pods read the same weights. Empty weightsDir disables the
	// feature.
	if cfg.Model.WeightsDir != "" || cfg.Storage.Enabled() {
		modelSvc.SetWeightsDir(cfg.Model.WeightsDir)
		modelSvc.SetModelDownloader(modelhub.NewHTTPDownloader(modelhub.Options{}))
		// Feature: chunked, resumable model uploads. The console slices the
		// archive, the session streams each chunk to the staging object
		// store, and a transfer Job unpacks and registers the model.
		srv.SetModelUploadSession(modelSvc)
	}
	// Feature #48: the provider service owns the external-provider
	// registry, the encrypted write-only keys, upstream-model curation, the
	// publish linkage into the model catalog and the connectivity probe. It
	// migrates after model (its publish target) and before infer (which
	// proxies external models through it).
	providerSvc := provider.New(srv.Components())
	srv.RegisterService(providerSvc)
	// Feature #49: the routing service owns the routing groups, their
	// candidates/rules/grants and the decision trail. It migrates after
	// model (its catalog target) and before infer (which resolves virtual
	// models through it).
	routingSvc := routing.New(srv.Components())
	srv.RegisterService(routingSvc)
	// Feature #50: the optimization service owns the cost-optimization
	// rule engine, the recommendation store and the dismiss/restore
	// lifecycle. It reads sibling data read-only and writes only its
	// own tables.
	optimizationSvc := optimization.New(srv.Components())
	srv.RegisterService(optimizationSvc)
	imageSvc := image.New(srv.Components())
	srv.RegisterService(imageSvc)
	// Feature: image import. The importer copies an engine image from a
	// source registry into the internal Harbor project. It is wired
	// whenever the Harbor registry is configured.
	if cfg.Image.Harbor.URL != "" {
		imageSvc.SetImporter(registry.NewSkopeoImporter())
		// The same skopeo bridge removes an image's artifact when the operator
		// deletes it, so a catalog row never vanishes while Harbor keeps the
		// image.
		imageSvc.SetDeleter(registry.NewSkopeoImporter())
		// The upload endpoint stages a `docker save` archive and hands it to
		// the same importer, so an upload lands exactly where a registry
		// import does. The caller's identity is resolved here (the image
		// module never reads the users table) for the audit trail.
		srv.SetImageUpload(func(ctx context.Context, req server.ImageUploadRequest) (*server.ImageUploadResult, error) {
			actor, _ := authSvc.SessionUserID(ctx)
			res, err := imageSvc.UploadImage(ctx, image.UploadImageRequest{
				ArchivePath:     req.ArchivePath,
				Name:            req.Name,
				Tag:             req.Tag,
				SourceReference: req.SourceReference,
				Accelerator:     req.Accelerator,
				Engine:          req.Engine,
				Description:     req.Description,
				Actor:           actor,
			})
			if err != nil {
				return nil, err
			}
			return &server.ImageUploadResult{
				ImageID:   res.ImageID,
				Reference: res.Reference,
				Name:      res.Name,
				Tag:       res.Tag,
			}, nil
		})
		// The upload history: every archive upload leaves a row the console
		// lists under the upload panel, with live progress while it streams.
		srv.SetImageUploadTasks(imageUploadTaskAdapter{
			svc: imageSvc,
			actor: func(ctx context.Context) string {
				actor, _ := authSvc.SessionUserID(ctx)
				return actor
			},
		})
	}
	inferSvc := infer.New(srv.Components())
	inferSvc.SetStorageConfig(cfg.Storage)
	srv.RegisterService(inferSvc)
	meteringSvc := metering.New(srv.Components())
	srv.RegisterService(meteringSvc)
	billingSvc := billing.New(srv.Components())
	srv.RegisterService(billingSvc)
	auditSvc := audit.New(srv.Components())
	srv.RegisterService(auditSvc)
	// Feature #23: the webhook service owns outbound webhook endpoints,
	// event subscription, HMAC signing, retry and the delivery log.
	webhookSvc := webhook.New(srv.Components())
	srv.RegisterService(webhookSvc)
	// Feature #24: the observability service serves the read-only model
	// performance aggregation over request_logs (admin fleet view and
	// dual-bound single-model drill-down).
	observabilitySvc := observability.New(srv.Components())
	observabilitySvc.SetMaxRangeSeconds(cfg.Observability.MaxRangeSeconds)
	srv.RegisterService(observabilitySvc)
	// Feature #26: the notification service owns the in-console
	// notification center: notifications, per-user preferences and
	// threshold alerts, plus the event consumer and retention runner.
	notificationSvc := notification.New(srv.Components())
	srv.RegisterService(notificationSvc)
	// Feature #27: the tracing service owns the traces + trace_spans
	// tables, the best-effort capture alongside the request log, and the
	// read-only query RPCs (ListTraces, GetTrace) dual-bound to the admin
	// and user surfaces.
	tracingSvc := tracing.New(srv.Components())
	srv.RegisterService(tracingSvc)
	// Feature #18: the accelerator inventory service serves the read-only
	// fleet view from its in-memory projection cache. The cache is
	// constructed once and shared with the snapshot consumer so the
	// consumer's Replace() populates the same cache the RPCs read
	// (BUG-ACCEL-001).
	acceleratorCache := accelerator.NewProjectionCache()
	acceleratorSvc := accelerator.NewWithCache(acceleratorCache)
	srv.RegisterService(acceleratorSvc)
	// Feature #52: the vGPU slicing-pool service. The membership
	// projection consumes the same accelerator.inventory snapshot the
	// accelerator service consumes (AD12); the projection is constructed
	// once and shared with the membership consumer.
	vgpuProjection := vgpu.NewMembershipProjection()
	vgpuSvc := vgpu.New(srv.Components())
	vgpuSvc.SetMembership(vgpuProjection)
	srv.RegisterService(vgpuSvc)
	// Feature #53: the fault-diagnosis service. It owns the incident
	// lifecycle, the classifier and the recovery actions.
	faultSvc := fault.New(srv.Components())
	srv.RegisterService(faultSvc)
	// Feature #37: the resourcemetrics service serves the read-only
	// per-service CPU/memory/GPU utilization aggregation over the
	// service_resource_metrics table (admin-only).
	resourceMetricsSvc := resourcemetrics.New(srv.Components())
	resourceMetricsSvc.SetMaxRangeSeconds(cfg.ResourceMetrics.MaxRangeSeconds)
	srv.RegisterService(resourceMetricsSvc)
	// Feature #38: the docs service serves the curated user-realm API
	// catalog for the API documentation explorer (end-user-only).
	docsSvc := docs.New()
	docsSvc.SetCatalogVersion(cfg.Docs.CatalogVersion)
	srv.RegisterService(docsSvc)
	// Feature #40: the cluster service owns the cluster registry and the
	// cluster-health projection (admin-only).
	clusterCache := cluster.NewProjectionCache()
	clusterSvc := cluster.NewWithCache(srv.Components(), clusterCache)
	clusterSvc.SetDefaultClusterID(cfg.Cluster.DefaultClusterID)
	srv.RegisterService(clusterSvc)
	// Feature #47: the runtime service owns the platform serving scheme and
	// the runtime-component + registered-model projections (admin-only).
	// The cache is constructed once and shared with the snapshot consumer
	// so the consumer's Replace() populates the same cache the RPCs read.
	// The service also carries the shared components so its
	// runtime_settings schema migrates (BUG dev: it previously took the
	// cache only and failed service migration at startup).
	runtimeCache := runtime.NewProjectionCache()
	runtimeSvc := runtime.NewWithCache(srv.Components(), runtimeCache)
	srv.RegisterService(runtimeSvc)
	// Feature #41: the account service owns the data-export job lifecycle
	// and the account-data bundle (end-user-only).
	accountSvc := account.New(srv.Components())
	accountSvc.SetMaxRangeSeconds(cfg.Account.Export.MaxRangeSeconds)
	srv.RegisterService(accountSvc)
	// Feature #42: the batch service owns the batch-job lifecycle, the
	// JSONL input/output file store, the JSONL validator, the batch
	// worker, and the retention runner.
	batchSvc := batch.New(srv.Components())
	srv.RegisterService(batchSvc)
	// Feature #43: the prompt service owns the prompt lifecycle,
	// versioning, folders, usage counters, and the shared template
	// library.
	promptSvc := prompt.New(srv.Components())
	srv.RegisterService(promptSvc)
	// Feature #44: tenant-scoped prompt evaluation suites and durable runs.
	evaluationSvc := evaluation.New(srv.Components())
	srv.RegisterService(evaluationSvc)

	// Feature #20: the async load-test runner is constructed once the
	// database is available (it persists runs and drives real traffic
	// through the synthetic platform credential, AD11/AD12) and is
	// registered as a server runner below.
	var loadTestRunner *infer.LoadTestRunner

	// Feature #47: the runtime scheme broadcaster is constructed once the
	// database is available and registered as a server runner below.
	var runtimeBroadcaster *runtime.SchemeBroadcaster

	// The delete-model and delete-image reference guards need the infer
	// repository; wire them after both services are registered (AC3,
	// feature #3 D7). The components are only available after Init, so
	// both wirings happen there.
	srv.Init()

	if dbComponent := srv.Components().DB(); dbComponent != nil {
		if gormDB, ok := dbComponent.GormDB().(*gorm.DB); ok {
			// The tenancy OrgGuard validates the transitional organization
			// context of the org-scoped APIs (feature #6, FR3).
			orgGuard := tenancy.NewOrgGuard(gormDB)
			roleGuard = tenancy.NewRoleGuardWithSessions(gormDB, authSvc)
			authSvc.SetOrgGuard(orgGuard)
			// API key ownership: a key belongs to a person inside an
			// organization and optionally a project. The role guard
			// decides who administers the organization, the project
			// lookup validates and names the project, and the quota
			// resolver combines the three limit tiers for the verdict.
			authSvc.SetRoleGuard(roleGuard)
			authSvc.SetProjectLookup(tenancySvc)
			authSvc.SetQuotaResolver(tenancySvc)
			inferSvc.SetOrgGuard(orgGuard)
			meteringSvc.SetOrgGuard(orgGuard)
			billingSvc.SetOrgGuard(orgGuard)
			// The model service validates the organization a grant names
			// (feature #13, AC1).
			modelSvc.SetOrgGuard(orgGuard)
			// Feature #32: the model service resolves the session's
			// active org and caller, and gates the admin model-version
			// RPCs by the caller's role (AD).
			modelSvc.SetSessionUserResolver(authSvc)
			modelSvc.SetRoleGuard(roleGuard)
			// Models are a platform-owned fleet asset: the admin model RPCs
			// answer to the platform administrator, never to an organization
			// administrator.
			modelSvc.SetPlatformAdminGuard(tenancySvc)
			// The grant list shows grantors by display name, not UUID.
			modelSvc.SetUserLabelResolver(authSvc)
			// Per-tenant model authorization (feature #13): the model
			// repository is the single default-allow check shared by the
			// control plane (infer) and the data plane (auth, AD5), and the
			// auth service resolves the granting caller for granted_by
			// (AD8). The data-plane verdict cache is a Redis one, wired
			// lazily from the Redis component with model.auth.cacheTTL
			// (AD6).
			authSvc.SetModelAuthorizer(model.NewRepository(gormDB))
			// API key model scoping (feature #46, AD6): the same model
			// repository validates at write time that every model ID of a
			// key scope list exists in the catalog.
			authSvc.SetModelExistenceChecker(model.NewRepository(gormDB))
			modelSvc.SetSessionResolver(authSvc)
			// Console surface separation (feature-17 AD6): the session's
			// active org wins over X-Organization-Id on the user-realm
			// reads of model/infer/metering/billing.
			modelSvc.SetSessionOrgResolver(authSvc)
			inferSvc.SetSessionOrgResolver(authSvc)
			meteringSvc.SetSessionOrgResolver(authSvc)
			// Usage analytics show owner and project names, not ids.
			meteringSvc.SetUserLabelResolver(authSvc)
			meteringSvc.SetProjectLabelResolver(tenancySvc)
			billingSvc.SetSessionOrgResolver(authSvc)
			// Feature #52 (AD10/AD13/AD15/AD16): the vGPU slicing-pool
			// seams. The vgpu service resolves the session's active org
			// and caller, gates the admin RPCs by the caller's role, and
			// validates slice requests at deploy time through the infer
			// service's SliceValidator seam.
			vgpuSvc.SetSessionOrgResolver(authSvc)
			vgpuSvc.SetSessionResolver(authSvc)
			vgpuSvc.SetRoleGuard(roleGuard)
			inferSvc.SetSliceValidator(vgpuSvc)
			// The service projections name a shared service's pool; the
			// inference module asks the vgpu module through this seam.
			inferSvc.SetPoolNameResolver(vgpuSvc)
			// Feature #53 (AD10/AD15/AD16): the fault-diagnosis seams.
			// The fault service resolves the session's active org and
			// caller, gates the admin RPCs by the caller's role, and
			// exposes the tenant service-status incident reader to the
			// infer module.
			faultSvc.SetSessionOrgResolver(authSvc)
			faultSvc.SetSessionResolver(authSvc)
			faultSvc.SetRoleGuard(roleGuard)
			faultSvc.SetDeploymentTrail(inferSvc)
			inferSvc.SetIncidentReader(faultSvc)
			// Features #32/#33/#34/#35: the infer service resolves the
			// session's active org and caller, and gates the admin
			// model-version/service-log/deployment and the user-realm
			// compare RPCs by the caller's role (AD).
			inferSvc.SetSessionUserResolver(authSvc)
			inferSvc.SetUserLabelResolver(authSvc)
			inferSvc.SetRoleGuard(roleGuard)
			// The inference fleet belongs to the platform.
			inferSvc.SetPlatformAdminGuard(tenancySvc)
			// The operator surface is platform-wide: a platform admin lists
			// every organization's inference services.
			inferSvc.SetPlatformAdminResolver(tenancySvc)
			// The access policy reads as names, not UUIDs: auth resolves
			// users, tenancy resolves organizations and projects.
			subjectLabeller := tenancy.NewSubjectLabeller(gormDB)
			inferSvc.SetSubjectLabeller(infer.NewSubjectLabeller(authSvc, subjectLabeller))
			inferSvc.SetProjectMemberLister(subjectLabeller)
			// The quickstart endpoint needs the serving gateway's base URL.
			// An explicit infer.endpointBaseURL still wins; otherwise the
			// gateway is discovered from the Kubernetes API so a fresh
			// install works without hand-editing configuration.
			if k8sClient, k8sErr := k8s.NewClient(&k8s.Config{Kubeconfig: cfg.Controller.Kubeconfig}); k8sErr == nil {
				inferSvc.SetGatewayResolver(k8s.NewGatewayResolver(
					k8sClient, cfg.Runtime.Gateway.Name, cfg.Runtime.Gateway.Namespace))
				// The inference hostname an administrator saves in the
				// console is applied to the data-plane route, so the
				// setting publishes the gateway instead of only changing
				// what the console advertises.
				runtimeSvc.SetDataPlaneRouter(k8s.NewDataPlaneRouter(k8sClient.Dynamic()))
				// Publish (and keep republishing) the data-plane route: its
				// hostname is an operator setting, so it must survive a
				// restart and repair drift.
				srv.AddRunner(runtime.NewDataPlaneRunner(runtimeSvc, 0))
			}
			// The data-plane hostname users are told to call is an operator
			// setting (platform settings page), so it wins over the static
			// configuration without a redeploy.
			inferSvc.SetPlatformSettings(runtimeSvc)
			// Feature #25: the billing service resolves the session's
			// active org and caller, and gates the admin billing-report
			// RPCs by the caller's role (AD6).
			billingSvc.SetSessionUserResolver(authSvc)
			billingSvc.SetRoleGuard(roleGuard)
			// The funds check applies the project and personal monthly
			// spend caps on top of the account cap.
			billingSvc.SetSpendLimitResolver(tenancySvc)
			// The quota surfaces show a budget next to its settled spend, so
			// tenancy reads the ledger through billing instead of owning a
			// second copy of "how much has been charged".
			tenancySvc.SetSpendReader(billingSvc)
			// Ledger rows name the administrator who moved the money, not a
			// UUID: the billing module resolves the display label here.
			billingSvc.SetUserLabelResolver(authSvc)
			// The user catalog shows a model's current rate card, so the
			// console needs no second round trip (and pricing semantics stay
			// in the billing module).
			modelSvc.SetPriceLookup(billingSvc)
			// The per-request cost attributor reads billing's
			// price_entries over the shared database (feature #9, AD3).
			meteringSvc.SetCostAttributor(metering.NewCostAttributor(gormDB))
			// Feature #54: a usage event from the inference gateway names
			// the model the caller asked for, not a service id. Resolving
			// it here attributes the voucher to the service that actually
			// served the request.
			meteringSvc.SetServiceLookup(func(ctx context.Context, modelID string) string {
				row, err := infer.NewInferenceServiceRepository(gormDB).
					FindRunningServiceByModel(ctx, modelID)
				if err != nil || row == nil {
					return ""
				}
				return row.ID
			})
			// The membership RoleGuard gates member/invitation management
			// (feature #10, AD7); the SessionResolver lets the tenancy
			// service resolve the authenticated caller (feature #10).
			tenancySvc.SetRoleGuard(roleGuard)
			tenancySvc.SetSessionResolver(authSvc)
			// The user resolver lets member management accept a username
			// or id (feature #10); auth owns the users table.
			tenancySvc.SetUserResolver(authSvc)
			// Rosters show people, not UUIDs: auth resolves user ids to
			// display names (falling back to the username).
			tenancySvc.SetUserLabelResolver(authSvc)
			// The roster pick-lists offer the accounts that have not joined
			// yet: auth owns the users table, tenancy owns the membership
			// tables and does the filtering.
			tenancySvc.SetCandidateUserDirectory(authSvc)
			tenancySvc.SetSessionRolesResolver(authSvc)
			// Feature #51 (AD13): the org quota seams. Tenancy owns the
			// quota columns; auth rides them on the VerifyAPIKey verdict,
			// infer and batch check them at create time.
			tenancySvc.SetSessionOrgResolver(authSvc)
			authSvc.SetOrgQuotaReader(tenancySvc)
			// The data plane's funds gate: a key that verifies still needs
			// an account that can pay for the call. Billing owns the truth
			// table (prepaid balance, postpaid quota, the spend caps); auth
			// asks it per request with its own few-second cache.
			authSvc.SetFundsGate(billingSvc)
			batchSvc.SetOrgQuotaReader(tenancySvc)
			// The daily-jobs check applies the personal tier on top of the
			// organization budget.
			batchSvc.SetQuotaResolver(tenancySvc)
			// The audit service (feature #15) resolves the session's
			// active org and caller for the admin/end-user audit reads,
			// and gates the admin audit RPCs by the caller's role.
			auditSvc.SetSessionOrgResolver(authSvc)
			auditSvc.SetSessionUserResolver(authSvc)
			// The audit log shows actors by display name, not UUID.
			auditSvc.SetActorLabelResolver(authSvc)
			// A platform administrator's audit log spans every organization.
			auditSvc.SetPlatformAdminResolver(tenancySvc)
			auditSvc.SetRoleGuard(roleGuard)
			// Feature #23: the webhook service resolves the session's
			// active org and caller, gates the admin webhook RPCs by the
			// caller's role, and records webhook mutations into the audit
			// trail (AD12).
			webhookSvc.SetSessionOrgResolver(authSvc)
			webhookSvc.SetSessionUserResolver(authSvc)
			webhookSvc.SetRoleGuard(roleGuard)
			// Feature #24: the observability service resolves the
			// session's active org and caller, and gates the admin
			// observability RPCs by the caller's role (AD4).
			observabilitySvc.SetSessionOrgResolver(authSvc)
			observabilitySvc.SetSessionUserResolver(authSvc)
			observabilitySvc.SetRoleGuard(roleGuard)
			// Feature #26: the notification service resolves the
			// session's active org and caller, gates the admin
			// notification RPCs by the caller's role, and records
			// notification mutations into the audit trail (AD12).
			notificationSvc.SetSessionOrgResolver(authSvc)
			notificationSvc.SetSessionUserResolver(authSvc)
			notificationSvc.SetSessionRolesResolver(authSvc)
			notificationSvc.SetRoleGuard(roleGuard)
			// Feature #27: the tracing service resolves the session's
			// active org and caller, gates the admin tracing RPCs by the
			// caller's role (AD9), and the metering service captures the
			// trace best-effort alongside the request log (AD3).
			tracingSvc.SetSessionOrgResolver(authSvc)
			tracingSvc.SetSessionUserResolver(authSvc)
			tracingSvc.SetRoleGuard(roleGuard)
			meteringSvc.SetTraceCapturer(tracingSvc)
			// Feature #37: the resourcemetrics service resolves the
			// session's active org and caller, gates the admin
			// resource-metrics RPC by the caller's role (AD1), and
			// validates the service_id against the infer service
			// contract (10301).
			resourceMetricsSvc.SetSessionOrgResolver(authSvc)
			resourceMetricsSvc.SetSessionUserResolver(authSvc)
			resourceMetricsSvc.SetRoleGuard(roleGuard)
			resourceMetricsSvc.SetServiceExists(infer.NewServiceExistsProvider(gormDB))
			// The metrics page reads Prometheus, which already scrapes
			// cAdvisor and the GPU exporter, instead of collecting and
			// storing the same samples. Without a configured Prometheus the
			// stored samples remain the source.
			if k8sClient, k8sErr := k8s.NewClient(&k8s.Config{Kubeconfig: cfg.Controller.Kubeconfig}); k8sErr == nil {
				resourceMetricsSvc.SetPodLister(controller.NewPodLister(k8sClient, cfg.Controller.Namespace))
				if cfg.ResourceMetrics.PrometheusURL != "" {
					resourceMetricsSvc.SetPrometheus(
						cfg.ResourceMetrics.PrometheusURL,
						cfg.ResourceMetrics.InferenceNamespace,
						cfg.ResourceMetrics.GPUUtilizationMetric,
						cfg.ResourceMetrics.PrometheusTimeout,
					)
					// Card memory comes from the GPU exporter and the
					// latency panels from the engine's own metrics; both
					// are named in configuration so a different engine is a
					// setting, not a code change.
					resourceMetricsSvc.SetEngineMetrics(
						resourcemetrics.EngineMetricNames{
							TTFTBucket:       cfg.ResourceMetrics.Engine.TTFTBucket,
							TPOTBucket:       cfg.ResourceMetrics.Engine.TPOTBucket,
							KVCacheUsage:     cfg.ResourceMetrics.Engine.KVCacheUsage,
							RequestsRunning:  cfg.ResourceMetrics.Engine.RequestsRunning,
							RequestsWaiting:  cfg.ResourceMetrics.Engine.RequestsWaiting,
							GenerationTokens: cfg.ResourceMetrics.Engine.GenerationTokens,
							Quantile:         cfg.ResourceMetrics.Engine.Quantile,
						},
						cfg.ResourceMetrics.GPUMemoryUsedMetric,
						cfg.ResourceMetrics.GPUMemoryTotalMetric,
						cfg.ResourceMetrics.GPUMemoryFreeMetric,
					)
				}
			} else {
				logger.S().Warnw("resourcemetrics: prometheus path disabled, k8s client unavailable", "err", k8sErr)
			}
			// Feature #38: the docs service resolves the session's
			// active org and caller, and gates the docs RPC by the
			// caller's role (AD1).
			docsSvc.SetSessionOrgResolver(authSvc)
			docsSvc.SetSessionUserResolver(authSvc)
			docsSvc.SetRoleGuard(roleGuard)
			// Feature #40: the cluster service resolves the session's
			// active org and caller, gates the admin cluster RPCs by the
			// caller's role (AD1), and lists workload placement via the
			// infer module (AD7).
			clusterSvc.SetSessionOrgResolver(authSvc)
			clusterSvc.SetSessionUserResolver(authSvc)
			clusterSvc.SetRoleGuard(roleGuard)
			// Clusters belong to the platform.
			clusterSvc.SetPlatformAdminGuard(tenancySvc)
			clusterSvc.SetWorkloadProvider(infer.NewClusterWorkloadProvider(gormDB))
			// The deploy form's cluster selector resolves the placement
			// cluster through the cluster module (feature #40, AD7/AD8).
			inferSvc.SetClusterResolver(clusterSvc)
			// Backfill services that predate multi-cluster placement onto
			// the default cluster so the cluster detail page shows them
			// (feature #40, AD8).
			srv.AddRunner(infer.NewClusterPlacementBackfiller(inferSvc))
			// The cluster the platform runs in is discovered from the
			// in-cluster Kubernetes environment, so a single-cluster
			// install shows its own cluster without manual registration.
			// A missing client leaves discovery disabled (the page then
			// only lists manually registered clusters).
			if k8sClient, k8sErr := k8s.NewClient(&k8s.Config{Kubeconfig: cfg.Controller.Kubeconfig}); k8sErr == nil {
				clusterSvc.SetSelfClusterProvider(k8s.NewSelfClusterProvider(k8sClient, cfg.Cluster.SelfName))
				// Register the running cluster at startup so the cluster
				// page is populated without a manual step.
				srv.AddRunner(cluster.NewSelfDiscoveryRunner(clusterSvc))
				// The image warmup selector is validated against the live
				// node set so a typo fails fast with the valid label keys
				// instead of failing the task in the controller.
				imageSvc.SetNodeMatcher(k8s.NewNodeMatcher(k8sClient))
			}
			// Feature #41: the account service resolves the session's
			// active org and caller, and gates the data-export RPCs by
			// the caller's role (AD1).
			accountSvc.SetSessionOrgResolver(authSvc)
			accountSvc.SetSessionUserResolver(authSvc)
			accountSvc.SetRoleGuard(roleGuard)
			// Feature #42: the batch service resolves the session's
			// active org and caller, gates the admin batch RPCs by the
			// caller's role, and records batch actions into the audit
			// trail (AD9).
			batchSvc.SetSessionOrgResolver(authSvc)
			batchSvc.SetSessionUserResolver(authSvc)
			batchSvc.SetRoleGuard(roleGuard)
			// Feature #43: the prompt service resolves the session's
			// active org and caller, gates the admin prompt RPCs by the
			// caller's role, and records prompt actions into the audit
			// trail (AD9).
			promptSvc.SetSessionOrgResolver(authSvc)
			promptSvc.SetSessionUserResolver(authSvc)
			promptSvc.SetRoleGuard(roleGuard)
			evaluationSvc.SetSessionOrgResolver(authSvc)
			evaluationSvc.SetSessionUserResolver(authSvc)
			evaluationSvc.SetRoleGuard(roleGuard)
			evaluationSvc.SetPromptResolver(promptSvc)
			evaluationSvc.SetAPIKeyValidator(authSvc)
			// Feature #44 (AD5): the evaluation runner executes every
			// case through the real metered completion path — the infer
			// provider resolves a ready inference service, presents the
			// synthetic platform credential and fires one real
			// chat-completion request per case. The metering publisher
			// emits the standard metering.events payload so usage, cost,
			// request logs and organization/key attribution flow through
			// the normal metering path. Without the provider the run
			// creation fails closed (12806).
			evaluationSvc.SetCompletionProvider(infer.NewEvaluationCompletionProvider(
				infer.NewInferenceServiceRepository(gormDB),
				authSvc,
				model.NewRepository(gormDB),
			))
			if mqComponent := srv.Components().MQ(); mqComponent != nil {
				if mqClient, ok := mqComponent.Client().(mq.Client); ok {
					evaluationSvc.SetMeteringPublisher(evaluation.NewMQMeteringPublisher(mqClient))
				}
			}
			evaluationSvc.SetCostAttributor(evaluation.NewDefaultCostAttributor(
				evaluation.NewDBPriceReader(gormDB),
			))

			// Feature #28/#31: the metering service resolves the session's
			// active org and caller, and gates the admin usage-keys and
			// error-analysis RPCs by the caller's role (AD9).
			meteringSvc.SetSessionUserResolver(authSvc)
			meteringSvc.SetRoleGuard(roleGuard)
			// The auth service records key revokes and logins into the
			// audit trail best-effort (feature #15, AC1/AC3).
			auditRecorder := audit.NewRecorder(audit.NewRepository(gormDB))
			authSvc.SetAuditRecorder(auditRecorder)
			// The other mutating services record their control-plane
			// mutations into the same trail best-effort (feature #15,
			// FR1.2).
			modelSvc.SetAuditRecorder(auditRecorder)
			inferSvc.SetAuditRecorder(auditRecorder)
			billingSvc.SetAuditRecorder(auditRecorder)
			imageSvc.SetAuditRecorder(auditRecorder)
			// The image catalog belongs to the platform.
			imageSvc.SetPlatformAdminGuard(tenancySvc)
			tenancySvc.SetAuditRecorder(auditRecorder)
			vgpuSvc.SetAuditRecorder(auditRecorder)
			faultSvc.SetAuditRecorder(auditRecorder)
			webhookSvc.SetAuditRecorder(auditRecorder)
			notificationSvc.SetAuditRecorder(auditRecorder)
			batchSvc.SetAuditRecorder(auditRecorder)
			promptSvc.SetAuditRecorder(auditRecorder)
			evaluationSvc.SetAuditRecorder(auditRecorder)
			runtimeSvc.SetAuditRecorder(auditRecorder)
			providerSvc.SetAuditRecorder(auditRecorder)

			// Feature #48: the provider service resolves the session's
			// active org and caller, gates the admin provider RPCs by the
			// caller's role, publishes/re-enables external catalog models
			// through the model module (AD4) and proxies external models on
			// the metered path (AD14). The catalog projections resolve the
			// provider name back through the same module.
			providerSvc.SetSessionOrgResolver(authSvc)
			providerSvc.SetSessionUserResolver(authSvc)
			providerSvc.SetRoleGuard(roleGuard)
			// Model providers belong to the platform.
			providerSvc.SetPlatformAdminGuard(tenancySvc)
			providerSvc.SetModelCatalog(modelSvc)
			providerSvc.SetPriceWriter(providerPriceWriter{billing: billingSvc})
			modelSvc.SetProviderNameResolver(providerSvc)
			inferSvc.SetExternalModelProxy(providerSvc)
			// The playground forwards to the in-cluster engine service, which
			// has no gateway plugin in front of it: the control plane verifies
			// the API key itself, so an invalid key never returns a completion.
			inferSvc.SetPlaygroundKeyVerifier(authSvc)

			// Feature #49: the routing service resolves the session's
			// active org and caller, gates the admin routing RPCs by the
			// caller's role, reads the model catalog and key scopes, and
			// serves the virtual-model resolution to the infer module
			// (AD12/AD13/AD14). The model module's grant RPCs and catalog
			// projections route group ids through the same seams, and the
			// auth module's key-scope validation accepts group ids.
			routingSvc.SetSessionOrgResolver(authSvc)
			routingSvc.SetSessionUserResolver(authSvc)
			routingSvc.SetRoleGuard(roleGuard)
			routingSvc.SetAuditRecorder(auditRecorder)
			routingSvc.SetModelCatalog(modelSvc)
			routingSvc.SetKeyScopeLister(authSvc)
			modelSvc.SetGroupAuthorization(routingSvc)
			modelSvc.SetVirtualModelLister(routingSvc)
			authSvc.SetGroupExistenceChecker(routingSvc)
			inferSvc.SetRoutingResolver(routingSvc)

			// Feature #50: the optimization service resolves the
			// session's active org and caller, gates the admin
			// optimization RPCs by the caller's role, records
			// audit events and reads the fleet card-type set for
			// the idle-service rule (AD10/AD14).
			optimizationSvc.SetSessionOrgResolver(authSvc)
			optimizationSvc.SetSessionUserResolver(authSvc)
			optimizationSvc.SetRoleGuard(roleGuard)
			optimizationSvc.SetAuditRecorder(auditRecorder)
			optimizationSvc.SetCardTypeLister(accelerator.NewCardTypeListerAdapter(acceleratorCache))

			// Feature #47: the runtime service resolves the session's
			// active org and caller, gates the admin runtime RPCs by the
			// caller's role (AD1, AD10), publishes model changes to the
			// controller (AD5) and re-broadcasts the persisted scheme so a
			// restarted controller reconverges (AD6).
			runtimeSvc.SetSessionOrgResolver(authSvc)
			runtimeSvc.SetSessionUserResolver(authSvc)
			runtimeSvc.SetRoleGuard(roleGuard)
			// The serving runtime belongs to the platform.
			runtimeSvc.SetPlatformAdminGuard(tenancySvc)
			// The settings page shows who last changed the data-plane
			// endpoint; resolve the id to a display name.
			runtimeSvc.SetUserLabelResolver(authSvc)
			if mqComponent := srv.Components().MQ(); mqComponent != nil {
				if mqClient, ok := mqComponent.Client().(mq.Client); ok {
					runtimeSvc.SetPublisher(mqClient)
				}
			}
			runtimeBroadcaster = runtime.NewSchemeBroadcasterRunner(
				srv.Components(),
				runtime.NewRuntimeRepository(gormDB),
				cfg.Runtime.SchemeBroadcastInterval,
			)
			runtimeSvc.SetSchemeBroadcaster(runtimeBroadcaster)

			// The auth session derives roles/accessible orgs from
			// org_members (feature #10, AD2/AD11).
			authSvc.SetMembershipResolver(tenancy.NewMembershipResolver(gormDB))
			// The delete-model and delete-image reference guards need the
			// infer repository (AC3, feature #3 D7).
			modelSvc.SetDeleteGuard(infer.NewDeleteModelGuard(gormDB))
			imageSvc.SetDeleteGuard(infer.NewDeleteImageGuard(gormDB))
			imageSvc.SetInUseProvider(infer.NewImageInUseProvider(gormDB))
			// Feature #18: the accelerator service reads warmup-task
			// context for a node's detail view through the image
			// module's narrow provider.
			acceleratorSvc.SetWarmupProvider(image.NewWarmupTasksForNodeProvider(gormDB))
			// Feature #16: the user-realm catalog's read-only autoscaling
			// projection is resolved from the infer module's service
			// status (AD13).
			modelSvc.SetAutoscalingProvider(infer.NewModelAutoscalingProvider(gormDB))
			// Feature #19: the compatibility matrix. The image module
			// reads the live card-type set from the accelerator
			// inventory (AD11), the infer module enforces the matrix at
			// deploy time (AD13), and the model module's masked catalog
			// gains the compatibility summary (AD12).
			imageSvc.SetCardTypesProvider(accelerator.NewCardTypesProvider(acceleratorCache))
			imageSvc.SetCompatibilityLazyDefault(cfg.Image.Compatibility.LazySeedDefault)
			imageSvc.SetSessionOrgResolver(authSvc)
			inferSvc.SetCompatibilityChecker(image.NewCompatibilityChecker(imageSvc))
			modelSvc.SetCompatibilityProvider(image.NewModelCompatibilitySummaryProvider(imageSvc))
			// Feature #33: the service-logs viewer reads container logs
			// from the Kubernetes API. The client falls back to the
			// in-cluster service account when no kubeconfig is configured,
			// so the RPCs work in a normal deployment too — guarding on a
			// non-empty kubeconfig left logFetcher nil in every in-cluster
			// install, and the viewer answered 10301.
			if k8sClient, k8sErr := k8s.NewClient(&k8s.Config{Kubeconfig: cfg.Controller.Kubeconfig}); k8sErr == nil {
				inferSvc.SetLogFetcher(controller.NewLogFetcher(k8sClient, cfg.Controller.Namespace))
			} else {
				logger.S().Warnw("infer: service logs disabled, k8s client unavailable", "err", k8sErr)
			}
			// Feature #20: the load-test runner persists runs and drives
			// real inference traffic with the synthetic platform
			// credential the auth module seeds (AD11/AD12). The runner is
			// a server.Runner, registered below. A disabled kill switch
			// leaves the runner unwired, so CreateLoadTest fails closed
			// (10311) rather than leaving a pending row with no executor.
			if cfg.LoadTest.SystemCredentialEnabled {
				loadTestRunner = infer.NewLoadTestRunner(
					infer.NewLoadTestRepository(gormDB),
					authSvc,
					cfg.LoadTest.ProgressInterval,
				)
				inferSvc.SetLoadTestRunner(loadTestRunner)
				inferSvc.SetSystemCredentialProvider(authSvc)
			}
		}
	}
	// The SSO session store is Redis-backed (feature #7). Wire it from
	// the Redis component so the auth service can issue and resolve
	// sessions.
	if redisComponent := srv.Components().Redis(); redisComponent != nil {
		if client, ok := redisComponent.Client().(*goredis.Client); ok {
			sessionStore := auth.NewSessionStore(client, cfg.Auth.SessionTTL)
			authSvc.SetSessionStore(sessionStore)
			// A role change (platform administrator granted or revoked) or a
			// disable must not wait for the session TTL: the session caches
			// the roles it was minted with.
			authSvc.SetSessionReaper(sessionStore)
		}
	}
	if runner := infer.NewStatusConsumerRunner(srv.Components()); runner != nil {
		srv.AddRunner(runner)
	}
	if runner := infer.NewConcurrencyConsumerRunner(srv.Components()); runner != nil {
		srv.AddRunner(runner)
	}
	// The teardown converger re-publishes delete/stop events for
	// terminated/stopped services so their k8s resources are removed even
	// if the original event was lost.
	if runner := infer.NewTeardownConvergerFromConfig(srv.Components()); runner != nil {
		srv.AddRunner(runner)
	}
	// The serving converger re-applies the model route of every running
	// service: the route is named after the model rather than the service,
	// so a teardown (or a manual cleanup) can remove a route a live service
	// still needs, and nothing else would restore it.
	if runner := infer.NewServingConvergerFromConfig(srv.Components()); runner != nil {
		srv.AddRunner(runner)
	}
	// Feature #51 (AD14): the quota in-flight report consumer keeps the
	// per-org snapshot the quota RPCs surface. Gated by config.
	if cfg.Quota.ConcurrencyConsumer.Enabled {
		if runner := tenancy.NewConcurrencyConsumerRunner(srv.Components()); runner != nil {
			srv.AddRunner(runner)
		}
	}
	if runner := image.NewWarmupStatusConsumerRunner(srv.Components()); runner != nil {
		srv.AddRunner(runner)
	}
	if runner := model.NewModelTransferStatusConsumerRunner(srv.Components(), modelSvc); runner != nil {
		srv.AddRunner(runner)
	}
	if runner := model.NewModelWarmupStatusConsumerRunner(srv.Components(), modelSvc); runner != nil {
		srv.AddRunner(runner)
	}
	if runner := model.NewModelWarmupNodeStatusConsumerRunner(srv.Components(), modelSvc); runner != nil {
		srv.AddRunner(runner)
	}
	if runner := model.NewWarmupNodeGroupSyncRunner(srv.Components(), modelSvc); runner != nil {
		srv.AddRunner(runner)
	}
	if runner := accelerator.NewSnapshotConsumerRunner(srv.Components(), acceleratorCache); runner != nil {
		srv.AddRunner(runner)
	}
	// Feature #52 (AD12): the vGPU membership consumer maintains the
	// pool membership/capacity projection from the same
	// accelerator.inventory snapshot the accelerator service consumes.
	if runner := vgpu.NewMembershipConsumerRunner(srv.Components(), vgpuProjection); runner != nil {
		srv.AddRunner(runner)
	}
	// Feature #53 (AD13): the fault detection-signal consumer.
	if runner := fault.NewSignalConsumerRunner(srv.Components()); runner != nil {
		srv.AddRunner(runner)
	}
	// Feature #40: the cluster health snapshot consumer maintains the
	// in-memory projection cache the cluster RPCs read (AD4).
	if runner := cluster.NewSnapshotConsumerRunner(srv.Components(), clusterCache); runner != nil {
		srv.AddRunner(runner)
	}
	// Feature #47: the runtime health snapshot consumer maintains the
	// in-memory projection cache the runtime RPCs read (AD4), and the
	// scheme broadcaster re-publishes the persisted scheme (AD6).
	if runner := runtime.NewHealthConsumerRunner(srv.Components(), runtimeCache, cfg.Runtime.HealthConsumer.Enabled); runner != nil {
		srv.AddRunner(runner)
	}
	// Feature #48: the provider probe worker refreshes the five-state
	// connectivity result of every enabled provider on the configured
	// interval (design FR3.6). The kill switch is a startup decision.
	if cfg.Provider.ProbeWorker.Enabled {
		srv.AddRunner(provider.NewProbeWorker(providerSvc, cfg.Provider.ProbeInterval, cfg.Provider.ProbeWorker.Workers))
	}
	// Feature #49: the decision-retention runner prunes the routing
	// decision trail past the configured retention window (AD12). The
	// kill switch is a startup decision; a disabled switch leaves the
	// runner unwired.
	if runner := routing.NewDecisionRetentionRunnerFromComponents(srv.Components()); runner != nil {
		srv.AddRunner(runner)
	}
	// Feature #50: the optimization refresh runner recomputes the
	// recommendation snapshot on the configured interval (AD6). A
	// failed pass keeps the previous snapshot served.
	if runner := optimization.NewRefreshRunnerFromComponents(srv.Components()); runner != nil {
		srv.AddRunner(runner)
	}
	if runtimeBroadcaster != nil {
		srv.AddRunner(runtimeBroadcaster)
	}
	// Feature #20: the load-test runner recovers interrupted runs and
	// executes queued load tests.
	if loadTestRunner != nil {
		srv.AddRunner(loadTestRunner)
	}
	// Feature #45: the routing-policy outbox publisher delivers
	// committed policy revisions to the inference gateway adapter on
	// the dedicated infer.routing.policies subject (AD5). It is wired
	// after Init so the database and MQ components are available; a
	// missing MQ component leaves pending outbox rows durable (the
	// publication state stays pending) rather than falsely marking
	// them published.
	if dbComponent := srv.Components().DB(); dbComponent != nil {
		if gormDB, ok := dbComponent.GormDB().(*gorm.DB); ok {
			if mqComponent := srv.Components().MQ(); mqComponent != nil {
				if mqClient, ok := mqComponent.Client().(mq.Client); ok {
					srv.AddRunner(infer.NewRoutingPolicyPublisher(
						infer.NewRoutingPolicyRepository(gormDB),
						mqClient,
						0,
					))
				}
			}
		}
	}
	if runner := metering.NewEventConsumerRunner(srv.Components()); runner != nil {
		srv.AddRunner(runner)
	}
	if runner := metering.NewSettlementRunnerRunner(srv.Components()); runner != nil {
		srv.AddRunner(runner)
	}
	if runner := metering.NewRetentionRunnerRunner(srv.Components()); runner != nil {
		srv.AddRunner(runner)
	}
	if runner := metering.NewRequestLogRetentionRunnerRunner(srv.Components()); runner != nil {
		srv.AddRunner(runner)
	}
	if runner := audit.NewAuditRetentionRunnerRunner(srv.Components()); runner != nil {
		srv.AddRunner(runner)
	}
	// Feature #23: the webhook event consumer, delivery runner and
	// retention runner.
	if runner := webhook.NewEventConsumerRunner(srv.Components()); runner != nil {
		srv.AddRunner(runner)
	}
	if runner := webhook.NewDeliveryRunnerRunner(srv.Components()); runner != nil {
		srv.AddRunner(runner)
	}
	if runner := webhook.NewWebhookRetentionRunnerRunner(srv.Components()); runner != nil {
		srv.AddRunner(runner)
	}
	// Feature #26: the notification event consumer and retention runner.
	if runner := notification.NewEventConsumerRunner(srv.Components()); runner != nil {
		srv.AddRunner(runner)
	}
	if runner := notification.NewNotificationRetentionRunnerRunner(srv.Components()); runner != nil {
		srv.AddRunner(runner)
	}
	// Feature #27: the trace retention runner deletes traces (and their
	// spans) older than tracing.retention.traceTTL (30 days, AD5).
	if runner := tracing.NewTraceRetentionRunnerRunner(srv.Components()); runner != nil {
		srv.AddRunner(runner)
	}
	if runner := billing.NewEventConsumerRunner(srv.Components()); runner != nil {
		srv.AddRunner(runner)
	}
	if runner := billing.NewSettlementsConsumerRunner(srv.Components()); runner != nil {
		srv.AddRunner(runner)
	}
	if runner := billing.NewReconciliationRunnerRunner(srv.Components()); runner != nil {
		srv.AddRunner(runner)
	}
	if runner := billing.NewCycleResetRunnerRunner(srv.Components()); runner != nil {
		srv.AddRunner(runner)
	}
	// Feature-14 auto-recharge runner: tops up prepaid accounts whose
	// balance falls below their threshold (bounded by the daily cap).
	if cfg.Billing.AutoRecharge.Enabled {
		srv.AddRunner(billing.NewAutoRechargeRunner(billingSvc, cfg.Billing.AutoRecharge.Interval))
	}
	// Feature-25 billing-reports runners: the generator picks up pending
	// reports and renders their CSV; the schedule runner materializes due
	// schedules into pending report runs.
	if cfg.Billing.Reports.Enabled {
		srv.AddRunner(billing.NewReportGeneratorRunner(billingSvc, cfg.Billing.Reports.GeneratorInterval))
		srv.AddRunner(billing.NewScheduleRunner(billingSvc, cfg.Billing.Reports.ScheduleInterval))
	}
	// Feature #41: the data-export generation runner picks up pending
	// exports and renders them (AD2). It is wired after Init so the
	// database is available.
	if dbComponent := srv.Components().DB(); dbComponent != nil {
		if gormDB, ok := dbComponent.GormDB().(*gorm.DB); ok {
			srv.AddRunner(account.NewExportGeneratorRunner(
				accountSvc,
				account.NewDBExportDataProvider(gormDB),
				cfg.Account.Export.GeneratorInterval,
			))
			// Feature: the asynchronous image import worker. It picks up
			// pending import tasks and copies each image into the
			// internal Harbor project in the background. It is wired
			// whenever the Harbor registry and the importer are
			// configured.
			if cfg.Image.ImportWorker.Enabled && cfg.Image.Harbor.URL != "" && imageSvc.Importer() != nil {
				srv.AddRunner(image.NewImportWorker(
					image.NewImportTaskRepository(gormDB),
					image.NewRepository(gormDB),
					imageSvc.Importer(),
					cfg.Image.ImportWorker.Concurrency,
					cfg.Image.ImportWorker.PollInterval,
				))
			}
			// The image deletion worker removes the Harbor artifact of images
			// marked deleting, then drops their catalog rows. It runs whenever
			// the platform owns the registry it pushes to.
			if cfg.Image.Harbor.URL != "" && imageSvc.Deleter() != nil {
				srv.AddRunner(image.NewDeletionWorker(
					image.NewRepository(gormDB),
					imageSvc.Deleter(),
					imageSvc.HarborCredentials,
					imageSvc.CheckDeleteGuard,
					2*time.Second,
				))
			}
			// Feature #42: the batch worker and the retention runner.
			// The worker drives the inference endpoint with the system
			// credential and meters successes at 0.5x; the retention
			// runner deletes expired result/error files (AD8).
			if cfg.Batch.Worker.Enabled {
				batchRepo := batch.NewRepository(gormDB)
				batchStore := batch.NewLocalFileStore(cfg.Batch.StoreDir)
				var inferClient batch.InferenceClient
				var meterer batch.Meterer
				if cfg.Infer.EndpointBaseURL != "" {
					inferClient = batch.NewHTTPInferenceClient(cfg.Infer.EndpointBaseURL, "")
				}
				if inferClient != nil {
					srv.AddRunner(batch.NewBatchWorker(
						batchRepo, batchStore, inferClient, meterer,
						cfg.Batch.Worker.Concurrency, cfg.Batch.Worker.PollInterval,
					))
				}
			}
			if cfg.Batch.Retention.Enabled {
				batchRepo := batch.NewRepository(gormDB)
				batchStore := batch.NewLocalFileStore(cfg.Batch.StoreDir)
				srv.AddRunner(batch.NewBatchRetentionRunner(
					batchRepo, batchStore,
					cfg.Batch.Retention.FileTTL, cfg.Batch.Retention.Interval,
				))
			}
			if cfg.Evaluation.Retention.Enabled {
				srv.AddRunner(evaluation.NewRetentionRunner(evaluation.NewRepository(gormDB), cfg.Evaluation.Retention.TTL, cfg.Evaluation.Retention.Interval))
			}
			// Feature #44 (AD5): the evaluation worker claims pending
			// runs via a database lease and executes every case through
			// the real metered completion path. A disabled worker
			// leaves runs pending (they fail closed at creation only
			// when the completion provider itself is unwired).
			if cfg.Evaluation.Worker.Enabled {
				srv.AddRunner(evaluation.NewRunner(evaluationSvc))
			}
		}
	}

	srv.Serve()
}

// imageUploadTaskAdapter bridges the image module's upload history onto the
// server seam: it resolves the caller for the audit trail and converts the
// module's view types into the wire types.
type imageUploadTaskAdapter struct {
	svc   *image.Service
	actor func(ctx context.Context) string
}

// BeginImageUpload opens a history row for an archive about to stream in.
func (a imageUploadTaskAdapter) BeginImageUpload(ctx context.Context, req server.ImageUploadBeginRequest) (string, error) {
	return a.svc.BeginUploadTask(ctx, &image.UploadTaskBegin{
		ArchiveName:     req.ArchiveName,
		Name:            req.Name,
		Tag:             req.Tag,
		SourceReference: req.SourceReference,
		Accelerator:     req.Accelerator,
		Engine:          req.Engine,
		Description:     req.Description,
		TotalBytes:      req.TotalBytes,
		Actor:           a.actor(ctx),
	})
}

// RecordImageUploadProgress stores the byte count that landed so far.
func (a imageUploadTaskAdapter) RecordImageUploadProgress(ctx context.Context, taskID string, received int64) {
	a.svc.RecordUploadProgress(ctx, taskID, received)
}

// CompleteImageUpload pushes the staged archive through the image module.
func (a imageUploadTaskAdapter) CompleteImageUpload(ctx context.Context, taskID, archivePath string) (*server.ImageUploadResult, error) {
	res, err := a.svc.CompleteUploadTask(ctx, taskID, archivePath)
	if err != nil {
		return nil, err
	}
	return &server.ImageUploadResult{
		ImageID:   res.ImageID,
		Reference: res.Reference,
		Name:      res.Name,
		Tag:       res.Tag,
	}, nil
}

// FailImageUpload records an upload that aborted before the push.
func (a imageUploadTaskAdapter) FailImageUpload(ctx context.Context, taskID, message string) {
	a.svc.FailUploadTask(ctx, taskID, message)
}

// ListImageUploadTasks returns one page of the upload history.
func (a imageUploadTaskAdapter) ListImageUploadTasks(ctx context.Context, offset, limit int) ([]*server.ImageUploadTaskView, int64, error) {
	views, total, err := a.svc.ListUploadTasks(ctx, offset, limit)
	if err != nil {
		return nil, 0, err
	}
	out := make([]*server.ImageUploadTaskView, 0, len(views))
	for _, v := range views {
		out = append(out, &server.ImageUploadTaskView{
			TaskID:        v.TaskID,
			ArchiveName:   v.ArchiveName,
			Name:          v.Name,
			Tag:           v.Tag,
			Accelerator:   v.Accelerator,
			Engine:        v.Engine,
			State:         v.State,
			BytesReceived: v.BytesReceived,
			TotalBytes:    v.TotalBytes,
			ImageID:       v.ImageID,
			Reference:     v.Reference,
			Message:       v.Message,
			Actor:         v.Actor,
			CreatedAt:     v.CreatedAt,
			UpdatedAt:     v.UpdatedAt,
		})
	}
	return out, total, nil
}

// CancelImageUploadTask stops a running upload.
func (a imageUploadTaskAdapter) CancelImageUploadTask(ctx context.Context, taskID string) error {
	return a.svc.CancelUploadTask(ctx, taskID)
}

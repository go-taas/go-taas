// Package errors provides the platform-wide structured error model and the
// canonical business error codes.
//
// Error code blocks are allocated per module so codes never drift between
// the REST/gRPC layers of different services:
//
//   - auth:     10001-10099
//   - model:    10101-10199
//   - image:    10201-10299
//   - infer:    10301-10399
//   - metering: 10401-10499
//   - billing:  10501-10599
//
// All services share this package so error codes stay consistent across
// the control-plane gateway and the gRPC server.
package errors

// Code is a business error code carried in the unified API response envelope.
type Code int32

// CodeOK indicates success (code == 0).
const CodeOK Code = 0

// CodeInternal is the fallback code for unexpected errors.
const CodeInternal Code = 500

// auth module error codes.
const (
	CodeUnauthorized         Code = 10001 // UNAUTHORIZED
	CodeInvalidCredentials   Code = 10002 // INVALID_CREDENTIALS
	CodeUserNotFound         Code = 10003 // USER_NOT_FOUND
	CodeUserExists           Code = 10004 // USER_EXISTS
	CodeOrganizationNotFound Code = 10005 // ORGANIZATION_NOT_FOUND
	CodeProjectNotFound      Code = 10006 // PROJECT_NOT_FOUND
	CodeAPIKeyNotFound       Code = 10007 // API_KEY_NOT_FOUND
	CodeAPIKeyInvalid        Code = 10008 // API_KEY_INVALID
	CodeAPIKeyRevoked        Code = 10009 // API_KEY_REVOKED
	CodeAPIKeyExpired        Code = 10010 // API_KEY_EXPIRED
	CodeIDPConfigInvalid     Code = 10011 // IDP_CONFIG_INVALID
	CodeIDPAuthFailed        Code = 10012 // IDP_AUTH_FAILED
	CodeIdentityNotBound     Code = 10013 // IDENTITY_NOT_BOUND
	CodePasswordPolicy       Code = 10014 // PASSWORD_POLICY_VIOLATION

	// Tenancy error codes (organizations and projects). Allocated in
	// the auth block because tenancy refines the org/project context
	// that auth introduced (10005/10006).
	CodeOrganizationExists   Code = 10015 // ORGANIZATION_EXISTS
	CodeProjectExists        Code = 10016 // PROJECT_EXISTS
	CodeOrganizationDisabled Code = 10017 // ORGANIZATION_DISABLED
	CodeProjectDisabled      Code = 10018 // PROJECT_DISABLED (reserved: no v1 write path gates on project state)
	CodeTenancyInvalid       Code = 10019 // TENANCY_INVALID

	// SSO federation error codes (feature #7).
	CodeSSOProviderExists     Code = 10020 // SSO_PROVIDER_EXISTS
	CodeSSOProviderNotFound   Code = 10021 // SSO_PROVIDER_NOT_FOUND
	CodeSSOProviderDisabled   Code = 10022 // SSO_PROVIDER_DISABLED
	CodeSSOInvalidState       Code = 10023 // SSO_INVALID_STATE
	CodeSSOAuthFailed         Code = 10024 // SSO_AUTH_FAILED
	CodeSSONoAccount          Code = 10025 // SSO_NO_ACCOUNT
	CodeIdentityBindingExists Code = 10026 // IDENTITY_BINDING_EXISTS
	CodeSessionInvalid        Code = 10027 // SESSION_INVALID
	CodeSSOProviderInvalid    Code = 10028 // SSO_PROVIDER_INVALID
	CodeMemberExists          Code = 10029 // MEMBER_EXISTS
	CodeMemberNotFound        Code = 10030 // MEMBER_NOT_FOUND
	CodeRoleInvalid           Code = 10031 // ROLE_INVALID
	CodeOwnerProtected        Code = 10032 // OWNER_PROTECTED
	CodeInvitationNotFound    Code = 10033 // INVITATION_NOT_FOUND
	CodeInvitationExpired     Code = 10034 // INVITATION_EXPIRED
	CodeInvitationExists      Code = 10035 // INVITATION_EXISTS
	CodeForbidden             Code = 10036 // FORBIDDEN
	CodeRateLimitExceeded     Code = 10037 // RATE_LIMIT_EXCEEDED
	CodeRealmMismatch         Code = 10038 // REALM_MISMATCH
	// CodeAPIKeyModelNotAllowed is returned by VerifyAPIKey when the
	// requested model is outside the key's model allow-list (feature
	// #46, AD3). It is checked before org-level model authorization so
	// callers can distinguish a key-scope denial from an org denial.
	CodeAPIKeyModelNotAllowed Code = 10039 // API_KEY_MODEL_NOT_ALLOWED
	CodeUserDisabled          Code = 10040 // USER_DISABLED
	// CodeOrganizationInUse blocks deleting an organization while its
	// platform assets (API keys or inference services) still reference
	// it, so no billing or serving rows are orphaned.
	CodeOrganizationInUse Code = 10041 // ORGANIZATION_IN_USE
	// CodeOrganizationProtected refuses deleting the dedicated platform
	// organization: it carries the platform-admin membership and is a
	// system artifact, not a tenant.
	CodeOrganizationProtected Code = 10042 // ORGANIZATION_PROTECTED
	// CodeCaptchaInvalid is returned by Login when the image CAPTCHA is
	// missing, expired, already used, or the answer is wrong. It is
	// distinct from invalid credentials so the console can refresh the
	// image instead of claiming the password was wrong.
	CodeCaptchaInvalid Code = 10043 // CAPTCHA_INVALID
	// CodeEmailInvalid is returned when an email address is malformed.
	CodeEmailInvalid Code = 10044 // EMAIL_INVALID
	// CodeEmailSendFailed is returned when the verification email could
	// not be handed to the SMTP transport.
	CodeEmailSendFailed Code = 10045 // EMAIL_SEND_FAILED
	// CodeUserProtected refuses deleting a system or platform
	// administrator account. The bootstrap admin is the recovery path
	// for an installation, so it is not deletable.
	CodeUserProtected Code = 10046 // USER_PROTECTED
	// CodeUserDisableProtected refuses disabling a system or platform
	// administrator account. A disabled recovery account would lock an
	// installation out just as effectively as deleting it.
	CodeUserDisableProtected Code = 10047 // USER_DISABLE_PROTECTED
	// CodeUserRoleProtected refuses revoking the platform administrator
	// role from the bootstrap admin. Without the role it is no longer the
	// recovery account, which would strand an installation.
	CodeUserRoleProtected Code = 10048 // USER_ROLE_PROTECTED
)

// model module error codes.
const (
	CodeModelNotFound        Code = 10101 // MODEL_NOT_FOUND
	CodeModelExists          Code = 10102 // MODEL_EXISTS
	CodeModelVersionNotFound Code = 10103 // MODEL_VERSION_NOT_FOUND
	CodeModelPathInvalid     Code = 10104 // MODEL_PATH_INVALID
	CodeModelUnauthorized    Code = 10105 // MODEL_NOT_AUTHORIZED
	// CodeModelExternal marks an external model, which a provider serves over
	// its own API and the platform therefore cannot deploy.
	CodeModelExternal Code = 10106 // MODEL_EXTERNAL
)

// image module error codes.
const (
	CodeImageNotFound         Code = 10201 // IMAGE_NOT_FOUND
	CodeImageExists           Code = 10202 // IMAGE_EXISTS
	CodeImageDigestInvalid    Code = 10203 // IMAGE_DIGEST_INVALID
	CodeImageIncompatible     Code = 10204 // IMAGE_INCOMPATIBLE
	CodeImageWarmupFailed     Code = 10205 // IMAGE_WARMUP_FAILED
	CodeImageInUse            Code = 10206 // IMAGE_IN_USE
	CodeImageReferenceInvalid Code = 10207 // IMAGE_REFERENCE_INVALID
	// CodeAcceleratorNodeNotFound is returned by the accelerator
	// inventory when a node id is absent from the projection cache
	// (feature #18, AD6). It lives in the image block because the
	// accelerator inventory is the node/card-type inventory the image
	// module defers to.
	CodeAcceleratorNodeNotFound Code = 10208 // ACCELERATOR_NODE_NOT_FOUND

	// Compatibility matrix error codes (feature #19, AD8). They live in
	// the image block because the matrix is owned by the image module.
	CodeCompatibilityCellNotFound     Code = 10209 // COMPATIBILITY_CELL_NOT_FOUND
	CodeCompatibilityStatusInvalid    Code = 10210 // COMPATIBILITY_STATUS_INVALID
	CodeCompatibilityDimensionInvalid Code = 10211 // COMPATIBILITY_DIMENSION_INVALID
	// CodeCompatibilityUnsupported is returned by the infer deploy-time
	// enforcement when a (model, engine, card_type) combination is
	// unsupported (feature #19, AD13).
	CodeCompatibilityUnsupported Code = 10212 // COMPATIBILITY_UNSUPPORTED
)

// infer module error codes.
const (
	CodeInferServiceNotFound     Code = 10301 // INFER_SERVICE_NOT_FOUND
	CodeInferServiceExists       Code = 10302 // INFER_SERVICE_EXISTS
	CodeInferServiceStateInvalid Code = 10303 // INFER_SERVICE_STATE_INVALID
	CodeInferEndpointNotFound    Code = 10304 // INFER_ENDPOINT_NOT_FOUND
	CodeInferReplicasInvalid     Code = 10305 // INFER_REPLICAS_INVALID
	CodeInferEngineUnsupported   Code = 10306 // INFER_ENGINE_UNSUPPORTED
	CodeAutoscalingPolicyInvalid Code = 10307 // AUTOSCALING_POLICY_INVALID

	// Load-testing error codes (feature #20, AD8).
	CodeLoadTestNotFound      Code = 10308 // LOAD_TEST_NOT_FOUND
	CodeLoadTestConfigInvalid Code = 10309 // LOAD_TEST_CONFIG_INVALID
	CodeLoadTestStateInvalid  Code = 10310 // LOAD_TEST_STATE_INVALID
	CodeLoadTestTargetInvalid Code = 10311 // LOAD_TEST_TARGET_INVALID

	// Routing-policy error codes (feature #45, §5.2).
	CodeRoutingPolicyInvalid          Code = 10312 // ROUTING_POLICY_INVALID
	CodeRoutingPolicyRevisionConflict Code = 10313 // ROUTING_POLICY_REVISION_CONFLICT

	// Playground test-request error codes (feature-17 AD8).
	CodePlaygroundKeyMissing    Code = 10314 // PLAYGROUND_KEY_MISSING
	CodePlaygroundRequestFailed Code = 10315 // PLAYGROUND_REQUEST_FAILED
	CodeInferLogsUnavailable    Code = 10316 // INFER_LOGS_UNAVAILABLE
	CodeInferAccessInvalid      Code = 10317 // INFER_ACCESS_INVALID
	CodeInferEngineArgsInvalid  Code = 10318 // INFER_ENGINE_ARGS_INVALID
	CodeInferTopologyInvalid    Code = 10319 // INFER_TOPOLOGY_INVALID

	// Engine-parameter template error codes (inference parameter templates).
	CodeEngineTemplateNotFound Code = 10320 // ENGINE_TEMPLATE_NOT_FOUND
	CodeEngineTemplateExists   Code = 10321 // ENGINE_TEMPLATE_EXISTS
	CodeEngineTemplateInvalid  Code = 10322 // ENGINE_TEMPLATE_INVALID

	// CodeInferSchedulingInvalid is returned when a per-pod resource shape
	// or priority is outside the supported set (gpu_per_pod, cpu_cores,
	// memory_mib, priority).
	CodeInferSchedulingInvalid Code = 10323 // INFER_SCHEDULING_INVALID

	// CodeInferRdmaInvalid is returned when an RDMA device request is
	// outside the supported set: more devices than one pod may take, a
	// malformed DeviceClass name, or a class the platform has no chart
	// default for.
	CodeInferRdmaInvalid Code = 10324 // INFER_RDMA_INVALID

	// CodeInferSharedGPUConstraint is returned when a shared-GPU service
	// requests a shape a single slice cannot provide: more than one replica,
	// a multi-pod topology, tensor/pipeline parallelism, autoscaling, a
	// non-normal priority or an RDMA device.
	CodeInferSharedGPUConstraint Code = 10325 // INFER_SHARED_GPU_CONSTRAINT
	// CodeInferStorageBackendUnavailable rejects a deploy/start when the
	// model version names a storage backend the platform no longer
	// configures: the serving pod would otherwise mount empty weights and
	// fail deep inside the engine.
	CodeInferStorageBackendUnavailable Code = 10326 // INFER_STORAGE_BACKEND_UNAVAILABLE
)

// metering module error codes.
const (
	CodeMeteringEventInvalid    Code = 10401 // METERING_EVENT_INVALID
	CodeMeteringVoucherError    Code = 10402 // METERING_VOUCHER_ERROR
	CodeMeteringVoucherNotFound Code = 10403 // METERING_VOUCHER_NOT_FOUND
	CodeMeteringRangeInvalid    Code = 10404 // METERING_RANGE_INVALID
	CodeRequestLogNotFound      Code = 10405 // REQUEST_LOG_NOT_FOUND
)

// billing module error codes.
const (
	CodePriceNotFound         Code = 10501 // PRICE_NOT_FOUND
	CodeInsufficientFunds     Code = 10502 // INSUFFICIENT_FUNDS
	CodeAccountNotFound       Code = 10503 // ACCOUNT_NOT_FOUND
	CodeBillNotFound          Code = 10504 // BILL_NOT_FOUND
	CodeSettlementFailed      Code = 10505 // SETTLEMENT_FAILED
	CodeHoldFailed            Code = 10506 // HOLD_FAILED
	CodePriceInvalid          Code = 10507 // PRICE_INVALID
	CodeBillingRangeInvalid   Code = 10508 // BILLING_RANGE_INVALID
	CodeAccountInvalid        Code = 10509 // ACCOUNT_INVALID
	CodeTransactionInvalid    Code = 10510 // TRANSACTION_INVALID
	CodePaymentChannelInvalid Code = 10511 // PAYMENT_CHANNEL_INVALID
	CodePaymentIntentInvalid  Code = 10512 // PAYMENT_INTENT_INVALID
	CodeInvoiceNotFound       Code = 10513 // INVOICE_NOT_FOUND
	CodeAutoRechargeInvalid   Code = 10514 // AUTO_RECHARGE_INVALID
)

// audit module error codes.
const (
	CodeAuditEventNotFound Code = 10601 // AUDIT_EVENT_NOT_FOUND
	CodeAuditExportInvalid Code = 10602 // AUDIT_EXPORT_INVALID
	CodeAuditRangeInvalid  Code = 10603 // AUDIT_RANGE_INVALID
)

// webhook module error codes (feature #23, AD2).
const (
	CodeWebhookNotFound         Code = 10701 // WEBHOOK_NOT_FOUND
	CodeWebhookConfigInvalid    Code = 10702 // WEBHOOK_CONFIG_INVALID
	CodeWebhookStateInvalid     Code = 10703 // WEBHOOK_STATE_INVALID
	CodeWebhookDeliveryNotFound Code = 10704 // WEBHOOK_DELIVERY_NOT_FOUND
	CodeWebhookEventTypeInvalid Code = 10705 // WEBHOOK_EVENT_TYPE_INVALID
)

// observability module error codes (feature #24, AD2). The block is
// 10801-10899, the next free block after webhook's 107xx.
const (
	CodeObservabilityModelNotFound Code = 10801 // OBSERVABILITY_MODEL_NOT_FOUND
)

// billing-reports module error codes (feature-25, AD7). The block is
// 10901-10999, the next free block after observability's 108xx.
const (
	CodeReportNotFound           Code = 10901 // REPORT_NOT_FOUND
	CodeScheduleNotFound         Code = 10902 // SCHEDULE_NOT_FOUND
	CodeReportInvalidDimension   Code = 10903 // REPORT_INVALID_DIMENSION
	CodeReportInvalidGranularity Code = 10904 // REPORT_INVALID_GRANULARITY
	CodeReportInvalidFrequency   Code = 10905 // REPORT_INVALID_FREQUENCY
	CodeReportNameConflict       Code = 10906 // REPORT_NAME_CONFLICT
	CodeReportNotReady           Code = 10907 // REPORT_NOT_READY
)

// notification module error codes (feature #26, AD2). The block is
// 11001-11099, the next free block after billing-reports' 109xx.
const (
	CodeNotificationNotFound           Code = 11001 // NOTIFICATION_NOT_FOUND
	CodeNotificationPreferencesInvalid Code = 11002 // NOTIFICATION_PREFERENCES_INVALID
	CodeNotificationThresholdNotFound  Code = 11003 // NOTIFICATION_THRESHOLD_NOT_FOUND
	CodeNotificationThresholdInvalid   Code = 11004 // NOTIFICATION_THRESHOLD_INVALID
	CodeNotificationEventTypeInvalid   Code = 11005 // NOTIFICATION_EVENT_TYPE_INVALID
)

// tracing module error codes (feature #27, AD2). The block is
// 11101-11199, the next free block after notification's 110xx.
const (
	CodeTraceNotFound Code = 11101 // TRACE_NOT_FOUND
)

// usage-keys module error codes (feature #28, AD2). The block is
// 11201-11299, the next free block after tracing's 111xx.
const (
	CodeUsageKeyNotFound Code = 11201 // USAGE_KEY_NOT_FOUND
)

// cost module error codes (feature #29, AD2). The block is
// 11301-11399, the next free block after usage-keys' 112xx.
const (
	CodeCostDimensionInvalid       Code = 11301 // COST_DIMENSION_INVALID
	CodeCostDimensionValueNotFound Code = 11302 // COST_DIMENSION_VALUE_NOT_FOUND
)

// status module error codes (feature #30, AD7). The block is
// 11401-11499, the next free block after cost's 113xx.
const (
	CodeStatusComponentNotFound Code = 11401 // STATUS_COMPONENT_NOT_FOUND
)

// error-analysis module error codes (feature #31, AD2). The block is
// 11501-11599, the next free block after status' 114xx.
const (
	CodeErrorCauseNotFound Code = 11501 // ERROR_CAUSE_NOT_FOUND
)

// model-versioning module error codes (feature #32, AD8). The block is
// 11601-11699, the next free block after error-analysis' 115xx. The
// feature reuses the existing model/infer codes (10101/10102/10103/
// 10301/10303) for every failure mode the design names; this block is
// reserved for any future model-versioning-specific code.
const (
	CodeModelVersionInvalid Code = 11601 // MODEL_VERSION_INVALID
)

// service-logs module error codes (feature #33, AD2). The block is
// 11701-11799, the next free block after model-versioning's 116xx.
const (
	CodeServiceLogsInvalid Code = 11701 // SERVICE_LOGS_INVALID
)

// deployment-history module error codes (feature #34, AD2). The block is
// 11801-11899, the next free block after service-logs' 117xx.
const (
	CodeDeploymentEventNotFound Code = 11801 // DEPLOYMENT_EVENT_NOT_FOUND
)

// playground-comparison module error codes (feature #35, AD2). The block
// is 11901-11999, the next free block after deployment-history's 118xx.
const (
	CodePlaygroundCompareInvalid Code = 11901 // PLAYGROUND_COMPARE_INVALID
)

// usage-cost-forecasting module error codes (feature #36, AD2). The block
// is 12001-12099, the next free block after playground-comparison's 119xx.
const (
	CodeForecastInvalid Code = 12001 // FORECAST_INVALID
)

// resourcemetrics module error codes (feature #37, AD9). The block is
// 12101-12199, the next free block after usage-cost-forecasting's 120xx.
const (
	CodeServiceMetricsInvalid Code = 12101 // SERVICE_METRICS_INVALID
)

// docs module error codes (feature #38, AD2). The block is 12201-12299,
// the next free block after resourcemetrics' 121xx.
const (
	CodeDocsEndpointNotFound Code = 12201 // DOCS_ENDPOINT_NOT_FOUND
)

// cluster module error codes (feature #40, AD2). The block is
// 12401-12499, the next free block after docs' 122xx.
const (
	CodeClusterNotFound          Code = 12401 // CLUSTER_NOT_FOUND
	CodeClusterExists            Code = 12402 // CLUSTER_EXISTS
	CodeClusterStateInvalid      Code = 12403 // CLUSTER_STATE_INVALID
	CodeClusterKubeconfigInvalid Code = 12404 // CLUSTER_KUBECONFIG_INVALID
)

// account module error codes (feature #41, AD2). The block is
// 12501-12599, the next free block after cluster's 124xx.
const (
	CodeDataExportNotFound      Code = 12501 // DATA_EXPORT_NOT_FOUND
	CodeDataExportTypeInvalid   Code = 12502 // DATA_EXPORT_TYPE_INVALID
	CodeDataExportFormatInvalid Code = 12503 // DATA_EXPORT_FORMAT_INVALID
	CodeDataExportNotReady      Code = 12504 // DATA_EXPORT_NOT_READY
)

// batch module error codes (feature #42, AD7). The block is
// 12601-12699, the next free block after account's 125xx.
const (
	CodeBatchJobNotFound     Code = 12601 // BATCH_JOB_NOT_FOUND
	CodeBatchJobStateInvalid Code = 12602 // BATCH_JOB_STATE_INVALID
	CodeBatchInputInvalid    Code = 12603 // BATCH_INPUT_INVALID
	CodeBatchInputTooLarge   Code = 12604 // BATCH_INPUT_TOO_LARGE
	CodeBatchModelMismatch   Code = 12605 // BATCH_MODEL_MISMATCH
	CodeBatchNotCompleted    Code = 12606 // BATCH_NOT_COMPLETED
)

// prompt module error codes (feature #43, AD7). The block is
// 12701-12799, the next free block after batch's 126xx.
const (
	CodePromptNotFound         Code = 12701 // PROMPT_NOT_FOUND
	CodePromptVersionNotFound  Code = 12702 // PROMPT_VERSION_NOT_FOUND
	CodePromptNameConflict     Code = 12703 // PROMPT_NAME_CONFLICT
	CodePromptFolderNotFound   Code = 12704 // PROMPT_FOLDER_NOT_FOUND
	CodePromptInvalidContent   Code = 12705 // PROMPT_INVALID_CONTENT
	CodePromptInvalidVariable  Code = 12706 // PROMPT_INVALID_VARIABLE
	CodePromptTemplateNotFound Code = 12707 // PROMPT_TEMPLATE_NOT_FOUND
	CodePromptFolderNotEmpty   Code = 12708 // PROMPT_FOLDER_NOT_EMPTY
)

// prompt-evaluation module error codes (feature #44).
const (
	CodeEvaluationNotFound             Code = 12801 // EVALUATION_NOT_FOUND
	CodeEvaluationNameConflict         Code = 12802 // EVALUATION_NAME_CONFLICT
	CodeEvaluationCaseInvalid          Code = 12803 // EVALUATION_CASE_INVALID
	CodeEvaluationCheckInvalid         Code = 12804 // EVALUATION_CHECK_INVALID
	CodeEvaluationRunNotFound          Code = 12805 // EVALUATION_RUN_NOT_FOUND
	CodeEvaluationRunStateInvalid      Code = 12806 // EVALUATION_RUN_STATE_INVALID
	CodeEvaluationLimitExceeded        Code = 12807 // EVALUATION_LIMIT_EXCEEDED
	CodeEvaluationPromptVersionInvalid Code = 12808 // EVALUATION_PROMPT_VERSION_INVALID
)

// runtime module error codes (feature #47, AD9). The runtime module owns
// the platform serving scheme and the runtime-health and registered-model
// projections.
const (
	CodeRuntimeUnavailable       Code = 12901 // RUNTIME_UNAVAILABLE
	CodeRuntimeSchemeInvalid     Code = 12902 // RUNTIME_SCHEME_INVALID
	CodeRuntimeModelNotFound     Code = 12903 // RUNTIME_MODEL_NOT_FOUND
	CodeRuntimeModelExists       Code = 12904 // RUNTIME_MODEL_EXISTS
	CodeRuntimeEngineUnsupported Code = 12905 // RUNTIME_ENGINE_UNSUPPORTED
	CodeRuntimeReplicasInvalid   Code = 12906 // RUNTIME_REPLICAS_INVALID
	CodeRuntimeModelNameInvalid  Code = 12907 // RUNTIME_MODEL_NAME_INVALID
	CodeRuntimeSettingInvalid    Code = 12908 // RUNTIME_SETTING_INVALID
	CodeRuntimeRouteNotPublished Code = 12909 // RUNTIME_ROUTE_NOT_PUBLISHED
	// CodeGatewayTokenInvalid rejects a data-plane gateway plugin that
	// called an internal gateway endpoint without the shared token. It is
	// never shown to an inference caller: the plugin authenticates itself
	// with a cluster-internal secret, so a failure here is a deployment
	// fault, not a user error.
	CodeGatewayTokenInvalid Code = 12910 // GATEWAY_TOKEN_INVALID
)

// provider module error codes (feature #48, AD9). The provider module
// owns the external-provider registry, the encrypted write-only keys,
// upstream-model curation, the publish linkage into the model catalog,
// the connectivity probe and the external chat proxy. The block is
// 13001-13016, the next free block after runtime's 129xx.
const (
	CodeProviderNotFound             Code = 13001 // PROVIDER_NOT_FOUND
	CodeProviderNameConflict         Code = 13002 // PROVIDER_NAME_CONFLICT
	CodeProviderNameInvalid          Code = 13003 // PROVIDER_NAME_INVALID
	CodeProviderBaseURLInvalid       Code = 13004 // PROVIDER_BASE_URL_INVALID
	CodeProviderTypeInvalid          Code = 13005 // PROVIDER_TYPE_INVALID
	CodeProviderAPIKeyRequired       Code = 13006 // PROVIDER_API_KEY_REQUIRED
	CodeProviderSecretUnavailable    Code = 13007 // PROVIDER_SECRET_UNAVAILABLE
	CodeProviderModelNotFound        Code = 13008 // PROVIDER_MODEL_NOT_FOUND
	CodeProviderModelExists          Code = 13009 // PROVIDER_MODEL_EXISTS
	CodeProviderModelInvalid         Code = 13010 // PROVIDER_MODEL_INVALID
	CodeProviderDisabled             Code = 13011 // PROVIDER_DISABLED
	CodeProviderUpstreamUnauthorized Code = 13012 // PROVIDER_UPSTREAM_UNAUTHORIZED
	CodeProviderUpstreamUnavailable  Code = 13013 // PROVIDER_UPSTREAM_UNAVAILABLE
	CodeProviderPublishConflict      Code = 13014 // PROVIDER_PUBLISH_CONFLICT
	CodeProviderNotPublished         Code = 13015 // PROVIDER_NOT_PUBLISHED
	CodeProviderInUse                Code = 13016 // PROVIDER_IN_USE
)

// routing module error codes (feature #49, design D12). The routing
// module owns the routing-group registry (candidates, intent rules),
// the request-time virtual-name resolver and the decision log. The
// block is 13101-13113, the next free block after provider's 130xx;
// 13105 is intentionally unallocated (the design's table skips it).
const (
	CodeRoutingGroupNotFound            Code = 13101 // ROUTING_GROUP_NOT_FOUND
	CodeRoutingGroupNameConflict        Code = 13102 // ROUTING_GROUP_NAME_CONFLICT
	CodeRoutingGroupNameInvalid         Code = 13103 // ROUTING_GROUP_NAME_INVALID
	CodeRoutingGroupCandidateInvalid    Code = 13104 // ROUTING_GROUP_CANDIDATE_INVALID
	CodeRoutingGroupCandidateExists     Code = 13106 // ROUTING_GROUP_CANDIDATE_EXISTS
	CodeRoutingGroupStrategyInvalid     Code = 13107 // ROUTING_GROUP_STRATEGY_INVALID
	CodeRoutingGroupRuleInvalid         Code = 13108 // ROUTING_GROUP_RULE_INVALID
	CodeRoutingGroupNoEligibleCandidate Code = 13109 // ROUTING_GROUP_NO_ELIGIBLE_CANDIDATE
	CodeRoutingGroupDisabled            Code = 13110 // ROUTING_GROUP_DISABLED
	CodeRoutingGroupInUse               Code = 13111 // ROUTING_GROUP_IN_USE
	CodeRoutingGroupRuleExists          Code = 13112 // ROUTING_GROUP_RULE_EXISTS
	CodeRoutingGroupNameReserved        Code = 13113 // ROUTING_GROUP_NAME_RESERVED
)

// optimization module error codes (feature #50, design D9). The
// optimization module owns the cost-optimization rule engine, the
// recommendation store and the dismiss/restore lifecycle. The block is
// 13201-13205, the next free block after routing's 131xx; 13206-13299
// are reserved for future optimization codes.
const (
	CodeRecommendationNotFound             Code = 13201 // RECOMMENDATION_NOT_FOUND
	CodeRecommendationDismissed            Code = 13202 // RECOMMENDATION_DISMISSED
	CodeRecommendationDismissReasonInvalid Code = 13203 // RECOMMENDATION_DISMISS_REASON_INVALID
	CodeRecommendationRestoreInvalid       Code = 13204 // RECOMMENDATION_RESTORE_INVALID
	CodeOptimizationRangeInvalid           Code = 13205 // OPTIMIZATION_RANGE_INVALID
)

// quota module error codes (feature #51, design D4). The block holds
// the org resource-quota failure modes; 13307-13399 are reserved for
// future quota codes. 13301/13304 are rendered by the Inference
// Gateway (429/400) per the pinned contract; the rest surface through
// grpc-gateway as the unified envelope.
const (
	CodeQuotaConcurrencyExceeded  Code = 13301 // QUOTA_CONCURRENCY_EXCEEDED
	CodeQuotaServiceCountExceeded Code = 13302 // QUOTA_SERVICE_COUNT_EXCEEDED
	CodeQuotaBatchJobsExceeded    Code = 13303 // QUOTA_BATCH_JOBS_EXCEEDED
	CodeQuotaOutputTokensExceeded Code = 13304 // QUOTA_OUTPUT_TOKENS_EXCEEDED
	// CodeQuotaInputTokensExceeded is the data-plane prompt-size denial:
	// the gateway's estimated prompt tokens exceed the effective
	// max_input_tokens of the organization, project, user or member tier.
	CodeQuotaInputTokensExceeded Code = 13307 // QUOTA_INPUT_TOKENS_EXCEEDED
	CodeQuotaInvalid             Code = 13305 // QUOTA_INVALID
	CodeQuotaNotFound            Code = 13306 // QUOTA_NOT_FOUND
)

// vgpu module error codes (feature #52, design D4). The block holds
// the vGPU slicing-pool failure modes; 13407-13499 are reserved for
// future vgpu codes. All 134xx codes surface through grpc-gateway as
// the unified envelope; the HAMI contract is verified synthetically.
const (
	CodeVGPUPoolInvalid          Code = 13401 // VGPU_POOL_INVALID
	CodeVGPUSliceTemplateInvalid Code = 13402 // VGPU_SLICE_TEMPLATE_INVALID
	CodeVGPUSliceUnavailable     Code = 13403 // VGPU_SLICE_UNAVAILABLE
	CodeVGPUPoolInUse            Code = 13405 // VGPU_POOL_IN_USE
	CodeVGPUPoolNotFound         Code = 13406 // VGPU_POOL_NOT_FOUND
)

// fault module error codes (feature #53, design D4). The block holds
// the incident-lifecycle failure modes; 13507-13599 are reserved for
// future fault codes. All 135xx codes surface through grpc-gateway as
// the unified envelope; the fault contract is verified synthetically.
const (
	CodeFaultPolicyInvalid    Code = 13502 // FAULT_POLICY_INVALID
	CodeFaultRecoveryInvalid  Code = 13503 // FAULT_RECOVERY_INVALID
	CodeFaultNoActionInFlight Code = 13504 // FAULT_NO_ACTION_IN_FLIGHT
	CodeFaultNotFound         Code = 13506 // FAULT_NOT_FOUND
)

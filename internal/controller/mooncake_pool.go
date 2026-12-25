package controller

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

const (
	mooncakePoolName          = "taas-mooncake"
	mooncakeMasterComponent   = "mooncake-master"
	mooncakeStoreComponent    = "mooncake-store"
	mooncakeMasterRPCPort     = int32(50051)
	mooncakeMetadataHTTPPort  = int32(8080)
	mooncakeMasterMetricsPort = int32(9003)
	mooncakeStoreServicePort  = int32(8081)
)

// SGLangMooncakePoolConfig describes one shared Mooncake Store pool per
// controller namespace. It is intentionally controller-scoped (not
// service-scoped): stopping one model must not destroy cache capacity used by
// other services in the namespace.
type SGLangMooncakePoolConfig struct {
	Enabled                  bool
	Image                    string
	ImagePullPolicy          string
	StoreReplicas            int
	GlobalSegmentSize        string
	Protocol                 string
	DeviceName               string
	EvictionHighWatermark    string
	StoreMemoryRequest       string
	StoreCPURequest          string
	MasterMemoryRequest      string
	MasterCPURequest         string
	EnableDecodeHiCache      bool
	EnableMultiTenants       bool
	TenantQuotaConnectorType string
	TenantQuotaConnectorURI  string
	TenantQuotaBytes         int64
}

func (c SGLangMooncakePoolConfig) normalized() SGLangMooncakePoolConfig {
	if c.ImagePullPolicy == "" {
		c.ImagePullPolicy = string(corev1.PullIfNotPresent)
	}
	if c.StoreReplicas == 0 {
		c.StoreReplicas = 2
	}
	if c.GlobalSegmentSize == "" {
		c.GlobalSegmentSize = "64gb"
	}
	if c.Protocol == "" {
		c.Protocol = "rdma"
	}
	if c.EvictionHighWatermark == "" {
		c.EvictionHighWatermark = "0.95"
	}
	if c.StoreMemoryRequest == "" {
		c.StoreMemoryRequest = "72Gi"
	}
	if c.StoreCPURequest == "" {
		c.StoreCPURequest = "4"
	}
	if c.MasterMemoryRequest == "" {
		c.MasterMemoryRequest = "2Gi"
	}
	if c.MasterCPURequest == "" {
		c.MasterCPURequest = "1"
	}
	c.Image = strings.TrimSpace(c.Image)
	c.Protocol = strings.ToLower(strings.TrimSpace(c.Protocol))
	c.DeviceName = strings.TrimSpace(c.DeviceName)
	c.TenantQuotaConnectorType = strings.ToLower(strings.TrimSpace(c.TenantQuotaConnectorType))
	c.TenantQuotaConnectorURI = strings.TrimSpace(c.TenantQuotaConnectorURI)
	return c
}

func (c SGLangMooncakePoolConfig) validate() error {
	if !c.Enabled {
		return nil
	}
	c = c.normalized()
	if c.Image == "" {
		return errors.New("controller: Mooncake pool is enabled but controller.mooncakePool.image is empty")
	}
	if c.StoreReplicas < 1 || c.StoreReplicas > 100 {
		return errors.New("controller: Mooncake storeReplicas must be between 1 and 100")
	}
	if c.Protocol != "rdma" && c.Protocol != "tcp" {
		return fmt.Errorf("controller: Mooncake protocol must be rdma or tcp, got %q", c.Protocol)
	}
	if c.Protocol == "tcp" && c.DeviceName != "" {
		return errors.New("controller: Mooncake deviceName is only valid when protocol=rdma")
	}
	if c.ImagePullPolicy != string(corev1.PullAlways) && c.ImagePullPolicy != string(corev1.PullIfNotPresent) && c.ImagePullPolicy != string(corev1.PullNever) {
		return fmt.Errorf("controller: invalid Mooncake imagePullPolicy %q", c.ImagePullPolicy)
	}
	if !validMooncakeSize(c.GlobalSegmentSize) {
		return fmt.Errorf("controller: invalid Mooncake globalSegmentSize %q (use e.g. 64gb or 68719476736)", c.GlobalSegmentSize)
	}
	if _, err := strconv.ParseFloat(c.EvictionHighWatermark, 64); err != nil {
		return fmt.Errorf("controller: invalid Mooncake evictionHighWatermarkRatio %q", c.EvictionHighWatermark)
	}
	hwm, _ := strconv.ParseFloat(c.EvictionHighWatermark, 64)
	if math.IsNaN(hwm) || math.IsInf(hwm, 0) || hwm <= 0 || hwm > 1 {
		return errors.New("controller: Mooncake evictionHighWatermarkRatio must be > 0 and <= 1")
	}
	quantities := map[string]resource.Quantity{}
	for name, value := range map[string]string{
		"storeMemoryRequest": c.StoreMemoryRequest, "storeCPURequest": c.StoreCPURequest,
		"masterMemoryRequest": c.MasterMemoryRequest, "masterCPURequest": c.MasterCPURequest,
	} {
		q, err := resource.ParseQuantity(value)
		if err != nil {
			return fmt.Errorf("controller: invalid Mooncake %s %q: %w", name, value, err)
		}
		if q.Cmp(resource.MustParse("0")) <= 0 {
			return fmt.Errorf("controller: Mooncake %s must be positive", name)
		}
		quantities[name] = q
	}
	segment, err := mooncakeSegmentQuantity(c.GlobalSegmentSize)
	if err != nil {
		return err
	}
	storeMemoryRequest := quantities["storeMemoryRequest"]
	if storeMemoryRequest.Cmp(segment) < 0 {
		return fmt.Errorf("controller: Mooncake storeMemoryRequest %s must be at least globalSegmentSize %s", c.StoreMemoryRequest, c.GlobalSegmentSize)
	}
	if c.EnableMultiTenants {
		if c.TenantQuotaConnectorType != "etcd" {
			return errors.New("controller: strict Mooncake multi-tenancy currently requires tenantQuotaConnectorType=etcd")
		}
		if c.TenantQuotaConnectorURI == "" {
			return errors.New("controller: strict Mooncake multi-tenancy requires tenantQuotaConnectorURI")
		}
		if c.TenantQuotaBytes <= 0 {
			return errors.New("controller: strict Mooncake multi-tenancy requires positive tenantQuotaBytes")
		}
	}
	return nil
}

func mooncakeSegmentQuantity(raw string) (resource.Quantity, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	for _, pair := range [][2]string{{"kib", "Ki"}, {"mib", "Mi"}, {"gib", "Gi"}, {"tib", "Ti"}, {"kb", "k"}, {"mb", "M"}, {"gb", "G"}, {"tb", "T"}} {
		if strings.HasSuffix(s, pair[0]) {
			s = strings.TrimSuffix(s, pair[0]) + pair[1]
			break
		}
	}
	q, err := resource.ParseQuantity(s)
	if err != nil {
		return resource.Quantity{}, fmt.Errorf("controller: invalid Mooncake globalSegmentSize %q: %w", raw, err)
	}
	return q, nil
}

func validMooncakeSize(raw string) bool {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return false
	}
	for _, suffix := range []string{"kb", "mb", "gb", "tb", "kib", "mib", "gib", "tib"} {
		s = strings.TrimSuffix(s, suffix)
	}
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return s != "0"
}

func mooncakeMasterServiceName() string     { return dnsName(mooncakePoolName + "-master") }
func mooncakeMasterStatefulSetName() string { return mooncakeMasterServiceName() }
func mooncakeStoreServiceName() string      { return dnsName(mooncakePoolName + "-store") }
func mooncakeStoreStatefulSetName() string  { return mooncakeStoreServiceName() }

func (r *k8sReconciler) ensureSGLangMooncakePool(ctx context.Context) error {
	cfg := r.mooncakePool.normalized()
	if err := cfg.validate(); err != nil {
		return err
	}
	if !cfg.Enabled {
		return nil
	}
	if err := r.applyMooncakeService(ctx, mooncakeMasterService()); err != nil {
		return fmt.Errorf("controller: apply Mooncake master Service: %w", err)
	}
	if err := r.applyMooncakeService(ctx, mooncakeStoreService()); err != nil {
		return fmt.Errorf("controller: apply Mooncake store Service: %w", err)
	}
	if err := r.applyMooncakeStatefulSet(ctx, mooncakeMasterStatefulSet(cfg, r.namespace)); err != nil {
		return fmt.Errorf("controller: apply Mooncake master StatefulSet: %w", err)
	}
	if err := r.applyMooncakeStatefulSet(ctx, mooncakeStoreStatefulSet(cfg)); err != nil {
		return fmt.Errorf("controller: apply Mooncake store StatefulSet: %w", err)
	}
	return nil
}

func mooncakeLabels(component string) map[string]string {
	return map[string]string{
		"app.kubernetes.io/managed-by": "taas-controller",
		"app.kubernetes.io/name":       "mooncake",
		"go-taas.com/component":        component,
	}
}

func mooncakeMasterService() *corev1.Service {
	labels := mooncakeLabels(mooncakeMasterComponent)
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: mooncakeMasterServiceName(), Labels: labels},
		Spec: corev1.ServiceSpec{
			ClusterIP:                "None",
			PublishNotReadyAddresses: true,
			Selector:                 labels,
			Ports: []corev1.ServicePort{
				{Name: "rpc", Port: mooncakeMasterRPCPort, TargetPort: intstrFromInt(mooncakeMasterRPCPort)},
				{Name: "metadata", Port: mooncakeMetadataHTTPPort, TargetPort: intstrFromInt(mooncakeMetadataHTTPPort)},
				{Name: "metrics", Port: mooncakeMasterMetricsPort, TargetPort: intstrFromInt(mooncakeMasterMetricsPort)},
			},
		},
	}
}

func mooncakeStoreService() *corev1.Service {
	labels := mooncakeLabels(mooncakeStoreComponent)
	return &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: mooncakeStoreServiceName(), Labels: labels},
		Spec: corev1.ServiceSpec{
			ClusterIP:                "None",
			PublishNotReadyAddresses: true,
			Selector:                 labels,
			Ports:                    []corev1.ServicePort{{Name: "store", Port: mooncakeStoreServicePort, TargetPort: intstrFromInt(mooncakeStoreServicePort)}},
		},
	}
}

func mooncakeMasterStatefulSet(cfg SGLangMooncakePoolConfig, namespace string) *appsv1.StatefulSet {
	cfg = cfg.normalized()
	labels := mooncakeLabels(mooncakeMasterComponent)
	replicas := int32(1)
	return &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: mooncakeMasterStatefulSetName(), Labels: labels},
		Spec: appsv1.StatefulSetSpec{
			ServiceName: mooncakeMasterServiceName(), Replicas: &replicas,
			PodManagementPolicy: appsv1.OrderedReadyPodManagement,
			Selector:            &metav1.LabelSelector{MatchLabels: labels},
			Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: labels}, Spec: corev1.PodSpec{
				Containers: []corev1.Container{{
					Name: "master", Image: cfg.Image, ImagePullPolicy: corev1.PullPolicy(cfg.ImagePullPolicy),
					Command:        []string{"mooncake_master"},
					Args:           mooncakeMasterArgs(cfg, namespace),
					Env:            []corev1.EnvVar{{Name: "MC_METADATA_CLUSTER_ID", Value: mooncakeClusterID(namespace)}},
					Ports:          []corev1.ContainerPort{{Name: "rpc", ContainerPort: mooncakeMasterRPCPort}, {Name: "metadata", ContainerPort: mooncakeMetadataHTTPPort}, {Name: "metrics", ContainerPort: mooncakeMasterMetricsPort}},
					ReadinessProbe: tcpProbe(mooncakeMasterRPCPort), LivenessProbe: tcpProbe(mooncakeMasterRPCPort),
					Resources: mooncakeResources(cfg.MasterCPURequest, cfg.MasterMemoryRequest),
				}},
			}},
		},
	}
}

func mooncakeStoreStatefulSet(cfg SGLangMooncakePoolConfig) *appsv1.StatefulSet {
	cfg = cfg.normalized()
	labels := mooncakeLabels(mooncakeStoreComponent)
	replicas := int32(cfg.StoreReplicas)
	master := mooncakeMasterServiceName() + "." + "$(POD_NAMESPACE)" + ".svc.cluster.local"
	metadataURL := "http://" + master + ":8080/metadata"
	masterAddress := master + ":50051"
	return &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{Name: mooncakeStoreStatefulSetName(), Labels: labels},
		Spec: appsv1.StatefulSetSpec{
			ServiceName: mooncakeStoreServiceName(), Replicas: &replicas,
			PodManagementPolicy: appsv1.ParallelPodManagement,
			Selector:            &metav1.LabelSelector{MatchLabels: labels},
			Template: corev1.PodTemplateSpec{ObjectMeta: metav1.ObjectMeta{Labels: labels}, Spec: corev1.PodSpec{
				TopologySpreadConstraints: []corev1.TopologySpreadConstraint{{
					MaxSkew: 1, TopologyKey: corev1.LabelHostname, WhenUnsatisfiable: corev1.ScheduleAnyway,
					LabelSelector: &metav1.LabelSelector{MatchLabels: labels},
				}},
				Containers: []corev1.Container{{
					Name: "store", Image: cfg.Image, ImagePullPolicy: corev1.PullPolicy(cfg.ImagePullPolicy),
					Command: []string{"python", "-m", "mooncake.mooncake_store_service", "--port=8081"},
					Ports:   []corev1.ContainerPort{{Name: "store", ContainerPort: mooncakeStoreServicePort}},
					Env: []corev1.EnvVar{
						{Name: "POD_NAMESPACE", ValueFrom: &corev1.EnvVarSource{FieldRef: &corev1.ObjectFieldSelector{FieldPath: "metadata.namespace"}}},
						{Name: "MC_METADATA_CLUSTER_ID", Value: mooncakeClusterID("$(POD_NAMESPACE)")},
						{Name: "MOONCAKE_LOCAL_HOSTNAME", ValueFrom: &corev1.EnvVarSource{FieldRef: &corev1.ObjectFieldSelector{FieldPath: "status.hostIP"}}},
						{Name: "MOONCAKE_TE_META_DATA_SERVER", Value: metadataURL},
						{Name: "MOONCAKE_MASTER", Value: masterAddress},
						{Name: "MOONCAKE_PROTOCOL", Value: cfg.Protocol},
						{Name: "MOONCAKE_GLOBAL_SEGMENT_SIZE", Value: cfg.GlobalSegmentSize},
						{Name: "MOONCAKE_LOCAL_BUFFER_SIZE", Value: "0"},
					},
					ReadinessProbe: tcpProbe(mooncakeStoreServicePort), LivenessProbe: tcpProbe(mooncakeStoreServicePort),
					Resources: mooncakeResources(cfg.StoreCPURequest, cfg.StoreMemoryRequest),
				}},
			}},
		},
	}
}

func mooncakeMasterArgs(cfg SGLangMooncakePoolConfig, namespace string) []string {
	args := []string{
		"--enable_http_metadata_server=true",
		"--http_metadata_server_host=0.0.0.0",
		"--http_metadata_server_port=8080",
		"--enable_metadata_cleanup_on_timeout=true",
		"--cluster_id=" + mooncakeClusterID(namespace),
		"--eviction_high_watermark_ratio=" + cfg.EvictionHighWatermark,
	}
	if cfg.EnableMultiTenants {
		args = append(args, "--enable_multi_tenants=true", "--tenant_quota_connector_type=etcd", "--tenant_quota_connector_uri="+cfg.TenantQuotaConnectorURI)
	}
	return args
}

func mooncakeClusterID(namespace string) string {
	return "go-taas-" + strings.TrimSpace(namespace)
}

func mooncakeTenantID(evt changeEvent) string {
	if id := strings.TrimSpace(evt.OrganizationID); id != "" {
		return id
	}
	return strings.TrimSpace(evt.ServiceID)
}

func validateMooncakeTenantID(id string) error {
	if id == "" || strings.HasPrefix(id, "_") {
		return errors.New("controller: Mooncake tenant ID must be non-empty and must not start with underscore")
	}
	for _, r := range id {
		if r == 0 || r < 0x20 || r == 0x7f {
			return errors.New("controller: Mooncake tenant ID must not contain control characters")
		}
	}
	return nil
}

func (r *k8sReconciler) ensureMooncakeTenantQuota(ctx context.Context, evt changeEvent) error {
	cfg := r.mooncakePool.normalized()
	if !cfg.Enabled || !cfg.EnableMultiTenants {
		return nil
	}
	tenantID := mooncakeTenantID(evt)
	if err := validateMooncakeTenantID(tenantID); err != nil {
		return err
	}
	endpoint := "http://" + mooncakeMasterServiceName() + "." + r.namespace + ".svc.cluster.local:9003/api/v1/tenant_quotas?tenant_id=" + url.QueryEscape(tenantID)
	body, err := json.Marshal(map[string]int64{"requested_quota_bytes": cfg.TenantQuotaBytes})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, endpoint, strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("controller: register Mooncake tenant %q quota: %w", tenantID, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("controller: register Mooncake tenant %q quota: HTTP %d", tenantID, resp.StatusCode)
	}
	var result struct {
		Success bool   `json:"success"`
		Error   string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return fmt.Errorf("controller: decode Mooncake tenant quota response: %w", err)
	}
	if !result.Success {
		return fmt.Errorf("controller: Mooncake rejected tenant %q quota registration: %s", tenantID, result.Error)
	}
	return nil
}

func mooncakeResources(cpu, memory string) corev1.ResourceRequirements {
	requests := corev1.ResourceList{}
	if q, err := resource.ParseQuantity(cpu); err == nil && !q.IsZero() {
		requests[corev1.ResourceCPU] = q
	}
	if q, err := resource.ParseQuantity(memory); err == nil && !q.IsZero() {
		requests[corev1.ResourceMemory] = q
	}
	return corev1.ResourceRequirements{Requests: requests}
}

func tcpProbe(port int32) *corev1.Probe {
	return &corev1.Probe{ProbeHandler: corev1.ProbeHandler{TCPSocket: &corev1.TCPSocketAction{Port: intstrFromInt(port)}}, InitialDelaySeconds: 5, PeriodSeconds: 10, TimeoutSeconds: 2, FailureThreshold: 6}
}

func intstrFromInt(v int32) intstr.IntOrString { return intstr.FromInt(int(v)) }

func (r *k8sReconciler) applyMooncakeService(ctx context.Context, desired *corev1.Service) error {
	client := r.clientset.CoreV1().Services(r.namespace)
	current, err := client.Get(ctx, desired.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = client.Create(ctx, desired, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	if current.Labels["app.kubernetes.io/managed-by"] != "taas-controller" || current.Labels["go-taas.com/component"] != desired.Labels["go-taas.com/component"] {
		return fmt.Errorf("Service %s exists but is not owned by the Go TaaS Mooncake controller", current.Name)
	}
	if current.Spec.ClusterIP != "" && current.Spec.ClusterIP != "None" {
		return fmt.Errorf("Service %s has unexpected ClusterIP %q", current.Name, current.Spec.ClusterIP)
	}
	desired.ResourceVersion = current.ResourceVersion
	desired.Spec.ClusterIP = current.Spec.ClusterIP
	desired.Spec.ClusterIPs = current.Spec.ClusterIPs
	_, err = client.Update(ctx, desired, metav1.UpdateOptions{})
	return err
}

func (r *k8sReconciler) applyMooncakeStatefulSet(ctx context.Context, desired *appsv1.StatefulSet) error {
	client := r.clientset.AppsV1().StatefulSets(r.namespace)
	current, err := client.Get(ctx, desired.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = client.Create(ctx, desired, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}
	if current.Labels["app.kubernetes.io/managed-by"] != "taas-controller" || current.Labels["go-taas.com/component"] != desired.Labels["go-taas.com/component"] {
		return fmt.Errorf("StatefulSet %s exists but is not owned by the Go TaaS Mooncake controller", current.Name)
	}
	desired.ResourceVersion = current.ResourceVersion
	desired.UID = current.UID
	desired.Generation = current.Generation
	desired.CreationTimestamp = current.CreationTimestamp
	desired.ManagedFields = current.ManagedFields
	_, err = client.Update(ctx, desired, metav1.UpdateOptions{})
	return err
}

func (r *k8sReconciler) awaitSGLangMooncakePoolReady(ctx context.Context) error {
	cfg := r.mooncakePool.normalized()
	ctx, cancel := context.WithTimeout(ctx, engineReadyTimeout)
	defer cancel()
	ticker := time.NewTicker(engineProbeInterval)
	defer ticker.Stop()
	for {
		master, err := r.clientset.AppsV1().StatefulSets(r.namespace).Get(ctx, mooncakeMasterStatefulSetName(), metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("controller: get Mooncake master StatefulSet: %w", err)
		}
		store, err := r.clientset.AppsV1().StatefulSets(r.namespace).Get(ctx, mooncakeStoreStatefulSetName(), metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("controller: get Mooncake store StatefulSet: %w", err)
		}
		masterReady := master.Status.ReadyReplicas >= 1
		storeReady := store.Status.ReadyReplicas >= int32(cfg.StoreReplicas)
		if masterReady && storeReady {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("controller: Mooncake pool not ready (master %d/1, store %d/%d): %w", master.Status.ReadyReplicas, store.Status.ReadyReplicas, cfg.StoreReplicas, ctx.Err())
		case <-ticker.C:
		}
	}
}

func (r *k8sReconciler) configureSGLangMooncakeEvent(evt changeEvent, role serveRole) (changeEvent, error) {
	if !r.mooncakePool.Enabled || !isSGLangNativePD(evt) {
		return evt, nil
	}
	cfg := r.mooncakePool.normalized()
	args, _ := evt.argsForRole(role.Name)
	if role.Name == serveRoleDecode && !cfg.EnableDecodeHiCache && strings.TrimSpace(args["hicache-storage-backend"]) == "" {
		return evt, nil
	}
	if backend := strings.TrimSpace(args["hicache-storage-backend"]); backend != "" && backend != "mooncake" {
		return evt, fmt.Errorf("controller: managed Mooncake pool requires %s hicache-storage-backend=mooncake, got %q", role.Name, backend)
	}
	tenantID := ""
	if cfg.EnableMultiTenants {
		tenantID = mooncakeTenantID(evt)
		if err := validateMooncakeTenantID(tenantID); err != nil {
			return evt, err
		}
	}
	extra := map[string]any{
		"master_server_address": mooncakeMasterServiceName() + "." + r.namespace + ".svc.cluster.local:50051",
		"metadata_server":       "http://" + mooncakeMasterServiceName() + "." + r.namespace + ".svc.cluster.local:8080/metadata",
		"global_segment_size":   "0",
		"protocol":              cfg.Protocol,
	}
	if cfg.DeviceName != "" {
		extra["device_name"] = cfg.DeviceName
	}
	if tenantID != "" {
		extra["tenant_id"] = tenantID
	}
	if raw := strings.TrimSpace(args["hicache-storage-backend-extra-config"]); raw != "" {
		var existing map[string]any
		if err := json.Unmarshal([]byte(raw), &existing); err != nil {
			return evt, fmt.Errorf("controller: invalid Mooncake HiCache extra config: %w", err)
		}
		for key, value := range extra {
			if current, ok := existing[key]; ok && fmt.Sprint(current) != fmt.Sprint(value) {
				return evt, fmt.Errorf("controller: Mooncake HiCache extra config %s=%v conflicts with managed pool value %v", key, current, value)
			}
			existing[key] = value
		}
		extra = existing
	}
	encoded, err := json.Marshal(extra)
	if err != nil {
		return evt, err
	}
	roleValues := map[string]string{
		"hicache-storage-backend":              "mooncake",
		"hicache-storage-backend-extra-config": string(encoded),
	}
	if role.Name == serveRoleDecode {
		roleValues["disaggregation-decode-enable-offload-kvcache"] = "flag:true"
	}
	return mergeRoleEngineArgs(evt, role.Name, roleValues), nil
}

func mergeRoleEngineArgs(evt changeEvent, role string, values map[string]string) changeEvent {
	for i := range evt.RoleEngineArgs {
		if evt.RoleEngineArgs[i].Role != role {
			continue
		}
		if evt.RoleEngineArgs[i].EngineArgs == nil {
			evt.RoleEngineArgs[i].EngineArgs = map[string]string{}
		}
		for key, value := range values {
			evt.RoleEngineArgs[i].EngineArgs[key] = value
		}
		return evt
	}
	evt.RoleEngineArgs = append(evt.RoleEngineArgs, roleEngineArgs{Role: role, EngineArgs: values})
	return evt
}

func (r *k8sReconciler) mooncakeEngineEnv(evt changeEvent) []corev1.EnvVar {
	cfg := r.mooncakePool.normalized()
	tenantID := ""
	if cfg.EnableMultiTenants {
		tenantID = mooncakeTenantID(evt)
	}
	vars := []corev1.EnvVar{
		{Name: "MOONCAKE_LOCAL_HOSTNAME", ValueFrom: &corev1.EnvVarSource{FieldRef: &corev1.ObjectFieldSelector{FieldPath: "status.hostIP"}}},
		{Name: "MOONCAKE_MASTER", Value: mooncakeMasterServiceName() + "." + r.namespace + ".svc.cluster.local:50051"},
		{Name: "MOONCAKE_TE_META_DATA_SERVER", Value: "http://" + mooncakeMasterServiceName() + "." + r.namespace + ".svc.cluster.local:8080/metadata"},
		{Name: "MOONCAKE_PROTOCOL", Value: cfg.Protocol},
		{Name: "MOONCAKE_GLOBAL_SEGMENT_SIZE", Value: "0"},
	}
	if cfg.DeviceName != "" {
		vars = append(vars, corev1.EnvVar{Name: "MOONCAKE_DEVICE", Value: cfg.DeviceName})
	}
	if tenantID != "" {
		vars = append(vars, corev1.EnvVar{Name: "MOONCAKE_TENANT_ID", Value: tenantID})
	}
	return vars
}

func mergeEnvVars(existing, additions []corev1.EnvVar) []corev1.EnvVar {
	byName := make(map[string]corev1.EnvVar, len(existing)+len(additions))
	for _, item := range existing {
		byName[item.Name] = item
	}
	for _, item := range additions {
		byName[item.Name] = item
	}
	out := make([]corev1.EnvVar, 0, len(byName))
	for _, item := range byName {
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (r *k8sReconciler) validateMooncakeForSGLang(evt changeEvent) error {
	if !r.mooncakePool.Enabled || !isSGLangNativePD(evt) {
		return nil
	}
	if err := r.mooncakePool.validate(); err != nil {
		return err
	}
	for _, role := range []string{serveRolePrefill, serveRoleDecode} {
		args, _ := evt.argsForRole(role)
		if backend := strings.TrimSpace(args["hicache-storage-backend"]); backend != "" && backend != "mooncake" {
			return fmt.Errorf("controller: managed Mooncake pool conflicts with %s HiCache backend %q", role, backend)
		}
		if _, err := r.configureSGLangMooncakeEvent(evt, serveRole{Name: role}); err != nil {
			return err
		}
	}
	return nil
}

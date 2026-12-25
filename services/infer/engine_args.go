package infer

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"gorm.io/datatypes"

	apierrors "github.com/go-taas/go-taas/pkg/errors"
	inferv1 "github.com/go-taas/go-taas/proto/taas/infer/v1"
)

// Serving-engine parameter handling (feature: engine parameters). The
// console offers the common flags of the chosen engine and lets the
// operator add the rest by hand; the controller turns the stored map into
// the container command line.

const (
	// maxEngineArgs bounds one service's parameter count. A form that
	// offers ~30 flags plus custom rows is far below it; the bound exists
	// so a script cannot build an unbounded command line.
	maxEngineArgs = 64
	// maxEngineArgLen bounds one flag name and one value.
	maxEngineArgLen = 512
	// maxExtraArgs bounds the free-form argument list.
	maxExtraArgs = 64
)

// engineArgNamePattern accepts an engine flag without its leading dashes:
// lowercase letters, digits, hyphens and underscores ("max-model-len",
// "enable_prefix_caching").
var engineArgNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,127}$`)

// normalizeEngineArgs validates the engine parameter map and returns it as
// the JSON the service stores. A nil/empty map stores {}.
func normalizeEngineArgs(args map[string]string) (datatypes.JSON, error) {
	if len(args) > maxEngineArgs {
		return nil, apierrors.Newf(apierrors.CodeInferEngineArgsInvalid,
			"infer: at most %d engine arguments are allowed", maxEngineArgs)
	}
	out := make(map[string]string, len(args))
	for rawName, rawValue := range args {
		name := strings.TrimSpace(rawName)
		value := strings.TrimSpace(rawValue)
		if !engineArgNamePattern.MatchString(name) {
			return nil, apierrors.Newf(apierrors.CodeInferEngineArgsInvalid,
				"infer: engine argument %q must be lowercase letters, digits, hyphens or underscores", rawName)
		}
		if len(value) > maxEngineArgLen {
			return nil, apierrors.Newf(apierrors.CodeInferEngineArgsInvalid,
				"infer: engine argument %q is longer than %d characters", name, maxEngineArgLen)
		}
		if value == "" {
			continue
		}
		out[name] = value
	}
	if len(out) == 0 {
		return datatypes.JSON("{}"), nil
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		return nil, apierrors.New(apierrors.CodeInferEngineArgsInvalid)
	}
	return datatypes.JSON(encoded), nil
}

// normalizeExtraArgs validates the free-form argument list and returns it
// as the JSON the service stores. A nil/empty list stores [].
func normalizeExtraArgs(args []string) (datatypes.JSON, error) {
	if len(args) > maxExtraArgs {
		return nil, apierrors.Newf(apierrors.CodeInferEngineArgsInvalid,
			"infer: at most %d extra arguments are allowed", maxExtraArgs)
	}
	out := make([]string, 0, len(args))
	for _, raw := range args {
		arg := strings.TrimSpace(raw)
		if arg == "" {
			continue
		}
		if len(arg) > maxEngineArgLen {
			return nil, apierrors.Newf(apierrors.CodeInferEngineArgsInvalid,
				"infer: extra argument %q is longer than %d characters", arg, maxEngineArgLen)
		}
		if strings.ContainsAny(arg, "\n\r") {
			return nil, apierrors.New(apierrors.CodeInferEngineArgsInvalid)
		}
		out = append(out, arg)
	}
	if len(out) == 0 {
		return datatypes.JSON("[]"), nil
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		return nil, apierrors.New(apierrors.CodeInferEngineArgsInvalid)
	}
	return datatypes.JSON(encoded), nil
}

// EngineArgsMap decodes the stored engine parameters into the map the
// change event carries. A malformed or absent column yields nil.
func EngineArgsMap(stored datatypes.JSON) map[string]string {
	if len(stored) == 0 {
		return nil
	}
	out := map[string]string{}
	if err := json.Unmarshal(stored, &out); err != nil || len(out) == 0 {
		return nil
	}
	return out
}

// ExtraArgsList decodes the stored extra arguments. A malformed or absent
// column yields nil.
func ExtraArgsList(stored datatypes.JSON) []string {
	if len(stored) == 0 {
		return nil
	}
	var out []string
	if err := json.Unmarshal(stored, &out); err != nil || len(out) == 0 {
		return nil
	}
	return out
}

// RoleEngineArgs is one role's engine parameters. A role entry overrides the
// shared engine_args for that role only, so a PD service can tune prefill and
// decode independently (different memory fractions, sequence limits, ...).
type RoleEngineArgs struct {
	// Role is "worker" (single node and multi-machine), "prefill" or
	// "decode".
	Role string `json:"role"`
	// EngineArgs are the role's flags, keyed by flag name without dashes.
	EngineArgs map[string]string `json:"engine_args,omitempty"`
	// ExtraArgs are the role's free-form arguments.
	ExtraArgs []string `json:"extra_args,omitempty"`
	// Env are the role's environment-variable overrides. A name present
	// here replaces the shared env value for this role only.
	Env map[string]string `json:"env,omitempty"`
}

// roleNames is the closed set of roles a per-role override may name: the
// storm's roles. An unknown name is a client bug, not a request to ignore.
var roleNames = map[string]bool{"worker": true, "prefill": true, "decode": true}

// normalizeRoleEngineArgs validates the per-role overrides and returns them as
// the JSON the service stores. An empty list stores [].
func normalizeRoleEngineArgs(roles []*inferv1.RoleEngineArgs) (datatypes.JSON, error) {
	if len(roles) == 0 {
		return datatypes.JSON("[]"), nil
	}
	out := make([]RoleEngineArgs, 0, len(roles))
	seen := make(map[string]bool, len(roles))
	for _, raw := range roles {
		if raw == nil {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(raw.GetRole()))
		if !roleNames[role] {
			return nil, apierrors.Newf(apierrors.CodeInferEngineArgsInvalid,
				"infer: unknown role %q; use worker, prefill or decode", raw.GetRole())
		}
		if seen[role] {
			return nil, apierrors.Newf(apierrors.CodeInferEngineArgsInvalid,
				"infer: role %q is given twice", role)
		}
		seen[role] = true
		engineArgs, err := normalizeEngineArgs(raw.GetEngineArgs())
		if err != nil {
			return nil, err
		}
		extraArgs, err := normalizeExtraArgs(raw.GetExtraArgs())
		if err != nil {
			return nil, err
		}
		storedEnv, err := normalizeEnv(raw.GetEnv())
		if err != nil {
			return nil, err
		}
		entry := RoleEngineArgs{
			Role:       role,
			EngineArgs: EngineArgsMap(engineArgs),
			ExtraArgs:  ExtraArgsList(extraArgs),
			Env:        EnvMap(storedEnv),
		}
		// An override with nothing in it is the same as no override.
		if len(entry.EngineArgs) == 0 && len(entry.ExtraArgs) == 0 && len(entry.Env) == 0 {
			continue
		}
		out = append(out, entry)
	}
	if len(out) == 0 {
		return datatypes.JSON("[]"), nil
	}
	encoded, err := json.Marshal(out)
	if err != nil {
		return nil, apierrors.New(apierrors.CodeInferEngineArgsInvalid)
	}
	return datatypes.JSON(encoded), nil
}

// RoleEngineArgsList decodes the stored per-role overrides. A malformed or
// absent column yields nil.
func RoleEngineArgsList(stored datatypes.JSON) []RoleEngineArgs {
	if len(stored) == 0 {
		return nil
	}
	var out []RoleEngineArgs
	if err := json.Unmarshal(stored, &out); err != nil || len(out) == 0 {
		return nil
	}
	return out
}

// validateSGLangPDParallelism validates role-local TP/PP overrides before the
// desired state is persisted. The controller repeats this check at reconcile
// time because broker events can also be produced by older publishers.
func validateSGLangPDParallelism(engine, topology string, globalTP, globalPP, gpuPerPod int, sharedExtra []string, sharedStored, roleStored datatypes.JSON) error {
	if !strings.EqualFold(engine, "sglang") || topology != TopologyPD {
		return nil
	}
	if globalTP < 1 {
		globalTP = 1
	}
	if globalPP < 1 {
		globalPP = 1
	}
	if gpuPerPod < 1 {
		gpuPerPod = 1
	}
	shared := EngineArgsMap(sharedStored)
	roles := RoleEngineArgsList(roleStored)
	for _, role := range roles {
		if role.Role == "worker" {
			return apierrors.Newf(apierrors.CodeInferEngineArgsInvalid, "infer: SGLang PD uses prefill/decode role overrides; worker role is not valid")
		}
	}
	roleMap := make(map[string]map[string]string, len(roles))
	roleExtra := make(map[string][]string, len(roles))
	for _, role := range roles {
		roleMap[role.Role] = role.EngineArgs
		roleExtra[role.Role] = role.ExtraArgs
	}
	backendFor := func(role string) string {
		value := strings.TrimSpace(shared["disaggregation-transfer-backend"])
		if override := strings.TrimSpace(roleMap[role]["disaggregation-transfer-backend"]); override != "" {
			value = override
		}
		if value == "" {
			value = "nixl"
		}
		return value
	}
	prefillBackend, decodeBackend := backendFor("prefill"), backendFor("decode")
	if prefillBackend != decodeBackend {
		return apierrors.Newf(apierrors.CodeInferTopologyInvalid, "infer: SGLang prefill and decode must use the same disaggregation transfer backend (%s != %s)", prefillBackend, decodeBackend)
	}
	switch prefillBackend {
	case "nixl", "mooncake", "mooncake_tcp", "mori", "ascend":
	default:
		return apierrors.Newf(apierrors.CodeInferTopologyInvalid, "infer: unsupported SGLang PD transfer backend %q", prefillBackend)
	}
	roleParallelism := map[string][2]int{}
	effectiveArgs := map[string]map[string]string{}
	for _, role := range []string{"prefill", "decode"} {
		args := make(map[string]string, len(shared)+len(roleMap[role]))
		for k, v := range shared {
			args[k] = v
		}
		for k, v := range roleMap[role] {
			args[k] = v
		}
		effectiveArgs[role] = args
		for _, raw := range append(append([]string(nil), sharedExtra...), roleExtra[role]...) {
			flag := strings.TrimLeft(strings.SplitN(strings.TrimSpace(raw), "=", 2)[0], "-")
			if flag == "tp-size" || flag == "pp-size" || flag == "disaggregation-transfer-backend" || flag == "disaggregation-mode" || flag == "disaggregation-bootstrap-port" || flag == "nnodes" || flag == "node-rank" || flag == "dist-init-addr" || flag == "port" || flag == "host" || flag == "served-model-name" || flag == "enable-hierarchical-cache" || strings.HasPrefix(flag, "hicache-") || flag == "disaggregation-decode-enable-offload-kvcache" || flag == "disaggregation-decode-allocation-policy" {
				return apierrors.Newf(apierrors.CodeInferEngineArgsInvalid, "infer: SGLang %s flag --%s must be set through engine_args, not extra_args", role, flag)
			}
		}
		for _, reserved := range []string{"nnodes", "node-rank", "dist-init-addr", "host", "served-model-name"} {
			if _, ok := args[reserved]; ok {
				return apierrors.Newf(apierrors.CodeInferEngineArgsInvalid, "infer: SGLang %s flag --%s is managed by the native PD controller", role, reserved)
			}
		}
		if raw := strings.TrimSpace(args["port"]); raw != "" && raw != "8000" {
			return apierrors.Newf(apierrors.CodeInferEngineArgsInvalid, "infer: SGLang %s port is fixed at 8000 for native PD routing", role)
		}
		if mode := strings.TrimSpace(args["disaggregation-mode"]); mode != "" && mode != role {
			return apierrors.Newf(apierrors.CodeInferEngineArgsInvalid, "infer: SGLang %s cannot set disaggregation-mode=%s", role, mode)
		}
		if raw, ok := args["disaggregation-bootstrap-port"]; ok {
			if role != "prefill" {
				return apierrors.Newf(apierrors.CodeInferEngineArgsInvalid, "infer: disaggregation-bootstrap-port is a Prefill-only flag")
			}
			port, err := strconv.Atoi(strings.TrimSpace(raw))
			if err != nil || port < 1 || port > 65535 {
				return apierrors.Newf(apierrors.CodeInferEngineArgsInvalid, "infer: invalid SGLang disaggregation-bootstrap-port %q", raw)
			}
		}
		tp, pp := globalTP, globalPP
		for flag, target := range map[string]*int{"tp-size": &tp, "pp-size": &pp} {
			if raw, ok := args[flag]; ok {
				v, err := strconv.Atoi(strings.TrimSpace(raw))
				if err != nil || v < 1 || v > maxParallelSize {
					return apierrors.Newf(apierrors.CodeInferTopologyInvalid, "infer: SGLang %s %s must be 1-%d", role, flag, maxParallelSize)
				}
				*target = v
			}
		}
		devices := tp * pp
		if devices > maxParallelSize*maxParallelSize || devices < gpuPerPod || devices%gpuPerPod != 0 {
			return apierrors.Newf(apierrors.CodeInferTopologyInvalid, "infer: SGLang %s TP×PP (%d×%d=%d) must be divisible by gpu_per_pod (%d) and provide at least one pod", role, tp, pp, devices, gpuPerPod)
		}
		if devices/gpuPerPod > maxPodsPerReplica {
			return apierrors.Newf(apierrors.CodeInferTopologyInvalid, "infer: SGLang %s role may span at most %d pods", role, maxPodsPerReplica)
		}
		roleParallelism[role] = [2]int{tp, pp}
		if backend := strings.TrimSpace(args["hicache-storage-backend"]); backend != "" {
			switch backend {
			case "file", "fast_file", "mooncake", "hf3fs", "nixl", "aibrix", "dynamic":
			default:
				return apierrors.Newf(apierrors.CodeInferTopologyInvalid, "infer: unsupported SGLang HiCache L3 backend %q", backend)
			}
			if enabled, ok := args["enable-hierarchical-cache"]; ok && (enabled == "flag:false" || enabled == "false" || enabled == "0") {
				return apierrors.Newf(apierrors.CodeInferTopologyInvalid, "infer: hicache-storage-backend requires enable-hierarchical-cache")
			}
		}
		if raw := strings.TrimSpace(args["hicache-storage-backend-extra-config"]); raw != "" {
			var cfg map[string]any
			if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
				return apierrors.Newf(apierrors.CodeInferEngineArgsInvalid, "infer: hicache-storage-backend-extra-config must be JSON")
			}
		}
	}
	prefillCacheBackend := strings.TrimSpace(effectiveArgs["prefill"]["hicache-storage-backend"])
	decodeCacheBackend := strings.TrimSpace(effectiveArgs["decode"]["hicache-storage-backend"])
	decodeHiCache := false
	for flag := range effectiveArgs["decode"] {
		if flag == "enable-hierarchical-cache" || strings.HasPrefix(flag, "hicache-") {
			decodeHiCache = true
			break
		}
	}
	if _, ok := effectiveArgs["prefill"]["disaggregation-decode-enable-offload-kvcache"]; ok {
		return apierrors.Newf(apierrors.CodeInferEngineArgsInvalid, "infer: disaggregation-decode-enable-offload-kvcache is a Decode-only flag")
	}
	decodeOffload := false
	if value, ok := effectiveArgs["decode"]["disaggregation-decode-enable-offload-kvcache"]; ok && value != "flag:false" && value != "false" && value != "0" {
		decodeOffload = true
	}
	if decodeHiCache && (!decodeOffload || decodeCacheBackend == "" || prefillCacheBackend == "" || decodeCacheBackend != prefillCacheBackend) {
		return apierrors.Newf(apierrors.CodeInferTopologyInvalid, "infer: Decode HiCache requires disaggregation-decode-enable-offload-kvcache and the same hicache-storage-backend on Prefill and Decode")
	}
	if decodeOffload && !decodeHiCache {
		return apierrors.Newf(apierrors.CodeInferTopologyInvalid, "infer: disaggregation-decode-enable-offload-kvcache requires HiCache storage backend on both roles")
	}
	if decodeHiCache {
		policy := strings.TrimSpace(effectiveArgs["decode"]["disaggregation-decode-allocation-policy"])
		if policy == "prefill_start" || policy == "prefill_complete" {
			return apierrors.Newf(apierrors.CodeInferTopologyInvalid, "infer: current SGLang decode allocation policy does not support Decode HiCache")
		}
	}
	if roleParallelism["decode"][1] != 1 {
		return apierrors.Newf(apierrors.CodeInferTopologyInvalid, "infer: current SGLang PD runtime requires decode pp-size=1")
	}
	if roleParallelism["prefill"][1] > 1 && prefillBackend != "mooncake" {
		return apierrors.Newf(apierrors.CodeInferTopologyInvalid, "infer: SGLang prefill pp-size>1 currently requires Mooncake PD transfer")
	}
	return nil
}

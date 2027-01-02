// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/ayode-institute/klipspringer/internal/artifact"
	"github.com/ayode-institute/klipspringer/internal/assets"
	"github.com/ayode-institute/klipspringer/internal/capture"
	"github.com/ayode-institute/klipspringer/internal/cli"
	"github.com/ayode-institute/klipspringer/internal/collector"
	"github.com/ayode-institute/klipspringer/internal/configuration"
	"github.com/ayode-institute/klipspringer/internal/instructions"
	"github.com/ayode-institute/klipspringer/internal/process"
	"github.com/ayode-institute/klipspringer/internal/redact"
	"github.com/ayode-institute/klipspringer/internal/reviewproxy"
	"github.com/ayode-institute/klipspringer/internal/runstore"
	"github.com/ayode-institute/klipspringer/owned"
	"github.com/ayode-institute/klipspringer/rawjson"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const SupportedOpenCode = "2.7.0"

// acceptsOpenCodeVersion admits only the exact supported OpenCode version. The
// version output is an implementation detail of the runtime CLI, so the launch
// and capture paths share this single predicate.
func acceptsOpenCodeVersion(output string) bool {
	return strings.TrimSpace(output) == "opencode v"+SupportedOpenCode
}

// The gateway's record sink is this run's collector. The path is the receiver's
// public route and the token travels as an environment NAME, so the gateway is
// told where to post and which variable holds the credential — never the
// credential itself.
const (
	blesbokEventsPath         = "/blesbok-events"
	collectorTokenEnvironment = "KLIP_COLLECTOR_TOKEN"
	// agentTokenEnvironment names the control credential that may declare the
	// agent identity. It is separate from the gateway token because OpenCode
	// holds the gateway token: the agent must not be able to declare a process.
	agentTokenEnvironment = "KLIP_AGENT_TOKEN"
	// agentDeclarationPath is the gateway route that accepts the deferred pid.
	agentDeclarationPath = "/v1/agent"
)

// gatewaySinkArguments names the collector as the gateway's record sink. The
// gateway treats the sink as optional and its failure as non-fatal, so a run
// whose collector is not up yet still serves; the posting is retried and, if it
// stays failed, reported through SinkError without touching the request.
func gatewaySinkArguments(endpoint string) []string {
	// The sink is ON. The defect that made OFF the safe default was a format
	// mismatch: the gateway's record line carries numbers, the collector decoded it
	// with encoding/json — which yields float64 — and the redactor accepts only
	// nil, bool, string, json.Number, map and slice, so every record was refused
	// and stored as a gap while the batch was still answered 202. The collector now
	// decodes with the raw-JSON value model; measured over 10,952 real records from
	// a live run: 10,952 refused before, 0 after.
	//
	// `KLIP_DISABLE_RECORD_SINK` survives only as an emergency switch. Using it
	// makes the run's record set incomplete, so it is a loss to state, not a
	// configuration to prefer.
	if os.Getenv("KLIP_DISABLE_RECORD_SINK") != "" {
		return nil
	}
	return []string{"-record-sink", endpoint + blesbokEventsPath, "-record-sink-token-env", collectorTokenEnvironment}
}

// agentLogArguments names the per-agent identity the gateway publishes. The pid
// is deliberately absent: the gateway starts CLOSED and accepts the process
// identity only after the agent exists, from the launcher's control credential.
// An observer claims a slot scoped to its instance, so it can log beside the
// worker on the same leaf.
func agentLogArguments(leaf, issueRef, readyFile, instance, step, tokenEnv, agent string, observer bool) []string {
	args := []string{
		"-agent-leaf", leaf,
		"-agent-issue-ref", issueRef,
		"-agent-instance", instance,
		"-agent-step", step,
		"-agent-role", agent,
		"-agent-token-env", tokenEnv,
	}
	// The readiness document is the external supervisor's control handle. It is
	// recorded only when the launcher wrote one; an instance without it is still
	// logged, but it cannot be steered from its leaf alone.
	if readyFile != "" {
		args = append(args, "-agent-ready-file", readyFile)
	}
	if observer {
		args = append(args, "-agent-observer")
	}
	return args
}

// issueRefPattern is the canonical issue address every row carries:
// `owner/repository#number`.
var issueRefPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+#[1-9][0-9]*$`)

// agentLogAddress applies the launch-time address rule: every run serves one
// issue, and the canonical issue is part of that address. A run without one
// would publish rows that cannot be attributed, so the hole is refused rather
// than silently left open; Blesbok refuses the same launch at initialization.
func agentLogAddress(leaf, issueRef, step string) error {
	if strings.TrimSpace(leaf) == "" {
		return errors.New("--registry-leaf is required: a run serves one issue")
	}
	if strings.TrimSpace(issueRef) == "" {
		return errors.New("--issue-ref is required: every row names its issue as owner/repository#number")
	}
	if !issueRefPattern.MatchString(issueRef) {
		return fmt.Errorf("--issue-ref %q must be owner/repository#number", issueRef)
	}
	if strings.TrimSpace(step) == "" {
		return errors.New("--step is required with --registry-leaf")
	}
	return nil
}

// declareAgent opens the gateway gate. It names the process exactly as the
// guardian reported it: pid, /proc start ticks and boot id. The control token is
// the launcher's, not the gateway token OpenCode holds.
func declareAgent(ctx context.Context, gateway, token string, identity owned.Identity) error {
	if identity.PID <= 0 || identity.TicksSinceBoot == "" || identity.BootID == "" {
		return ErrOperation
	}
	_, err := api(ctx, gateway, agentDeclarationPath, "Bearer "+token, map[string]any{
		"version":     1,
		"pid":         identity.PID,
		"start_ticks": identity.TicksSinceBoot,
		"boot_id":     identity.BootID,
	})
	return err
}

var runtimeURL = regexp.MustCompile(`http://127\.0\.0\.1:[0-9]+`)

func secret(name string) (string, error) {
	if s := os.Getenv(name); s != "" {
		return s, nil
	}
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	return hex.EncodeToString(b), nil
}
func number(v any) (int64, error) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, ErrOperation
	}
	return strconv.ParseInt(string(n), 10, 64)
}

// attributionHeaders is the slot-to-header mapping the gateway is told to read.
// The names live here, once: blesbok holds none of them, and the plugin receives
// the same list through KLIP_ATTRIBUTION_HEADERS rather than hard-coding names.
var attributionHeaders = [][2]string{
	{"issue", "X-Modelrouter-Issue"},
	{"entry-point", "X-Modelrouter-Entry-Point"},
	{"work-path", "X-Modelrouter-Work-Path"},
	{"run", "X-Modelrouter-Run"},
}

// attributionHeaderMapping renders the mapping for the plugin, which reads a
// value out of KLIP_ATTRIBUTION_<SLOT> for each declared slot.
func attributionHeaderMapping() string {
	pairs := make([]string, 0, len(attributionHeaders))
	for _, header := range attributionHeaders {
		pairs = append(pairs, header[0]+"="+header[1])
	}
	return strings.Join(pairs, ",")
}

// attributionHeaderArgs renders the same mapping for the gateway's argv.
func attributionHeaderArgs(argv []string) []string {
	for _, header := range attributionHeaders {
		argv = append(argv, "-attribution-header", header[0]+"="+header[1])
	}
	return argv
}

// attributionRunValue is the run identity an MCP server verifies: the route run
// Hartebeest exports as KLIP_ATTRIBUTION_RUN, which is the lease holder's run.
// The launch's attribution_run_id is the agent run the model gateway records, so
// it is only the fallback when no route run was exported.
func attributionRunValue(agentRun string) string {
	if routeRun := strings.TrimSpace(os.Getenv("KLIP_ATTRIBUTION_RUN")); routeRun != "" {
		return routeRun
	}
	return strings.TrimSpace(agentRun)
}

// attributionHeaderValues renders the attribution slots as the HTTP headers a
// protected MCP server verifies. It uses the same mapping as the gateway and the
// plugin, so an MCP connection carries the identity the lease gate compares with
// the lease subject, and a header rename cannot leave one side behind.
func attributionHeaderValues(issue, entryPoint, workPath, run string) map[string]string {
	values := map[string]string{
		"issue":       issue,
		"entry-point": entryPoint,
		"work-path":   workPath,
		"run":         run,
	}
	headers := make(map[string]string, len(attributionHeaders))
	for _, header := range attributionHeaders {
		if value := strings.TrimSpace(values[header[0]]); value != "" {
			headers[header[1]] = value
		}
	}
	return headers
}

// runMCPAllowlist resolves the selected role's MCP allowlist. A supplied
// --mcp-allowlist document is authoritative; without it Klipspringer retains
// the legacy configuration lookup, which yields no tools for the mcp-free
// projection Hartebeest passes today.
func runMCPAllowlist(ctx context.Context, a cli.Args, cfg map[string]any, role string) ([]mcpAllowlist, error) {
	if path := a.String("mcp_allowlist"); path != "" {
		resolved, e := absolute(path)
		if e != nil {
			return nil, e
		}
		value, e := readJSON(ctx, resolved, 4<<20)
		if e != nil {
			return nil, fmt.Errorf("mcp allowlist: %w", e)
		}
		entries, e := parseMCPAllowlistDocument(value, role)
		if e != nil {
			return nil, e
		}
		return entries, nil
	}
	return roleMCPAllowlist(cfg, role)
}

func Run(ctx context.Context, a cli.Args) (result error) {
	// Watch the declared parent from the earliest point of setup: a run whose
	// launcher died must not keep its gateway claim or owned tree alive through a
	// slow MCP build or session start.
	if a.Int("parent_pid") != 0 {
		parent, parentErr := owned.ReadIdentity(int(a.Int("parent_pid")))
		if parentErr != nil {
			return parentErr
		}
		watched, cancelWatch := context.WithCancel(ctx)
		defer cancelWatch()
		ctx = watched
		go watchLaunchParent(ctx, cancelWatch, parent, 200*time.Millisecond)
	}
	reviewID, reviewSegmentID, bindingError := reviewBinding(a)
	if bindingError != nil {
		return bindingError
	}
	if a.String("ready_file") != "" {
		if e := clearReady(a.String("ready_file")); e != nil {
			return e
		}
	}
	// The agent log is addressed by the leaf, the canonical issue and the step. A
	// run without an address would publish no per-agent records; it is refused
	// here before any run state or process exists.
	leaf := strings.TrimSpace(a.String("registry_leaf"))
	issueRef := strings.TrimSpace(a.String("issue_ref"))
	step := a.String("step")
	if agentLogErr := agentLogAddress(leaf, issueRef, step); agentLogErr != nil {
		return agentLogErr
	}
	workspace, e := absolute(projectDirectory(a))
	if e != nil {
		return e
	}
	if _, e = runstore.CanonicalDirectory(workspace); e != nil {
		return e
	}
	state, e := absolute(a.String("state_root"))
	if e != nil {
		return e
	}
	mount, e := absolute(a.String("sassaby_root"))
	if e != nil {
		return e
	}
	if !filepath.IsAbs(leaf) || filepath.Clean(leaf) != leaf {
		return errors.New("--registry-leaf must be a clean absolute path")
	}
	if leaf == mount || !within(leaf, mount) {
		return errors.New("--registry-leaf must lie inside --sassaby-root")
	}
	layout, e := storageLayoutFor(a, leaf)
	if e != nil {
		return e
	}
	if layout.Enabled {
		if e = owned.EnsurePrivate(layout.StateDir); e != nil {
			return e
		}
	}
	inputs, e := configuration.SnapshotInputs(ctx, a)
	if e != nil {
		return e
	}
	configPath, e := absolute(a.String("config"))
	if e != nil {
		return e
	}
	configValue, e := rawjson.Decode([]byte(inputs["config"].Text))
	cfg, configOK := configValue.(map[string]any)
	if e != nil || !configOK {
		return ErrOperation
	}
	manifestPath, e := absolute(a.String("instructions"))
	if e != nil {
		return e
	}
	manifestValue, e := rawjson.Decode([]byte(inputs["instructions"].Text))
	manifest, manifestOK := manifestValue.(map[string]any)
	if e != nil || !manifestOK {
		return ErrOperation
	}
	role, e := stringField(manifest, "role")
	if e != nil {
		return e
	}
	providers, e := nested(cfg, "providers")
	if e != nil {
		return e
	}
	secretNames := map[string]bool{}
	// The control credential reaches the gateway only, never OpenCode, and its
	// name is redacted from everything this run persists.
	secretNames[agentTokenEnvironment] = true
	for _, name := range strings.Split(a.String("redact_env"), ",") {
		if name != "" {
			secretNames[name] = true
		}
	}
	for key, value := range envMap() {
		if redact.EnvironmentSecret(key, value) {
			secretNames[key] = true
		}
	}
	for _, value := range providers {
		provider, e := mapping(value)
		if e != nil {
			return e
		}
		name, e := stringField(provider, "api_key_env")
		if e != nil {
			return e
		}
		secretNames[name] = true
		if a.Bool("offline_test") {
			base, e := stringField(provider, "base_url")
			if e != nil {
				return e
			}
			u, e := url.Parse(base)
			if e != nil || (u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" && u.Hostname() != "::1") {
				return ErrOperation
			}
		}
	}
	gatewayToken, e := secret("KLIP_GATEWAY_TOKEN")
	if e != nil {
		return e
	}
	collectorToken, e := secret(collectorTokenEnvironment)
	if e != nil {
		return e
	}
	password, e := secret("KLIP_OPENCODE_PASSWORD")
	if e != nil {
		return e
	}
	agentToken, e := secret(agentTokenEnvironment)
	if e != nil {
		return e
	}
	secrets := []string{gatewayToken, collectorToken, password, "opencode:" + password}
	if agentToken != "" {
		secrets = append(secrets, agentToken)
	}
	names := []string{}
	for name := range secretNames {
		names = append(names, name)
		if s := os.Getenv(name); s != "" {
			secrets = append(secrets, s)
		}
	}
	sort.Strings(names)
	sanitizer := redact.NewRedactor(secrets)
	defer func() {
		if result != nil {
			result = errors.New(string(sanitizer.Bytes([]byte(result.Error()))))
		}
	}()
	shellPolicyValue, e := loadShellPolicy(defaultShellLimitsPath())
	if e != nil {
		return e
	}
	run, e := runstore.Create(state, role, sanitizer)
	if e != nil {
		return e
	}
	defer func() { result = errors.Join(result, run.Close()) }()
	logDir := ""
	if layout.Enabled {
		logDir = layout.LogDirFor(run.ID)
		if e = owned.EnsurePrivate(logDir); e != nil {
			return e
		}
	}
	defer func() {
		if result != nil {
			_, err := run.Store.Emit("run.failed", map[string]any{"error": result.Error()}, "run.failed")
			result = errors.Join(result, err)
			if a.String("ready_file") != "" {
				result = errors.Join(result, clearReady(a.String("ready_file")))
			}
		}
	}()
	configurationReference, acceptedConfiguration, e := configuration.Accept(ctx, run, a, inputs, sanitizer)
	if e != nil {
		return e
	}
	tmpRoot, e := resolveTmpRoot(a.String("tmpdir_root"))
	if e != nil {
		return e
	}
	sweepStaleScratch(tmpRoot)
	if e = diskGuard(tmpRoot); e != nil {
		return e
	}
	working, e := os.MkdirTemp(tmpRoot, scratchPrefix)
	if e != nil {
		return e
	}
	pauseFile := filepath.Join(working, "pause")
	if e = os.WriteFile(filepath.Join(working, "owner"), []byte(strconv.Itoa(os.Getpid())), 0o600); e != nil {
		return e
	}
	workingDirectory, e := owned.OpenDirectory(working)
	if e != nil {
		return e
	}
	defer func() { result = errors.Join(result, workingDirectory.RemoveTree(), workingDirectory.Close()) }()
	frozenPaths, e := configuration.Materialize(inputs, filepath.Join(working, "inputs"))
	if e != nil {
		return e
	}
	operational := cli.Args{}
	for key, value := range a {
		operational[key] = value
	}
	for key, path := range frozenPaths {
		operational[key] = path
	}
	a = operational
	configPath, manifestPath = frozenPaths["config"], frozenPaths["instructions"]
	nativeEnv := cleanEnv()
	// The identities a step acts as are fleet configuration, not route data: the
	// operator declares them once under the user's Klipspringer config directory
	// and every step carries them in its environment, so a precheck reads a fact
	// instead of guessing one from a commit author.
	identityPath, legacyIdentity := resolveIdentityPath(a.String("storage_root"))
	if legacyIdentity {
		fmt.Fprintf(os.Stderr, "klipspringer: warning: %s is deprecated; move it to %s\n", identityPath, defaultIdentityPath())
	}
	for key, value := range loadIdentityEnvironment(identityPath) {
		nativeEnv[key] = value
	}
	bindReviewEnvironment(nativeEnv, reviewID, reviewSegmentID)
	scratch := a.String("tmpdir")
	if scratch == "" {
		scratch = filepath.Join(working, "tmp")
		if e = owned.EnsurePrivate(scratch); e != nil {
			return e
		}
	} else {
		scratch, e = absolute(scratch)
		if e != nil {
			return e
		}
		if e = owned.PrivateDir(scratch); e != nil {
			return e
		}
	}
	nativeEnv["TMPDIR"] = scratch
	for key, name := range map[string]string{"XDG_DATA_HOME": "data", "XDG_CONFIG_HOME": "config", "XDG_STATE_HOME": "state", "XDG_CACHE_HOME": "cache", "OPENCODE_CONFIG_DIR": "config"} {
		path := filepath.Join(working, name)
		if e = owned.EnsurePrivate(path); e != nil {
			return e
		}
		nativeEnv[key] = path
	}
	for key, value := range map[string]string{"OPENCODE_DB": filepath.Join(working, "state/opencode.db"), "OPENCODE_PASSWORD": password, "OPENCODE_DISABLE_AUTOUPDATE": "1", "OPENCODE_DISABLE_MODELS_FETCH": "1", "OPENCODE_DISABLE_FREE_MODELS": "1", "OPENCODE_DISABLE_PROJECT_CONFIG": "1", "OPENCODE_DISABLE_CLAUDE_CODE": "1"} {
		nativeEnv[key] = value
	}
	childEntries, e := parseChildEnvironment(a.Strings("child_environment"))
	if e != nil {
		return e
	}
	home, _ := os.UserHomeDir()
	if e = applyChildEnvironment(nativeEnv, childEntries, map[string]string{
		"home":             home,
		"projectDirectory": projectDirectory(a),
		"scratchDirectory": scratch,
	}); e != nil {
		return e
	}
	// The lease the route holds and the store it verifies against are facts of
	// the launch, not of the step: inject them after the child environment, so a
	// step cannot point them elsewhere, and so the agent can run `kudu explain`
	// with the id Hartebeest exported. SASSABY_* is refused in child entries for
	// exactly this reason; the launcher's own value is the trusted one.
	injectLeaseEnvironment(nativeEnv, os.Getenv)
	// The operator shell policy is runtime-owned and stays after child
	// environment application, so a step declaration cannot overwrite it.
	if e = injectShellPolicyEnvironment(nativeEnv, shellPolicyValue); e != nil {
		return e
	}
	if _, e = run.Store.Emit("runtime.environment", environmentRecord(childEntries, nativeEnv), "runtime.environment"); e != nil {
		return e
	}
	version, e := command(ctx, nativeEnv, a.String("opencode"), "--version")
	if e != nil {
		return e
	}
	if !acceptsOpenCodeVersion(string(version)) {
		return errors.New("unsupported OpenCode version")
	}
	if _, e = run.Store.Emit("runtime.version", map[string]any{"opencode": strings.TrimSpace(string(version))}, "runtime.version"); e != nil {
		return e
	}
	gatewayEnv := map[string]string{}
	for k, v := range nativeEnv {
		gatewayEnv[k] = v
	}
	delete(gatewayEnv, "XDG_STATE_HOME")
	if v := os.Getenv("XDG_STATE_HOME"); v != "" {
		gatewayEnv["XDG_STATE_HOME"] = v
	}
	for name := range secretNames {
		if v := os.Getenv(name); v != "" {
			gatewayEnv[name] = v
		}
	}
	resolved, e := commandRetryingClaim(ctx, gatewayEnv, a.String("blesbok"), "-config", configPath, "-resolve-choice", "-role", role, "-format", "json")
	if e != nil {
		return e
	}
	v, e := rawjson.Decode(resolved)
	if e != nil {
		return e
	}
	choice, e := mapping(v)
	if e != nil {
		return e
	}
	providerName, e := stringField(choice, "provider")
	if e != nil {
		return e
	}
	profile, e := stringField(choice, "profile")
	if e != nil {
		return e
	}
	model := role + "/" + profile
	provider, e := mapping(providers[providerName])
	if e != nil {
		return e
	}
	models, e := nested(provider, "models")
	if e != nil {
		return e
	}
	selected, e := mapping(models[profile])
	if e != nil {
		return e
	}
	window, e := number(selected["context_window_tokens"])
	if e != nil || window < 4 {
		return ErrOperation
	}
	output := window / 4
	if output > 8192 {
		output = 8192
	}
	if _, e = run.Store.Emit("role.resolved", choice, "role.resolved"); e != nil {
		return e
	}
	gatewayEnv["MODELROUTER_AUTH_TOKEN"] = gatewayToken
	// The collector's socket is bound before the gateway starts, because the
	// gateway's argv must carry the sink endpoint and the collector itself is
	// only constructed once the run's capture engine exists. A bound socket
	// still completes handshakes, so the gateway's first postings queue in the
	// accept backlog instead of being refused.
	sinkListener, sinkEndpoint, e := collector.Reserve()
	if e != nil {
		return e
	}
	defer func() { _ = sinkListener.Close() }()
	// The token reaches the gateway through its environment, never argv, and
	// names an environment variable rather than carrying a value.
	gatewayEnv[collectorTokenEnvironment] = collectorToken
	// Deliberately after nativeEnv was copied into gatewayEnv: OpenCode does not
	// receive the credential that may declare a process identity.
	gatewayEnv[agentTokenEnvironment] = agentToken
	if a.Bool("offline_test") {
		gatewayEnv["MODEL_CATALOG_MODE"] = "offline"
	}
	gatewayReady := filepath.Join(working, "gateway-ready.json")
	argv := []string{a.String("blesbok"), "-config", configPath, "-instructions", manifestPath, "-state-root", state, "-sassaby-root", mount, "-listen", "127.0.0.1:0", "-ready-file", gatewayReady, "-parent-pid", strconv.Itoa(os.Getpid()), "-redact-env", strings.Join(names, ",")}
	if layout.Enabled {
		argv = append(argv, "-storage-root", layout.Root, "-state-dir", layout.StateDir, "-log-dir", logDir)
	}
	argv = append(argv, gatewaySinkArguments(sinkEndpoint)...)
	argv = append(argv, agentLogArguments(leaf, issueRef, a.String("ready_file"), filepath.Base(run.Path), step, agentTokenEnvironment, role, a.Bool("agent_observer"))...)
	runID := a.String("attribution_run_id")
	if runID == "" {
		runID = run.Relative
	}
	argv = attributionHeaderArgs(argv)
	if a.Int("attribution_issue") != 0 {
		if a.String("attribution_entry_point") == "" {
			return ErrOperation
		}
		argv = append(argv, "-attribution-issue", strconv.FormatInt(a.Int("attribution_issue"), 10), "-attribution-entry-point", a.String("attribution_entry_point"), "-attribution-run-id", runID)
		if a.String("attribution_work_path") != "" {
			argv = append(argv, "-attribution-work-path", a.String("attribution_work_path"))
		}
	}
	if a.String("report") != "" {
		report, e := absolute(a.String("report"))
		if e != nil {
			return e
		}
		argv = append(argv, "-report", report)
	}
	self, e := os.Executable()
	if e != nil {
		return e
	}
	processes := []*process.Process{}
	var c *collector.Collector
	var forwarder *reviewproxy.Server
	var engine *capture.Engine
	var grants *artifact.Grants
	gatewayDir := ""
	var removeLive func() error
	// stopSupervision is assigned when the instance process exists, and is
	// invoked at the END of the teardown below. The order is deliberate: the
	// closing supervision snapshot must observe the instance already gone.
	var stopSupervision func()
	lifetime, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	// Cleanup order: stop owned native then gateway, finalize gateway projection,
	// drain collector, remove exactly our alias, then let outer defers close state.
	defer func() {
		for n := len(processes) - 1; n >= 0; n-- {
			if n == 0 && forwarder != nil {
				closeCtx, closeCancel := context.WithTimeout(context.Background(), 25*time.Second)
				result = errors.Join(result, forwarder.Close(closeCtx))
				closeCancel()
			}
			stopCtx, stopCancel := context.WithTimeout(context.Background(), 25*time.Second)
			result = errors.Join(result, processes[n].Stop(stopCtx))
			stopCancel()
		}
		if c != nil {
			closeCtx, stop := context.WithTimeout(context.Background(), 25*time.Second)
			result = errors.Join(result, c.Close(closeCtx))
			stop()
		}
		if engine != nil {
			paths, _ := filepath.Glob(filepath.Join(working, "data/opencode/log/*.log"))
			for n, path := range paths {
				_, e := engine.Emit("runtime.log", map[string]any{"path": path}, "runtime-log-"+strconv.Itoa(n))
				result = errors.Join(result, e)
			}
		}
		if grants != nil {
			result = errors.Join(result, grants.Close())
		}
		if removeLive != nil {
			result = errors.Join(result, removeLive())
		}
		result = errors.Join(result, run.Store.Health())
		// The tree is stopped by now. Only now can the closing row say so.
		if stopSupervision != nil {
			stopSupervision()
		}
	}()
	// The collector must be SERVING before the gateway starts. `Reserve` binds the
	// socket and the gateway is handed its endpoint in argv, but a bound socket
	// only queues the connection: the gateway's first sink post waits for a reply
	// that cannot come until this collector serves it. Measured 2026-12-06: with
	// the socket bound and unaccepted, blesbok blocks on its first post and never
	// writes its ready file, so the gateway-ready wait never returns. Serving
	// before the launch removes the cycle entirely.
	roots := append([]string{workspace, working}, a.Strings("capture_root")...)
	if scratch != filepath.Join(working, "tmp") {
		roots = append(roots, scratch)
	}
	grants, e = artifact.Open(roots, nil)
	if e != nil {
		return e
	}
	engine, e = capture.New(lifetime, run.Store, grants, "", password)
	if e != nil {
		return e
	}
	// The per-agent tool log projects the same events the collector acknowledges.
	// It is created before the collector so no event can arrive before the
	// observer exists.
	toolsIdentityValue := toolsIdentity{
		Issue:    issueRef,
		Agent:    role,
		Step:     a.String("step"),
		Instance: filepath.Base(run.Path),
		Run:      run.Relative,
		Host:     run.Host,
	}
	var tools *toolsLog
	toolsPath := ""
	if layout.Enabled {
		toolsPath = filepath.Join(logDir, "tools.jsonl")
		tools = newToolsLogFile(toolsPath, filepath.Join(layout.StateDir, "liveness.json"), run.Store, toolsIdentityValue, toolsEvery)
	} else {
		tools = newToolsLog(leaf, run.Store, toolsIdentityValue, toolsEvery)
		if strings.TrimSpace(leaf) != "" {
			toolsPath = filepath.Join(leaf, "@tools")
		}
	}
	go tools.Run(lifetime)
	c, e = collector.New(lifetime, tools.Wrap(engine), collectorToken, run.ID)
	if e != nil {
		return e
	}
	endpoint, e := c.Serve(sinkListener)
	if e != nil {
		return e
	}

	gatewayStarted, readyValue, e := startGateway(ctx, gatewayClaimWait, time.Second,
		func() (gatewayAttempt, error) {
			return process.Start(self, "blesbok", argv, envList(gatewayEnv), workspace, run.Store)
		},
		func(attempt gatewayAttempt) (any, error) {
			started := attempt.(*process.Process)
			processes = append(processes, started)
			// Only this attempt is watched: an earlier one has already exited, and
			// its health would fail the wait for the attempt that replaced it.
			return waitFor(ctx, []*process.Process{started}, func(ctx context.Context) (any, bool, error) {
				if _, e := os.Lstat(gatewayReady); os.IsNotExist(e) {
					return nil, false, nil
				}
				m, e := readMap(ctx, gatewayReady, 8<<20)
				return m, e == nil, e
			})
		})
	if e != nil {
		return e
	}
	gatewayProcess := gatewayStarted.(*process.Process)
	gateway, e := mapping(readyValue)
	if e != nil {
		return e
	}
	gatewayPID, e := number(gateway["pid"])
	gatewayTicks, te := stringField(gateway, "start_ticks")
	gatewayIdentity := gatewayProcess.Child()
	if e != nil || te != nil || int(gatewayPID) != gatewayIdentity.PID || gatewayTicks != gatewayIdentity.TicksSinceBoot || !gatewayIdentity.Matches() {
		return ErrOperation
	}
	// Release the gateway's agent-log claim as soon as the run context ends.
	// The normal teardown below drains the agent session before stopping the
	// owned processes, which can take tens of seconds; the next step's gateway
	// must not wait behind that drain for the issue's claim.
	gatewayStopDone := make(chan struct{})
	defer close(gatewayStopDone)
	go func() {
		select {
		case <-ctx.Done():
			stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			_ = gatewayProcess.Stop(stopCtx)
			cancel()
		case <-gatewayStopDone:
		}
	}()
	gatewayURL, e := stringField(gateway, "url")
	if e != nil {
		return e
	}
	// The review proxy rewrites gatewayURL for OpenCode. The control calls below
	// address the gateway itself, which is the only listener that can verify the
	// agent identity and accept the attachment.
	gatewayAddress := gatewayURL
	gatewayDir, e = stringField(gateway, "trace_dir")
	if e != nil || !within(gatewayDir, state) {
		return ErrOperation
	}
	recordAttached := func() error {
		_, attachErr := api(ctx, gatewayAddress, "/v1/run/events", "Bearer "+gatewayToken, map[string]any{"version": 1, "event_id": "klipspringer-attached", "kind": "orchestrator_attached", "data": map[string]any{"run": run.Relative}})
		return attachErr
	}
	if _, e = run.Store.Emit("blesbok.run", map[string]any{"directory": gatewayDir}, "blesbok.run"); e != nil {
		return e
	}
	snapshot, e := instructions.Read(filepath.Join(gatewayDir, "instructions/manifest.json"), role)
	if e != nil {
		return e
	}
	if _, e = run.CopyInstructions(snapshot); e != nil {
		return e
	}
	installation, e := assets.Install(working)
	if e != nil {
		return e
	}
	defer installation.Release()
	forwarder, gatewayURL, e = reviewproxy.Start(gatewayAddress, gatewayToken, reviewID, reviewSegmentID, run.Store)
	if e != nil {
		return e
	}
	// ready-file is the step's own output target, never materialized as a
	// frozen input; prompt-file may be the frozen copy under working/inputs.
	stepDir := filepath.Dir(a.String("ready_file"))
	if strings.TrimSpace(a.String("ready_file")) == "" {
		stepDir = filepath.Dir(a.String("prompt_file"))
	}
	runDir := filepath.Dir(stepDir)
	if filepath.Base(runDir) == "steps" {
		runDir = filepath.Dir(runDir)
	}
	providerID := a.String("provider_id")
	for k, v := range map[string]string{"KLIP_COLLECTOR_URL": endpoint, collectorTokenEnvironment: collectorToken, "KLIP_GATEWAY_URL": gatewayURL, "KLIP_MODEL": model, "KLIP_PROVIDER_ID": providerID, "MODELROUTER_AUTH_TOKEN": gatewayToken, "KLIP_STEP": a.String("step"), "KLIP_STEP_DIR": stepDir} {
		nativeEnv[k] = v
	}
	nativeEnv["KLIP_ATTRIBUTION_HEADERS"] = attributionHeaderMapping()
	// The ISSUE slot is the issue attribution a gated server compares against the
	// lease subject, byte for byte. The flag carries a bare number, which can
	// never equal "owner/repo#number"; a caller that supplies the full reference
	// in KLIP_ATTRIBUTION_ISSUE (hartebeest does) wins over the numeric flag.
	attributionIssue := strings.TrimSpace(os.Getenv("KLIP_ATTRIBUTION_ISSUE"))
	if attributionIssue == "" {
		if n := a.Int("attribution_issue"); n != 0 {
			attributionIssue = strconv.FormatInt(n, 10)
		}
	}
	for k, v := range map[string]string{"ISSUE": attributionIssue, "ENTRY_POINT": a.String("attribution_entry_point"), "WORK_PATH": a.String("attribution_work_path"), "RUN": runID} {
		if v != "" && v != "0" {
			nativeEnv["KLIP_ATTRIBUTION_"+k] = v
		}
	}
	// The pause gate is runtime-owned and injected after the step's child
	// environment, so a route declaration cannot redirect it. The plugin polls
	// this marker before the next model request, tool execution or shell.
	nativeEnv["KLIP_PAUSE_FILE"] = pauseFile
	texts := []string{}
	for _, id := range snapshot.Manifest.Order {
		texts = append(texts, string(snapshot.Files[id]))
	}
	if parameters, ok := acceptedConfiguration["parameters"].(map[string]any); ok && len(parameters) > 0 {
		encoded, e := rawjson.Encode(parameters)
		if e != nil {
			return e
		}
		texts = append(texts, "Run parameters (JSON data):\n"+string(encoded))
	}
	agent := map[string]any{"model": providerID + "/" + model, "system": strings.Join(texts, "\n\n"), "mode": "primary"}
	config := map[string]any{"default_agent": role, "model": providerID + "/" + model, "providers": map[string]any{providerID: map[string]any{"name": "Blesbok", "env": []string{"MODELROUTER_AUTH_TOKEN"}, "package": "@ai-sdk/openai-compatible", "settings": map[string]any{"baseURL": gatewayURL + "/v1"}, "models": map[string]any{model: map[string]any{"name": role, "limit": map[string]any{"context": window, "output": output}}}}}, "agents": map[string]any{role: agent}, "plugins": []string{installation.URL}, "snapshots": false, "lsp": false, "formatter": false, "websearch": false, "warming": false}
	// The step's declaration names the MCP servers this session may use. Each is
	// built from the worktree's head and started here, before opencode does: an
	// MCP server cannot be added to an agent's turn after it has begun. A step
	// that declares none gets none.
	if declaration := a.String("mcp_worktree"); declaration != "" {
		// An MCP server gets the step's declared environment, not Klipspringer's
		// own: a tool that resolves a dependency through a configured variable (a
		// package path, a tool root) must see what the configuration says, and
		// os.Environ() here is the launcher's environment, which carries neither
		// the child entries nor the step's tokens. The minimal base keeps the
		// runtime's own secrets (OPENCODE_PASSWORD) out of every tool.
		mcpEnv, e := mcpEnvironment(childEntries, map[string]string{
			"home":             home,
			"projectDirectory": projectDirectory(a),
			"scratchDirectory": scratch,
		})
		if e != nil {
			return e
		}
		// The protected service's deployment facts come from the launcher, never
		// from the step: SASSABY_* is refused in child entries, and the agent must
		// not be able to point a verifier at another store. KUDU_LEASE_GATE is the
		// operator's enforce switch. Both are read from this process, which
		// Hartebeest launches with the route's environment.
		for _, name := range []string{"SASSABY_ROOT", "KUDU_LEASE_GATE"} {
			if value := strings.TrimSpace(os.Getenv(name)); value != "" {
				mcpEnv = append(mcpEnv, name+"="+value)
			}
		}
		// Hartebeest exports the segment's lease id to this process (Options.Env);
		// the protected MCP servers see it as a header, so the agent never carries it.
		// The same connections also carry the route's attribution: a lease gate
		// compares the lease subject with X-Modelrouter-Issue, and an MCP call does
		// not pass through the model gateway that would otherwise add it.
		attribution := attributionHeaderValues(attributionIssue, a.String("attribution_entry_point"), a.String("attribution_work_path"), attributionRunValue(runID))
		servers, mcpErr := startWorktreeServers(ctx, self, declaration, projectDirectory(a), run.Store, mcpEnv, strings.TrimSpace(os.Getenv("KUDU_LEASE_ID")), attribution, &processes)
		if mcpErr != nil {
			return mcpErr
		}
		if len(servers) > 0 {
			config["mcp"] = map[string]any{"servers": servers}
			fmt.Fprintf(os.Stderr, "klipspringer: mcp servers %v\n", registryServerNames(servers))
		}
	}
	if a.String("mcp_config") != "" {
		path, e := absolute(a.String("mcp_config"))
		if e != nil {
			return e
		}
		v, e := readJSON(ctx, path, 8<<20)
		if e != nil {
			return e
		}
		config["mcp"] = v
	}
	var externalPermissions any
	hasExternalPermissions := a.String("permissions") != ""
	if hasExternalPermissions {
		path, e := absolute(a.String("permissions"))
		if e != nil {
			return e
		}
		externalPermissions, e = readJSON(ctx, path, 8<<20)
		if e != nil {
			return e
		}
	}
	basePermissions, e := parseExternalPermissions(externalPermissions, hasExternalPermissions)
	if e != nil {
		return e
	}
	mcpEntries, e := runMCPAllowlist(ctx, a, cfg, role)
	if e != nil {
		return e
	}
	declaredServers := declaredMCPServers(config)
	allowlistSource := "effective role configuration"
	if path := a.String("mcp_allowlist"); path != "" {
		allowlistSource = path
	}
	if e = validateDeclaredMCPAllowlist(mcpEntries, declaredServers, allowlistSource); e != nil {
		return e
	}
	permissions, e := buildRolePermissionsFromAllowlist(mcpEntries, basePermissions, declaredServers)
	if e != nil {
		return e
	}
	agent["permissions"] = permissions
	if len(declaredServers) > 0 || len(mcpEntries) > 0 {
		system := append([]string(nil), texts...)
		system = append(system, suppliedMCPToolsText(mcpEntries, declaredServers))
		agent["system"] = strings.Join(system, "\n\n")
	}
	if _, e = run.Store.Emit("mcp.tools", suppliedMCPToolsEvent(role, allowlistSource, mcpEntries, declaredServers), "mcp.tools"); e != nil {
		return e
	}
	if e = Ready(filepath.Join(working, "config/opencode.json"), config); e != nil {
		return e
	}
	wire, _ := json.Marshal(config)
	v, e = rawjson.Decode(wire)
	if e != nil {
		return e
	}
	if _, e = run.Store.Emit("opencode.config", v, "opencode.config"); e != nil {
		return e
	}
	native, e := process.Start(self, "opencode", []string{a.String("opencode"), "serve", "--hostname", "127.0.0.1", "--port", "0"}, envList(nativeEnv), workspace, run.Store)
	if e != nil {
		return e
	}
	processes = append(processes, native)
	// The observer watches the AGENT process, not the gateway: an agent that is
	// wedged must be detectable even while every other process in the tree is
	// healthy. The guardian reports the child's identity asynchronously, so the
	// pid is resolved on each sample rather than captured here as zero.
	superviseIdentityValue := superviseIdentity{
		Issue: issueRef, Run: run.Relative, Host: run.Host,
		Agent: role, Step: step, Instance: filepath.Base(run.Path),
	}
	nativePID := func() int { return native.Child().PID }
	if layout.Enabled {
		stopSupervision = startSuperviseState(lifetime, layout.StateDir, gatewayDir, superviseIdentityValue, nativePID)
	} else {
		stopSupervision = startSupervise(lifetime, leaf, gatewayDir, superviseIdentityValue, nativePID, appendAgentRow)
	}
	// The gateway is closed until this declaration. It must carry the exact
	// process identity the guardian reported, because the gateway compares it
	// with /proc and proves the process descends from this launcher.
	identityValue, waitErr := waitFor(ctx, processes, func(context.Context) (any, bool, error) {
		identity := native.Child()
		return identity, identity.PID > 0, nil
	})
	if waitErr != nil {
		return waitErr
	}
	identity, ok := identityValue.(owned.Identity)
	if !ok {
		return ErrOperation
	}
	if e = declareAgent(ctx, gatewayAddress, agentToken, identity); e != nil {
		return errors.Join(errors.New("declare the agent identity"), e)
	}
	// The attachment event is an endpoint request too; it can only be sent once
	// the gate has opened.
	if e = recordAttached(); e != nil {
		return e
	}
	address, e := waitFor(ctx, processes, func(context.Context) (any, bool, error) {
		m := runtimeURL.Find(native.Prefix("stdout"))
		return string(m), len(m) > 0, nil
	})
	if e != nil {
		return e
	}
	base := address.(string)
	authorization := "Basic " + base64.StdEncoding.EncodeToString([]byte("opencode:"+password))
	infoValue, e := api(ctx, base, "/api/info", authorization, nil)
	if e != nil {
		return e
	}
	info, e := mapping(infoValue)
	if e != nil {
		return e
	}
	pid, e := number(info["pid"])
	if e != nil || info["version"] != SupportedOpenCode || int(pid) != native.Child().PID || !native.Child().Matches() {
		return ErrOperation
	}
	if _, e = run.Store.Emit("opencode.server", info, "opencode.server"); e != nil {
		return e
	}
	for path, kind := range map[string]string{"/openapi.json": "opencode.openapi", "/api/plugin": "opencode.plugins"} {
		v, e := api(ctx, base, path, authorization, nil)
		if e != nil {
			return e
		}
		if _, e = run.Store.Emit(kind, v, kind); e != nil {
			return e
		}
	}
	if _, e = waitFor(ctx, processes, func(context.Context) (any, bool, error) {
		select {
		case <-c.Ready():
			return true, true, nil
		default:
			return nil, false, c.Failure()
		}
	}); e != nil {
		return e
	}
	catalog, e := waitBaseCatalog(ctx, processes, c, base, authorization, nativeEnv["OPENCODE_CONFIG_DIR"], providerID, model)
	if e != nil {
		return e
	}
	if _, e = run.Store.Emit("opencode.base.models", catalog, "opencode.base.models"); e != nil {
		return e
	}
	if e = engine.SetEndpoint(base, password); e != nil {
		return e
	}
	if e = c.Stream(base, password); e != nil {
		return e
	}
	if e = c.Poll(engine.Reconcile); e != nil {
		return e
	}
	created, e := api(ctx, base, "/api/session", authorization, map[string]any{"title": "Klipspringer " + role, "agent": role, "model": map[string]any{"providerID": providerID, "id": model}, "location": map[string]any{"directory": workspace}})
	if e != nil {
		return e
	}
	createdMap, e := mapping(created)
	if e != nil {
		return e
	}
	session, e := nested(createdMap, "data")
	if e != nil {
		return e
	}
	sid, e := stringField(session, "id")
	if e != nil {
		return e
	}
	if _, e = run.Store.Emit("session.created", session, "session.created"); e != nil {
		return e
	}
	identity, e = owned.Current()
	if e != nil {
		return e
	}
	publicGateway := map[string]any{}
	for _, key := range []string{"url", "pid", "start_ticks", "parent_pid", "parent_start_ticks", "trace_dir", "attribution_recorded"} {
		if value, ok := gateway[key]; ok {
			publicGateway[key] = value
		}
	}
	auditPath := filepath.Join(run.Path, "control-events.jsonl")
	if logDir != "" {
		auditPath = filepath.Join(logDir, "control-events.jsonl")
	}
	controlIdentityValue := controlIdentity{
		Issue: issueRef, Run: run.Relative, Host: run.Host, Step: step,
		Instance: filepath.Base(run.Path), Agent: role, Leaf: leaf, AuditPath: auditPath,
	}
	controlJournal := newControlJournal(controlIdentityValue, filepath.Join(working, "control.lock"))
	if e = initializeControl(controlJournal); e != nil {
		return e
	}
	controlFailures := make(chan error, 1)
	go watchControl(lifetime, controlJournal, tools, pauseFile, gatewayAddress, agentToken, controlFailures)
	public := map[string]any{"configuration": configurationReference, "run": run.Relative, "runDir": run.Path, "url": base, "sessionID": sid, "blesbokRunDir": gatewayDir, "collectorURL": endpoint, "pid": os.Getpid(), "pauseFile": pauseFile, "toolsPath": toolsPath, "control": controlIdentityValue, "gateway": publicGateway, "opencode": native.Child(), "supervisor": identity, "model": providerID + "/" + model}
	if a.String("ready_file") != "" {
		if e = Ready(a.String("ready_file"), public); e != nil {
			return e
		}
	}
	if e = json.NewEncoder(os.Stdout).Encode(public); e != nil {
		return e
	}
	if a.Bool("live_links") {
		alias := filepath.Join("live", run.Host, strconv.Itoa(os.Getpid())+"-"+role)
		removeLive, e = createLiveAlias(state, alias, run.Path)
		if e != nil {
			return e
		}
		if _, e = run.Store.Emit("live.created", map[string]any{"path": alias, "run": run.Relative}, "live.created"); e != nil {
			return e
		}
	}
	if a.String("prompt_file") != "" {
		path, e := absolute(a.String("prompt_file"))
		if e != nil {
			return e
		}
		g, e := artifact.Open(nil, []string{path})
		if e != nil {
			return e
		}
		prompt, e := g.Read(ctx, path, 8<<20)
		g.Close()
		if e != nil {
			return e
		}
		if _, e = run.Store.Emit("prompt.submitted", map[string]any{"sessionID": sid, "text": string(prompt)}, "prompt.submitted"); e != nil {
			return e
		}
		if _, e = api(ctx, base, "/api/session/"+url.PathEscape(sid)+"/prompt", authorization, map[string]any{"text": string(prompt)}); e != nil {
			return e
		}
	}
	started := time.Now()
	var pausedSince time.Time
	var pausedTotal time.Duration
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case controlErr := <-controlFailures:
			return controlErr
		case <-tick.C:
			now := time.Now()
			if pauseGateExists(pauseFile) {
				if pausedSince.IsZero() {
					pausedSince = now
				}
			} else if !pausedSince.IsZero() {
				pausedTotal += now.Sub(pausedSince)
				pausedSince = time.Time{}
			}
			if a.Float("duration") != 0 && activeElapsed(now, started, pausedSince, pausedTotal).Seconds() >= a.Float("duration") {
				break loop
			}
			if e = run.Store.Health(); e != nil {
				return e
			}
			if e = c.Failure(); e != nil {
				return e
			}
			// A tool call whose arguments never finished is a broken stream: the
			// agent is blocked on a call the tool never received, and no wake can
			// reach it. Stop the step and name the call rather than wait for a
			// stall that cannot resolve itself. A deliberate pause holds the gate
			// before the next boundary, so it is not a stalled call.
			if pausedSince.IsZero() {
				if tool, phase, age, stalled := tools.stalled(now); stalled {
					if phase == "run" {
						return fmt.Errorf("tool call %q: executing for %s without completion (run phase); the tool is silent and the agent cannot continue past it",
							tool, age.Round(time.Second))
					}
					return fmt.Errorf("tool call %q: no progress for %s (%s phase); the instance is silent and the agent cannot continue past it",
						tool, age.Round(time.Second), phase)
				}
			}
			for _, p := range processes {
				if e = p.Health(); e != nil {
					return e
				}
			}
		}
	}
	// Release a pending pause gate so the plugin's next-boundary hook can unwind
	// during the ordered interrupt below; shutdown must not wait behind a pause.
	_ = clearPauseFile(pauseFile)
	final, finish := context.WithTimeout(context.Background(), 25*time.Second)
	defer finish()
	// Pending steering input is discarded by an interrupt that does not resume.
	// Reading the inbox first makes the loss a record rather than a silence: a
	// steer that was issued and never delivered looks identical to one that was
	// never issued, unless the stop says which items it dropped.
	discarded := []string{}
	if value, inboxErr := api(final, base, "/api/session/"+url.PathEscape(sid)+"/inbox", authorization, nil); inboxErr == nil {
		discarded = inboxIDs(value)
	}
	if _, e = api(final, base, "/api/session/"+url.PathEscape(sid)+"/interrupt", authorization, map[string]any{}); e != nil {
		return e
	}
	if len(discarded) > 0 {
		if _, emitErr := run.Store.Emit("session.interrupted", map[string]any{"sessionID": sid, "discarded": discarded, "resumed": false}, "session.interrupted"); emitErr != nil {
			return emitErr
		}
	}
	if e = c.StopBackground(final); e != nil {
		return e
	}
	if e = engine.Reconcile(final); e != nil {
		return e
	}
	_, e = run.Store.Emit("run.completed", map[string]any{"sessionID": sid}, "run.completed")
	return e
}

// projectDirectory is the issue's project directory. project-directory is the
// standard option; cwd is the deprecated key an older envelope carries.
// mcpEnvironment is the environment an MCP server is started with: the launcher's
// minimal base plus the child-environment entries the runtime configuration
// declares. It deliberately is NOT os.Environ() (which carries neither the child
// entries nor the step's tokens) and NOT the agent's nativeEnv (which carries the
// runtime's own secrets): a tool must see the configuration that names it and
// nothing more.
func mcpEnvironment(childEntries []childEnvironmentEntry, tokens map[string]string) ([]string, error) {
	for _, entry := range childEntries {
		if err := refuseChildName(entry.Name); err != nil {
			return nil, err
		}
	}
	env := cleanEnv()
	if err := applyChildEnvironment(env, childEntries, tokens); err != nil {
		return nil, err
	}
	return envList(env), nil
}

// injectLeaseEnvironment copies the launcher's lease facts into the agent's
// environment after the step's declarations have been applied. An unset fact is
// left unset rather than invented: a route with no lease exports no id, and a
// delivery that needs one must refuse, not guess.
func injectLeaseEnvironment(env map[string]string, getenv func(string) string) {
	for _, name := range []string{"KUDU_LEASE_ID", "SASSABY_ROOT", "KUDU_LEASE_GATE"} {
		if value := strings.TrimSpace(getenv(name)); value != "" {
			env[name] = value
		}
	}
}

func projectDirectory(args cli.Args) string {
	if value := args.String("project_directory"); value != "" {
		return value
	}
	return args.String("cwd")
}

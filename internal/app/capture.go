// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/ayode-institute/klipspringer/internal/artifact"
	"github.com/ayode-institute/klipspringer/internal/assets"
	"github.com/ayode-institute/klipspringer/internal/capture"
	"github.com/ayode-institute/klipspringer/internal/cli"
	"github.com/ayode-institute/klipspringer/internal/collector"
	"github.com/ayode-institute/klipspringer/internal/instructions"
	"github.com/ayode-institute/klipspringer/internal/readtool"
	"github.com/ayode-institute/klipspringer/internal/reviewproxy"
	"github.com/ayode-institute/klipspringer/internal/runstore"
	"github.com/ayode-institute/klipspringer/journal"
	"github.com/ayode-institute/klipspringer/owned"
	"github.com/ayode-institute/klipspringer/rawjson"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func readJSON(ctx context.Context, path string, max int64) (any, error) {
	g, e := artifact.Open(nil, []string{path})
	if e != nil {
		return nil, e
	}
	defer g.Close()
	b, e := g.Read(ctx, path, max)
	if e != nil {
		return nil, e
	}
	return rawjson.Decode(b)
}
func readMap(ctx context.Context, path string, max int64) (map[string]any, error) {
	v, e := readJSON(ctx, path, max)
	if e != nil {
		return nil, e
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, ErrOperation
	}
	return m, nil
}
func within(path, root string) bool {
	rel, e := filepath.Rel(root, path)
	return e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel)
}
func Capture(ctx context.Context, a cli.Args) (result error) {
	if e := clearReady(a.String("ready_file")); e != nil {
		return e
	}
	reviewID, segmentID, bindingErr := reviewBinding(a)
	if bindingErr != nil {
		return bindingErr
	}
	parent, e := owned.ReadIdentity(int(a.Int("parent_pid")))
	if e != nil {
		return e
	}
	token, password := os.Getenv("KLIP_COLLECTOR_TOKEN"), os.Getenv("KLIP_OPENCODE_PASSWORD")
	if token == "" || password == "" {
		return ErrOperation
	}
	state, e := absolute(a.String("state_root"))
	if e != nil {
		return e
	}
	if _, e = runstore.CanonicalDirectory(state); e != nil {
		return e
	}
	gatewayFile, e := absolute(a.String("gateway_ready_file"))
	if e != nil {
		return e
	}
	gateway, e := readMap(ctx, gatewayFile, 8<<20)
	if e != nil {
		return e
	}
	gatewayDir, ok := gateway["trace_dir"].(string)
	if !ok || !within(gatewayDir, state) {
		return ErrOperation
	}
	if _, e = runstore.CanonicalDirectory(gatewayDir); e != nil {
		return e
	}
	snapshotPath, e := absolute(a.String("instruction_snapshot"))
	if e != nil || !within(snapshotPath, filepath.Join(state, "raw")) {
		return ErrOperation
	}
	snapshot, e := instructions.Read(snapshotPath, a.String("role"))
	if e != nil {
		return e
	}
	files := []string{}
	if path := a.String("capture_inputs"); path != "" {
		path, e = absolute(path)
		if e != nil {
			return e
		}
		v, e := readJSON(ctx, path, 8<<20)
		if e != nil {
			return e
		}
		rows, ok := v.([]any)
		if !ok {
			return ErrOperation
		}
		for _, x := range rows {
			path, ok := x.(string)
			if !ok {
				return ErrOperation
			}
			files = append(files, path)
		}
	}
	grants, e := artifact.Open(a.Strings("capture_root"), files)
	if e != nil {
		return e
	}
	defer grants.Close()
	mount, e := absolute(a.String("sassaby_root"))
	if e != nil {
		return e
	}
	// Capture has no issue of its own. The external coordinator supplies the
	// leaf and the step, and the leaf's own @session ready row supplies the
	// instance identity every local supervision/tool record will name.
	leaf, external, e := externalAgent(a, mount)
	if e != nil {
		return e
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
	run, e := runstore.Create(state, a.String("role"), Redactor(""))
	if e != nil {
		return e
	}
	defer func() {
		result = errors.Join(result, run.Close())
		if result != nil {
			_ = clearReady(a.String("ready_file"))
		}
	}()
	logDir := ""
	if layout.Enabled {
		logDir = layout.LogDirFor(run.ID)
		if e = owned.EnsurePrivate(logDir); e != nil {
			return e
		}
	}
	if _, e = run.CopyInstructions(snapshot); e != nil {
		return e
	}
	if _, e = run.Store.Emit("blesbok.run", map[string]any{"directory": gatewayDir}, "blesbok.run"); e != nil {
		return e
	}
	root := a.String("runtime_directory")
	temporary := root == ""
	retainAssets := false
	var nativeIdentity owned.Identity
	var stopSupervision func()
	publishedReady := false
	connected := false
	if temporary {
		root, e = os.MkdirTemp("/dev/shm", "klipspringer-capture-")
		if e != nil {
			return e
		}
		defer func() {
			if !retainAssets {
				result = errors.Join(result, os.Remove(root))
			}
		}()
	} else {
		root, e = absolute(root)
		if e != nil {
			return e
		}
	}
	installation, e := assets.Install(root)
	if e != nil {
		return e
	}
	defer func() {
		retainAssets = publishedReady && ((connected && nativeIdentity.Alive()) || (!connected && parent.Alive()))
		if retainAssets {
			_, emitErr := run.Store.Emit("capture.resources.retained", map[string]any{"runtimeDirectory": root, "reason": "external-owner-survives"}, "capture.resources.retained")
			result = errors.Join(result, emitErr, installation.Release())
		} else {
			result = errors.Join(result, installation.Close())
		}
	}()
	// The root signal begins ordered draining; it must not cancel HTTP hooks
	// before the capture loop has joined background workers and closed the server.
	lifetime, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	engine, e := capture.New(lifetime, run.Store, grants, "", password)
	if e != nil {
		return e
	}
	toolsIdentityValue := toolsIdentity{
		Issue: external.Issue, Agent: external.Agent, Step: external.Step, Instance: external.Instance,
		Run: run.Relative, Host: run.Host,
	}
	var tools *toolsLog
	if layout.Enabled {
		tools = newToolsLogFile(filepath.Join(logDir, "tools.jsonl"), filepath.Join(layout.StateDir, "liveness.json"), run.Store, toolsIdentityValue, toolsEvery)
	} else {
		tools = newToolsLog(leaf, run.Store, toolsIdentityValue, toolsEvery)
	}
	tools.Resume()
	go tools.Run(lifetime)
	c, e := collector.New(lifetime, tools.Wrap(engine), token, run.ID)
	if e != nil {
		return e
	}
	var originalReader *readtool.Reader
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		result = errors.Join(result, c.Close(closeCtx))
		if originalReader != nil {
			result = errors.Join(result, originalReader.Close())
		}
	}()
	if configPath := a.String("reader_config"); configPath != "" {
		grant, err := artifact.Open(nil, []string{configPath})
		if err != nil {
			return err
		}
		data, readErr := grant.Read(ctx, configPath, 8<<20)
		closeErr := grant.Close()
		if readErr != nil || closeErr != nil {
			return errors.Join(readErr, closeErr)
		}
		policy, files, err := readtool.DecodeConfig(data)
		if err != nil {
			return err
		}
		reader, err := readtool.New(policy, files)
		if err != nil {
			return err
		}
		originalReader = reader
		if err = c.SetReader(reader); err != nil {
			return err
		}
		policyRecord, err := rawjson.Decode(data)
		if err != nil {
			return err
		}
		if _, err = run.Store.Emit("repository.policy", policyRecord, "repository.policy"); err != nil {
			return err
		}
	}
	endpoint, e := c.Start(0)
	if e != nil {
		return e
	}
	identity, e := owned.Current()
	if e != nil {
		return e
	}
	texts := []string{}
	for _, id := range snapshot.Manifest.Order {
		texts = append(texts, string(snapshot.Files[id]))
	}
	if _, e = run.Store.Emit("capture.resources", map[string]any{"runtimeDirectory": root, "pluginURL": installation.URL}, "capture.resources"); e != nil {
		return e
	}
	ready := map[string]any{"collectorURL": endpoint, "runDir": run.Path, "identity": identity, "instructions": strings.Join(texts, "\n\n"), "pluginURL": installation.URL, "originalFileReader": originalReader != nil}
	if reviewID != "" {
		target, ok := gateway["url"].(string)
		if !ok {
			return ErrOperation
		}
		forwarder, proxyURL, err := reviewproxy.Start(target, os.Getenv("MODELROUTER_AUTH_TOKEN"), reviewID, segmentID, run.Store)
		if err != nil {
			return err
		}
		defer func() {
			closeCtx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()
			result = errors.Join(result, forwarder.Close(closeCtx))
		}()
		binding := map[string]any{"reviewID": reviewID, "reviewSegmentID": segmentID, "gatewayURL": proxyURL}
		if _, err = run.Store.Emit("capture.review.binding", binding, "capture.review.binding"); err != nil {
			return err
		}
		for key, value := range binding {
			ready[key] = value
		}
	}
	if e = Ready(a.String("ready_file"), ready); e != nil {
		return e
	}
	publishedReady = true
	readyPath, e := absolute(a.String("opencode_ready_file"))
	if e != nil {
		return e
	}
	deadline := time.NewTimer(90 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case <-deadline.C:
			if !connected {
				return errors.New("native runtime did not become ready")
			}
		case <-tick.C:
			if !parent.Alive() {
				break loop
			}
			if e = run.Store.Health(); e != nil {
				return e
			}
			if e = c.Failure(); e != nil {
				return e
			}
			if !connected {
				if _, e = os.Lstat(readyPath); os.IsNotExist(e) {
					continue
				} else if e != nil {
					return e
				}
				server, e := readMap(ctx, readyPath, 8<<20)
				if e != nil {
					return e
				}
				url, ok := server["url"].(string)
				if !ok {
					return ErrOperation
				}
				infoValue, err := collector.JSONRequest(ctx, url, "/api/info", password)
				if err != nil {
					return err
				}
				info, ok := infoValue.(map[string]any)
				if !ok || info["version"] != SupportedOpenCode {
					return ErrOperation
				}
				expected, ok := server["pid"].(json.Number)
				if !ok {
					return ErrOperation
				}
				actual, ok := info["pid"].(json.Number)
				if !ok || actual != expected {
					return ErrOperation
				}
				pid, err := strconv.Atoi(string(actual))
				if err != nil {
					return ErrOperation
				}
				nativeIdentity, err = owned.ReadIdentity(pid)
				if err != nil {
					return err
				}
				if e = engine.SetEndpoint(url, password); e != nil {
					return e
				}
				if e = c.Stream(url, password); e != nil {
					return e
				}
				if e = c.Poll(engine.Reconcile); e != nil {
					return e
				}
				connected = true
				if _, e = run.Store.Emit("runtime.attached", server, "runtime.attached"); e != nil {
					return e
				}
				// The capture process is the independent observer for the
				// externally owned agent: it reads the process table and the
				// gateway journal, not a heartbeat the agent sends.
				superviseIdentityValue := superviseIdentity{
					Issue: external.Issue, Run: run.Relative, Host: run.Host,
					Agent: external.Agent, Step: external.Step, Instance: external.Instance,
				}
				nativePID := func() int { return nativeIdentity.PID }
				if layout.Enabled {
					stopSupervision = startSuperviseState(lifetime, layout.StateDir, gatewayDir, superviseIdentityValue, nativePID)
				} else {
					stopSupervision = startSupervise(lifetime, leaf, gatewayDir, superviseIdentityValue, nativePID, appendAgentRow)
				}
			}
		}
	}
	closeCtx, closeCancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer closeCancel()
	if e = c.StopBackground(closeCtx); e != nil {
		return e
	}
	if _, e = run.Store.Emit("capture.stopped", map[string]any{"connected": connected}, "capture.stopped"); e != nil {
		return e
	}
	if stopSupervision != nil {
		stopSupervision()
	}
	return nil
}

// runGatewayDirectory finds the gateway trace directory recorded in this run's
// own journal. A restart has no gateway ready file in hand; the run's
// blesbok.run event is where the directory was recorded.
func runGatewayDirectory(store *journal.Store) string {
	rows, err := store.History()
	if err != nil {
		return ""
	}
	for index := len(rows) - 1; index >= 0; index-- {
		if rows[index].Kind != "blesbok.run" {
			continue
		}
		value, err := store.Read(rows[index].Sequence)
		if err != nil {
			return ""
		}
		record, ok := value.(map[string]any)
		if !ok {
			return ""
		}
		directory, _ := record["directory"].(string)
		return directory
	}
	return ""
}

func Collect(ctx context.Context, a cli.Args) (result error) {
	token, password := os.Getenv("KLIP_COLLECTOR_TOKEN"), os.Getenv("KLIP_OPENCODE_PASSWORD")
	if token == "" || password == "" {
		return ErrOperation
	}
	path, e := absolute(a.String("run_dir"))
	if e != nil {
		return e
	}
	mount, e := absolute(a.String("sassaby_root"))
	if e != nil {
		return e
	}
	leaf, external, e := externalAgent(a, mount)
	if e != nil {
		return e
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
	run, e := runstore.OpenPath(path, Redactor(a.String("redact_env")))
	if e != nil {
		return e
	}
	defer func() { result = errors.Join(result, run.Close()) }()
	if e = run.Store.Replay(); e != nil {
		return e
	}
	logDir := ""
	if layout.Enabled {
		logDir = layout.LogDirFor(run.ID)
		if e = owned.EnsurePrivate(logDir); e != nil {
			return e
		}
	}
	grants, e := artifact.Open(a.Strings("capture_root"), nil)
	if e != nil {
		return e
	}
	defer grants.Close()
	lifetime, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	engine, e := capture.New(lifetime, run.Store, grants, a.String("opencode_url"), password)
	if e != nil {
		return e
	}
	toolsIdentityValue := toolsIdentity{
		Issue: external.Issue, Agent: external.Agent, Step: external.Step, Instance: external.Instance,
		Run: run.Relative, Host: run.Host,
	}
	var tools *toolsLog
	if layout.Enabled {
		tools = newToolsLogFile(filepath.Join(logDir, "tools.jsonl"), filepath.Join(layout.StateDir, "liveness.json"), run.Store, toolsIdentityValue, toolsEvery)
	} else {
		tools = newToolsLog(leaf, run.Store, toolsIdentityValue, toolsEvery)
	}
	tools.Resume()
	go tools.Run(lifetime)
	c, e := collector.New(lifetime, tools.Wrap(engine), token, run.ID)
	if e != nil {
		return e
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		result = errors.Join(result, c.Close(closeCtx))
	}()
	if _, e = c.Start(int(a.Int("port"))); e != nil {
		return e
	}
	if e = c.Stream(a.String("opencode_url"), password); e != nil {
		return e
	}
	if e = c.Poll(engine.Reconcile); e != nil {
		return e
	}
	if _, e = c.Emit("collector.restarted", map[string]any{"url": a.String("opencode_url")}, ""); e != nil {
		return e
	}
	infoValue, infoErr := collector.JSONRequest(ctx, a.String("opencode_url"), "/api/info", password)
	if infoErr != nil {
		return infoErr
	}
	info, ok := infoValue.(map[string]any)
	if !ok {
		return ErrOperation
	}
	pidNumber, ok := info["pid"].(json.Number)
	if !ok {
		return ErrOperation
	}
	pid, err := strconv.Atoi(string(pidNumber))
	if err != nil {
		return ErrOperation
	}
	nativeIdentity, err := owned.ReadIdentity(pid)
	if err != nil {
		return err
	}
	superviseIdentityValue := superviseIdentity{
		Issue: external.Issue, Run: run.Relative, Host: run.Host,
		Agent: external.Agent, Step: external.Step, Instance: external.Instance,
	}
	nativePID := func() int { return nativeIdentity.PID }
	var stopSupervision func()
	if layout.Enabled {
		stopSupervision = startSuperviseState(lifetime, layout.StateDir, runGatewayDirectory(run.Store), superviseIdentityValue, nativePID)
	} else {
		stopSupervision = startSupervise(lifetime, leaf, runGatewayDirectory(run.Store), superviseIdentityValue, nativePID, appendAgentRow)
	}
	defer stopSupervision()
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			if e = c.Failure(); e != nil {
				return e
			}
			if e = run.Store.Health(); e != nil {
				return e
			}
		}
	}
}

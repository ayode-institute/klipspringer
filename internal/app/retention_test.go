// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"github.com/ayode-institute/klipspringer/internal/process"
	"github.com/ayode-institute/klipspringer/internal/redact"
	"github.com/ayode-institute/klipspringer/journal"
	"github.com/ayode-institute/klipspringer/owned"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestRealNativeHistorySurvivesServerRestart(t *testing.T) {
	binary, native := os.Getenv("KLIP_BINARY"), os.Getenv("OPENCODE")
	if !filepath.IsAbs(binary) || !filepath.IsAbs(native) {
		t.Skip("requires selected Go supervisor and real native binary")
	}
	root := t.TempDir()
	if e := os.Chmod(root, 0700); e != nil {
		t.Fatal(e)
	}
	work := filepath.Join(root, "workspace")
	raw := filepath.Join(root, "capture")
	for _, p := range []string{work, raw} {
		if e := os.Mkdir(p, 0700); e != nil {
			t.Fatal(e)
		}
	}
	store, e := journal.Create(raw, "retention-1", "fixture", "fixture-host", redact.NewRedactor([]string{"retention-password"}), nil)
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	env := cleanEnv()
	for key, dir := range map[string]string{"XDG_DATA_HOME": "data", "XDG_CONFIG_HOME": "config", "XDG_STATE_HOME": "state", "XDG_CACHE_HOME": "cache", "OPENCODE_CONFIG_DIR": "config"} {
		p := filepath.Join(root, dir)
		if e := owned.EnsurePrivate(p); e != nil {
			t.Fatal(e)
		}
		env[key] = p
	}
	env["OPENCODE_DB"] = filepath.Join(root, "state/probe.db")
	env["OPENCODE_PASSWORD"] = "retention-password"
	for _, k := range []string{"OPENCODE_DISABLE_MODELS_FETCH", "OPENCODE_DISABLE_AUTOUPDATE", "OPENCODE_DISABLE_PROJECT_CONFIG", "OPENCODE_DISABLE_FREE_MODELS"} {
		env[k] = "1"
	}
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte("opencode:retention-password"))
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	sid := ""
	for cycle := 0; cycle < 2; cycle++ {
		p, e := process.Start(binary, "native-"+strconv.Itoa(cycle), []string{native, "serve", "--hostname", "127.0.0.1", "--port", "0"}, envList(env), work, store)
		if e != nil {
			t.Fatal(e)
		}
		stopped := false
		t.Cleanup(func() {
			if !stopped {
				c, stop := context.WithTimeout(context.Background(), 25*time.Second)
				defer stop()
				_ = p.Stop(c)
			}
		})
		value, e := waitFor(ctx, []*process.Process{p}, func(context.Context) (any, bool, error) {
			m := runtimeURL.Find(p.Prefix("stdout"))
			return string(m), len(m) > 0, nil
		})
		if e != nil {
			t.Fatal(e)
		}
		base := value.(string)
		info, e := api(ctx, base, "/api/info", auth, nil)
		if e != nil {
			t.Fatal(e)
		}
		if info.(map[string]any)["version"] != SupportedOpenCode {
			t.Fatal("unsupported version")
		}
		if cycle == 0 {
			v, e := api(ctx, base, "/api/session", auth, map[string]any{"title": "retention probe", "location": map[string]any{"directory": work}})
			if e != nil {
				t.Fatal(e)
			}
			sid = v.(map[string]any)["data"].(map[string]any)["id"].(string)
			if _, e = api(ctx, base, "/api/session/"+sid+"/prompt", auth, map[string]any{"text": "No model is requested.", "resume": false}); e != nil {
				t.Fatal(e)
			}
			if _, e = api(ctx, base, "/api/session/"+sid+"/shell", auth, map[string]any{"command": "printf 'retention-output\\n'"}); e != nil {
				t.Fatal(e)
			}
		}
		deadline := time.Now().Add(10 * time.Second)
		found := false
		for time.Now().Before(deadline) {
			v, e := api(ctx, base, "/api/session/"+sid+"/message", auth, nil)
			if e != nil {
				t.Fatal(e)
			}
			b, _ := json.Marshal(v)
			if strings.Contains(string(b), "retention-output") {
				found = true
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if !found {
			t.Fatal("persisted shell output absent", cycle)
		}
		for n := 0; n < 2; n++ {
			v, e := api(ctx, base, "/api/experimental/session/"+sid+"/log?after=0&follow=false", auth, nil)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = store.Emit("native.retention", map[string]any{"cycle": json.Number(strconv.Itoa(cycle)), "read": json.Number(strconv.Itoa(n)), "log": v}, "retention-"+strconv.Itoa(cycle)+"-"+strconv.Itoa(n)); e != nil {
				t.Fatal(e)
			}
		}
		stopCtx, stop := context.WithTimeout(context.Background(), 25*time.Second)
		e = p.Stop(stopCtx)
		stop()
		stopped = true
		if e != nil {
			t.Fatal(e)
		}
	}
	if e = store.Replay(); e != nil {
		t.Fatal(e)
	}
	t.Log("persisted messages survived native restart; event-log availability measured, not assumed")
}

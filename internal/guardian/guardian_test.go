// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package guardian

import (
	"context"
	"encoding/json"
	"github.com/ayode-institute/klipspringer/owned"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestGuardianHelper(t *testing.T) {
	mode := os.Getenv("KLIP_TEST_GUARD_HELPER")
	if mode == "" {
		return
	}
	switch mode {
	case "guard":
		var p owned.Identity
		if json.Unmarshal([]byte(os.Getenv("KLIP_TEST_PARENT")), &p) != nil {
			os.Exit(81)
		}
		args := strings.Split(os.Getenv("KLIP_TEST_COMMAND"), "\x1f")
		if Run(context.Background(), p, args, os.Stdout, os.Stderr, os.Stdout) != nil {
			os.Exit(82)
		}
		os.Exit(0)
	case "parent":
		p, _ := owned.Current()
		wire, _ := json.Marshal(p)
		cmd := exec.Command(os.Args[0], "-test.run=^TestGuardianHelper$")
		cmd.Env = append(os.Environ(), "KLIP_TEST_GUARD_HELPER=guard", "KLIP_TEST_PARENT="+string(wire))
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		if cmd.Start() != nil {
			os.Exit(83)
		}
		id, _ := owned.ReadIdentity(cmd.Process.Pid)
		b, _ := json.Marshal(id)
		_ = os.WriteFile(os.Getenv("KLIP_TEST_GUARD_ID"), b, 0600)
		_ = cmd.Wait()
		os.Exit(0)
	}
}
func waitFile(t *testing.T, p string) []byte {
	t.Helper()
	until := time.Now().Add(5 * time.Second)
	for time.Now().Before(until) {
		if b, e := os.ReadFile(p); e == nil && len(b) > 0 {
			return b
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("missing fixture file", p)
	return nil
}
func alive(id owned.Identity) bool {
	if !id.Matches() {
		return false
	}
	b, e := os.ReadFile("/proc/" + strconv.Itoa(id.PID) + "/stat")
	if e != nil {
		return false
	}
	tail := strings.Fields(string(b)[strings.LastIndexByte(string(b), ')')+1:])
	return len(tail) > 0 && tail[0] != "Z"
}
func waitDead(t *testing.T, ids ...owned.Identity) {
	t.Helper()
	until := time.Now().Add(13 * time.Second)
	for time.Now().Before(until) {
		any := false
		for _, id := range ids {
			any = any || alive(id)
		}
		if !any {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("owned descendants survived: %+v", ids)
}
func TestGuardianContainsAbnormalParentDeath(t *testing.T) {
	dir := t.TempDir()
	grand := filepath.Join(dir, "grandchild")
	leader := filepath.Join(dir, "leader")
	guardFile := filepath.Join(dir, "guardian")
	sentinel := exec.Command("sleep", "60")
	if e := sentinel.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() { _ = sentinel.Process.Kill(); _ = sentinel.Wait() }()
	sentinelID, _ := owned.ReadIdentity(sentinel.Process.Pid)
	script := "trap '' TERM; echo $$ > '" + leader + "'; sleep 60 & echo $! > '" + grand + "'; wait"
	parent := exec.Command(os.Args[0], "-test.run=^TestGuardianHelper$")
	parent.Env = append(os.Environ(), "KLIP_TEST_GUARD_HELPER=parent", "KLIP_TEST_GUARD_ID="+guardFile, "KLIP_TEST_COMMAND=/bin/sh\x1f-c\x1f"+script)
	log, e := os.Create(filepath.Join(dir, "output"))
	if e != nil {
		t.Fatal(e)
	}
	defer log.Close()
	parent.Stdout = log
	parent.Stderr = log
	if e = parent.Start(); e != nil {
		t.Fatal(e)
	}
	defer parent.Process.Kill()
	var guard owned.Identity
	_ = json.Unmarshal(waitFile(t, guardFile), &guard)
	t.Cleanup(func() {
		if guard.Matches() {
			_ = syscall.Kill(-guard.PID, syscall.SIGKILL)
		}
	})
	ids := []owned.Identity{guard}
	for _, p := range []string{leader, grand} {
		pid, e := strconv.Atoi(strings.TrimSpace(string(waitFile(t, p))))
		if e != nil {
			t.Fatal(e)
		}
		id, e := owned.ReadIdentity(pid)
		if e != nil {
			t.Fatal(e)
		}
		ids = append(ids, id)
	}
	if e = parent.Process.Kill(); e != nil {
		t.Fatal(e)
	}
	// Keep the dead parent unreaped: its PID identity can still match as a zombie.
	waitDead(t, ids...)
	_ = parent.Wait()
	if !alive(sentinelID) {
		t.Fatal("unrelated sentinel was killed")
	}
	data, _ := os.ReadFile(log.Name())
	if !strings.Contains(string(data), "KLIP_PROCESS_STARTED") || !strings.Contains(string(data), `"terminationRequested":true`) {
		t.Fatal("missing lifecycle evidence", string(data))
	}
}
func TestGuardianRefusesStaleParentAndSharedGroup(t *testing.T) {
	parent, _ := owned.ReadIdentity(os.Getppid())
	parent.TicksSinceBoot = "0"
	if e := Run(context.Background(), parent, []string{"true"}, os.Stdout, os.Stderr, os.Stdout); e != ErrBoundary {
		t.Fatal(e)
	}
	parent, _ = owned.ReadIdentity(os.Getppid())
	if group, _ := syscall.Getpgid(0); group != os.Getpid() {
		if e := Run(context.Background(), parent, []string{"true"}, os.Stdout, os.Stderr, os.Stdout); e != ErrBoundary {
			t.Fatal("shared group accepted", e)
		}
	}
}

func TestGuardianContainsGrandchildAfterChildExit(t *testing.T) {
	dir := t.TempDir()
	pidFile := filepath.Join(dir, "grandchild")
	parent, _ := owned.Current()
	wire, _ := json.Marshal(parent)
	script := "sleep 60 & echo $! > '" + pidFile + "'; exit 0"
	cmd := exec.Command(os.Args[0], "-test.run=^TestGuardianHelper$")
	cmd.Env = append(os.Environ(), "KLIP_TEST_GUARD_HELPER=guard", "KLIP_TEST_PARENT="+string(wire), "KLIP_TEST_COMMAND=/bin/sh\x1f-c\x1f"+script)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	log, e := os.Create(filepath.Join(dir, "output"))
	if e != nil {
		t.Fatal(e)
	}
	defer log.Close()
	cmd.Stdout = log
	cmd.Stderr = log
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	guard, _ := owned.ReadIdentity(cmd.Process.Pid)
	t.Cleanup(func() {
		if guard.Matches() {
			_ = syscall.Kill(-guard.PID, syscall.SIGKILL)
		}
	})
	pid, e := strconv.Atoi(strings.TrimSpace(string(waitFile(t, pidFile))))
	if e != nil {
		t.Fatal(e)
	}
	grand, _ := owned.ReadIdentity(pid)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(13 * time.Second):
		t.Fatal("guardian did not contain exited child group")
	}
	if grand.PID != 0 && alive(grand) {
		t.Fatal("grandchild survived leader exit")
	}
	data, _ := os.ReadFile(log.Name())
	if !strings.Contains(string(data), `"exitCode":0`) || !strings.Contains(string(data), `"terminationRequested":false`) {
		t.Fatal("lost normal child exit", string(data))
	}
}

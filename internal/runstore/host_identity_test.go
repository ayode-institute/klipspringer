// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package runstore

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/ayode-institute/klipspringer/internal/record"
	"github.com/ayode-institute/klipspringer/internal/redact"
	"github.com/ayode-institute/klipspringer/internal/testutil"
)

func TestMountedReferenceUsesOpaqueHostIdentity(t *testing.T) {
	mount, _ := testutil.Mount(t)
	state := t.TempDir()
	if e := os.Chmod(state, 0700); e != nil {
		t.Fatal(e)
	}
	run, e := Create(state, mount, "reviewer", redact.NewRedactor(nil))
	if e != nil {
		t.Fatal(e)
	}
	defer run.Close()
	machine, e := os.ReadFile("/etc/machine-id")
	if e != nil {
		t.Fatal(e)
	}
	host, e := record.HostID(string(machine))
	if e != nil {
		t.Fatal(e)
	}
	root, e := os.OpenRoot(run.Path)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()

	b, e := os.ReadFile(filepath.Join(mount, run.Relative, "registry-v2", "s00000000000000000001", "@events"))
	if e != nil {
		t.Fatal(e)
	}
	lines := bytes.Split(bytes.TrimSpace(b), []byte{'\n'})
	if len(lines) != 2 {
		t.Fatal("expected one event and metadata")
	}
	decoded, e := record.Decode(lines[0])
	if e != nil {
		t.Fatal(e)
	}
	if decoded.CaptureEvent.Artifact.Host != host {
		t.Fatal("reference host is not the opaque host identity")
	}
	// The row's own claim about the bytes it points at is checked, not trusted.
	if e = record.VerifyExtent(context.Background(), root, decoded.CaptureEvent.Artifact); e != nil {
		t.Fatal(e)
	}
	if e = run.Close(); e != nil {
		t.Fatal(e)
	}
	reopened, e := OpenPath(run.Path, mount, redact.NewRedactor(nil))
	if e != nil {
		t.Fatal("opaque host must survive reopen", e)
	}
	defer reopened.Close()
	if reopened.HostID != host || reopened.Host != run.Host {
		t.Fatal("reopen identity changed")
	}
	if e = reopened.Store.Replay(); e != nil {
		t.Fatal(e)
	}
	after, e := os.ReadFile(filepath.Join(mount, run.Relative, "registry-v2", "s00000000000000000001", "@events"))
	if e != nil || !bytes.Equal(b, after) {
		t.Fatal("replay changed reference bytes", e)
	}
	if bytes.Contains(b, bytes.TrimSpace(machine)) {
		t.Fatal("machine identity leaked")
	}
}

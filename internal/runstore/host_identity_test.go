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
	"github.com/ayode-institute/klipspringer/journal"
)

func TestReferenceUsesOpaqueHostIdentity(t *testing.T) {
	state := t.TempDir()
	if e := os.Chmod(state, 0700); e != nil {
		t.Fatal(e)
	}
	run, e := Create(state, "reviewer", redact.NewRedactor(nil))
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

	ref, e := run.Store.CommittedReference(1)
	if e != nil {
		t.Fatal(e)
	}
	if ref.Host != host {
		t.Fatal("reference host is not the opaque host identity")
	}
	// The row's own claim about the bytes it points at is checked, not trusted.
	event, e := journal.ReferenceOf(context.Background(), run.Path, ref)
	if e != nil || event.Sequence != 1 {
		t.Fatalf("committed reference did not verify: %+v %v", event, e)
	}
	journalPath := filepath.Join(run.Path, "journal", filepath.Base(ref.Path))
	before, e := os.ReadFile(journalPath)
	if e != nil {
		t.Fatal(e)
	}
	if e = run.Close(); e != nil {
		t.Fatal(e)
	}
	reopened, e := OpenPath(run.Path, redact.NewRedactor(nil))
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
	after, e := os.ReadFile(journalPath)
	if e != nil || !bytes.Equal(before, after) {
		t.Fatal("replay changed raw journal bytes", e)
	}
	if bytes.Contains(before, bytes.TrimSpace(machine)) {
		t.Fatal("machine identity leaked")
	}
}

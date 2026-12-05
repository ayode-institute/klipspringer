// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package launchspec

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func writeFile(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("fixture"), mode); err != nil {
		t.Fatal(err)
	}
}

func validSpec(t *testing.T) *Spec {
	t.Helper()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "read.txt"), 0o644)
	writeFile(t, filepath.Join(root, "script.sh"), 0o755)
	tool := filepath.Join(root, "tool")
	writeFile(t, tool, 0o755)
	return &Spec{
		Version:          Version,
		WorkingDirectory: root,
		Repository:       &Repository{URL: "https://example.invalid/repo.git", Branch: "feature/test"},
		Permissions: Permissions{
			Read:    []string{"read.txt"},
			Write:   []string{"new.txt"},
			Execute: []string{"script.sh"},
		},
		Network:      []NetworkGrant{{Host: "example.invalid", Port: 443, Protocol: "tcp"}},
		Tools:        []Tool{{Name: "fixture", Path: "tool", Args: []string{"--fixed"}, Environment: []string{"GH_TOKEN"}}},
		Environment:  []string{"GH_TOKEN"},
		Instructions: "Use GH_TOKEN only for the requested repository operation.",
	}
}

func TestValidateAcceptsPreparedWorkspaceAndDefaultDeny(t *testing.T) {
	spec := validSpec(t)
	resolved, err := Validate(spec)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.WorkingDirectory != mustEval(t, spec.WorkingDirectory) {
		t.Fatalf("working directory = %q", resolved.WorkingDirectory)
	}
	if len(resolved.Write) != 1 || !strings.HasSuffix(resolved.Write[0], "/new.txt") {
		t.Fatalf("write grants = %#v", resolved.Write)
	}
	for _, want := range []string{"read.txt", "new.txt", "tool"} {
		if !hasSuffix(resolved.Read, "/"+want) {
			t.Fatalf("read grants %#v missing %s", resolved.Read, want)
		}
	}
	if len(resolved.Execute) != 2 || !hasSuffix(resolved.Execute, "/script.sh") || !hasSuffix(resolved.Execute, "/tool") {
		t.Fatalf("execute grants = %#v", resolved.Execute)
	}
	if len(resolved.Network) != 1 || resolved.Network[0].Port != 443 {
		t.Fatalf("network grants = %#v", resolved.Network)
	}
	if len(resolved.Tools) != 1 || resolved.Tools[0].Name != "fixture" {
		t.Fatalf("tools = %#v", resolved.Tools)
	}
	if resolved.Digest == "" {
		t.Fatal("digest is empty")
	}
}

func TestValidateEmptyGrantsStayDenied(t *testing.T) {
	spec := &Spec{Version: Version, WorkingDirectory: t.TempDir()}
	resolved, err := Validate(spec)
	if err != nil {
		t.Fatal(err)
	}
	if len(resolved.Read) != 0 || len(resolved.Write) != 0 || len(resolved.Execute) != 0 || len(resolved.Network) != 0 {
		t.Fatalf("default-deny was widened: %#v", resolved)
	}
}

func TestValidateWriteImpliesReadAndReadDoesNotImplyExecute(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "plain.txt"), 0o644)
	resolved, err := Validate(&Spec{Version: Version, WorkingDirectory: root, Permissions: Permissions{Write: []string{"plain.txt"}}})
	if err != nil {
		t.Fatal(err)
	}
	if !hasSuffix(resolved.Read, "/plain.txt") {
		t.Fatalf("write did not widen read: %#v", resolved.Read)
	}
	if len(resolved.Execute) != 0 {
		t.Fatalf("read/write implied execute: %#v", resolved.Execute)
	}
	_, err = Validate(&Spec{Version: Version, WorkingDirectory: root, Permissions: Permissions{Read: []string{"plain.txt"}, Execute: []string{"plain.txt"}}})
	if !errors.Is(err, ErrLaunchSpec) {
		t.Fatalf("non-executable file accepted as execute grant: %v", err)
	}
}

func TestValidateWriteRequiresExistingParent(t *testing.T) {
	root := t.TempDir()
	_, err := Validate(&Spec{Version: Version, WorkingDirectory: root, Permissions: Permissions{Write: []string{"missing/leaf.txt"}}})
	if !errors.Is(err, ErrLaunchSpec) {
		t.Fatalf("write with missing parent accepted: %v", err)
	}
}

func TestValidateSymlinkGrantAndContainment(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "secret.txt"), 0o644)
	link := filepath.Join(root, "link.txt")
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if ContainedWithin(root, link) {
		t.Fatal("containment helper followed an escaping symlink")
	}
	inside := filepath.Join(root, "inside.txt")
	writeFile(t, inside, 0o644)
	if !ContainedWithin(root, inside) {
		t.Fatal("containment helper rejected an inside path")
	}
	resolved, err := Validate(&Spec{Version: Version, WorkingDirectory: root, Permissions: Permissions{Read: []string{"link.txt"}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(resolved.Read) != 1 || resolved.Read[0] != mustEval(t, link) {
		t.Fatalf("symlink grant not resolved explicitly: %#v", resolved.Read)
	}
}

func TestValidateToolsMustBeExecutable(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "not-executable"), 0o644)
	_, err := Validate(&Spec{Version: Version, WorkingDirectory: root, Tools: []Tool{{Name: "bad", Path: "not-executable"}}})
	if !errors.Is(err, ErrLaunchSpec) {
		t.Fatalf("non-executable tool accepted: %v", err)
	}
	_, err = Validate(&Spec{Version: Version, WorkingDirectory: root, Tools: []Tool{{Name: "missing", Path: "missing"}}})
	if !errors.Is(err, ErrLaunchSpec) {
		t.Fatalf("missing tool accepted: %v", err)
	}
}

func TestValidateNetworkDefaultDenyAndGrants(t *testing.T) {
	root := t.TempDir()
	resolved, err := Validate(&Spec{Version: Version, WorkingDirectory: root})
	if err != nil || len(resolved.Network) != 0 {
		t.Fatalf("empty network was not denied: %#v %v", resolved, err)
	}
	for _, grant := range []NetworkGrant{
		{Host: "example.invalid", Port: 443, Protocol: "tcp"},
		{Host: "192.0.2.1", Port: 8443, Protocol: "udp"},
		{Host: "10.0.0.0/8", Port: 443, Protocol: "tcp"},
		{Host: "*", Port: 53, Protocol: "udp"},
	} {
		if _, err := Validate(&Spec{Version: Version, WorkingDirectory: root, Network: []NetworkGrant{grant}}); err != nil {
			t.Fatalf("valid grant %#v refused: %v", grant, err)
		}
	}
	for _, grant := range []NetworkGrant{
		{Host: "", Port: 443, Protocol: "tcp"},
		{Host: "bad host", Port: 443, Protocol: "tcp"},
		{Host: "example.invalid", Port: 0, Protocol: "tcp"},
		{Host: "example.invalid", Port: 443, Protocol: "icmp"},
		{Host: "-bad.example", Port: 443, Protocol: "tcp"},
	} {
		if _, err := Validate(&Spec{Version: Version, WorkingDirectory: root, Network: []NetworkGrant{grant}}); !errors.Is(err, ErrLaunchSpec) {
			t.Fatalf("invalid grant %#v accepted: %v", grant, err)
		}
	}
	resolved, err = Validate(&Spec{Version: Version, WorkingDirectory: root, Network: []NetworkGrant{
		{Host: "example.invalid", Port: 443, Protocol: "TCP"},
		{Host: "example.invalid", Port: 443, Protocol: "tcp"},
	}})
	if err != nil || len(resolved.Network) != 1 || resolved.Network[0].Protocol != "tcp" {
		t.Fatalf("duplicate network grant not normalized: %#v %v", resolved, err)
	}
}

func TestValidateEnvironmentNamesAndReservations(t *testing.T) {
	root := t.TempDir()
	resolved, err := Validate(&Spec{Version: Version, WorkingDirectory: root, Environment: []string{"GH_TOKEN", "GH_TOKEN", "CUSTOM_VALUE"}})
	if err != nil || strings.Join(resolved.Environment, ",") != "CUSTOM_VALUE,GH_TOKEN" {
		t.Fatalf("environment = %#v, %v", resolved.Environment, err)
	}
	for _, name := range []string{"1BAD", "BAD-NAME", "KLIP_INTERNAL", "MODELROUTER_TOKEN", "OPENCODE_HOME"} {
		if _, err := Validate(&Spec{Version: Version, WorkingDirectory: root, Environment: []string{name}}); !errors.Is(err, ErrLaunchSpec) {
			t.Fatalf("environment %q accepted: %v", name, err)
		}
	}
}

func TestValidateRepositoryProvenanceOnly(t *testing.T) {
	root := t.TempDir()
	resolved, err := Validate(&Spec{Version: Version, WorkingDirectory: root, Repository: &Repository{URL: "https://example.invalid/repo.git", Branch: "main"}})
	if err != nil || resolved.Repository == nil || resolved.Repository.Branch != "main" {
		t.Fatalf("repository provenance = %#v, %v", resolved.Repository, err)
	}
	if resolved, err := Validate(&Spec{Version: Version, WorkingDirectory: root, Repository: &Repository{URL: "ssh://git@example.invalid/repo.git", Branch: "main"}}); err != nil || resolved.Repository == nil {
		t.Fatalf("ssh repository URL refused: %v", err)
	}
	for _, repo := range []*Repository{
		{URL: "https://user:secret@example.invalid/repo.git"},
		{URL: "https://token@example.invalid/repo.git"},
		{URL: "file:///tmp/repo"},
		{Branch: "-bad"},
		{Branch: "a..b"},
		{Branch: "bad branch"},
	} {
		if _, err := Validate(&Spec{Version: Version, WorkingDirectory: root, Repository: repo}); !errors.Is(err, ErrLaunchSpec) {
			t.Fatalf("invalid repository %#v accepted: %v", repo, err)
		}
	}
}

func TestLoadRefusesUnknownFieldsIncludingSHAAndTrailingDocuments(t *testing.T) {
	root := t.TempDir()
	base := `{"version":1,"working_directory":` + quote(root) + `,"permissions":{}}`
	for _, body := range []string{
		`{"version":1,"working_directory":` + quote(root) + `,"permissions":{},"sha":"deadbeef"}`,
		base + ` {"version":1}`,
		`{"version":2,"working_directory":` + quote(root) + `,"permissions":{}}`,
	} {
		path := filepath.Join(t.TempDir(), "spec.json")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); !errors.Is(err, ErrLaunchSpec) {
			t.Fatalf("invalid document accepted: %s -> %v", body, err)
		}
	}
}

func TestValidateDigestIsStableAndSensitive(t *testing.T) {
	spec := validSpec(t)
	first, err := Validate(spec)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Validate(spec)
	if err != nil {
		t.Fatal(err)
	}
	if first.Digest != second.Digest {
		t.Fatalf("digest changed: %s != %s", first.Digest, second.Digest)
	}
	if err := os.WriteFile(filepath.Join(spec.WorkingDirectory, "extra.txt"), []byte("fixture"), 0o644); err != nil {
		t.Fatal(err)
	}
	spec.Permissions.Read = append(spec.Permissions.Read, "extra.txt")
	third, err := Validate(spec)
	if err != nil {
		t.Fatal(err)
	}
	if first.Digest == third.Digest {
		t.Fatal("digest did not change after a new grant")
	}
}

func TestValidateInstructionsBounds(t *testing.T) {
	root := t.TempDir()
	_, err := Validate(&Spec{Version: Version, WorkingDirectory: root, Instructions: strings.Repeat("x", MaxInstructionsBytes+1)})
	if !errors.Is(err, ErrLaunchSpec) {
		t.Fatalf("oversized instructions accepted: %v", err)
	}
	_, err = Validate(&Spec{Version: Version, WorkingDirectory: root, Instructions: "nul\x00"})
	if !errors.Is(err, ErrLaunchSpec) {
		t.Fatalf("NUL instructions accepted: %v", err)
	}
}

func TestValidateRelativeGrantCannotEscapeWorkspace(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	writeFile(t, filepath.Join(outside, "secret.txt"), 0o644)
	_, err := Validate(&Spec{Version: Version, WorkingDirectory: root, Permissions: Permissions{Read: []string{"../" + filepath.Base(outside) + "/secret.txt"}}})
	if !errors.Is(err, ErrLaunchSpec) {
		t.Fatalf("relative escaping grant accepted: %v", err)
	}
	// An explicit absolute grant outside the workspace is allowed for tools.
	if _, err := Validate(&Spec{Version: Version, WorkingDirectory: root, Permissions: Permissions{Read: []string{filepath.Join(outside, "secret.txt")}}}); err != nil {
		t.Fatalf("explicit absolute grant refused: %v", err)
	}
}

func TestValidateRelativeReadResolvesUnderWorkspace(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "nested", "read.txt"), 0o644)
	resolved, err := Validate(&Spec{Version: Version, WorkingDirectory: root, Permissions: Permissions{Read: []string{"nested/read.txt"}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(resolved.Read) != 1 || resolved.Read[0] != filepath.Join(mustEval(t, root), "nested", "read.txt") {
		t.Fatalf("relative read = %#v", resolved.Read)
	}
}

func mustEval(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

func hasSuffix(values []string, suffix string) bool {
	for _, value := range values {
		if strings.HasSuffix(value, suffix) {
			return true
		}
	}
	return false
}

func quote(value string) string {
	return strconv.Quote(value)
}

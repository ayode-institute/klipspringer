// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package launchspec defines the client-supplied OpenCode launch contract.
//
// The client prepares the workspace and supplies every executable grant. This
// package validates the document and resolves its paths; it never clones,
// checks out, resets, cleans, installs, or otherwise mutates the workspace.
// Empty read/write/execute/network lists mean DENY, not "unspecified".
//
// Validation only: this package does not enforce the grants at the process
// boundary. Enforcement is deferred; callers must not represent a validated
// document as an enforced sandbox.
package launchspec

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Version is the only accepted launch-specification version.
const Version = 1

// MaxBytes bounds the specification document before it is decoded.
const MaxBytes = 1 << 20

// MaxInstructionsBytes bounds the client-supplied agent instructions.
const MaxInstructionsBytes = 256 << 10

// ErrLaunchSpec marks every structural refusal from this package.
var ErrLaunchSpec = errors.New("launch specification refused")

// Spec is the version-1 launch document. Unknown members are refused.
type Spec struct {
	Version          int            `json:"version"`
	WorkingDirectory string         `json:"working_directory"`
	Repository       *Repository    `json:"repository,omitempty"`
	Permissions      Permissions    `json:"permissions"`
	Network          []NetworkGrant `json:"network,omitempty"`
	Tools            []Tool         `json:"tools,omitempty"`
	Environment      []string       `json:"environment,omitempty"`
	Instructions     string         `json:"instructions,omitempty"`
}

// Repository is optional provenance only. It is never used to materialize or
// move the client-prepared workspace, and no exact commit is required.
type Repository struct {
	URL    string `json:"url,omitempty"`
	Branch string `json:"branch,omitempty"`
}

// Permissions is a default-deny filesystem grant set. A write grant also grants
// read for the same path. A read grant never grants execute.
type Permissions struct {
	Read    []string `json:"read,omitempty"`
	Write   []string `json:"write,omitempty"`
	Execute []string `json:"execute,omitempty"`
}

// NetworkGrant is one explicit external destination. The controller's own
// loopback Blesbok endpoint is internal and is not represented here.
type NetworkGrant struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Protocol string `json:"protocol"`
}

// Tool is an already-prepared executable made available to OpenCode. Its own
// path is granted read and execute; its arguments are passed literally.
type Tool struct {
	Name        string   `json:"name"`
	Path        string   `json:"path"`
	Args        []string `json:"args,omitempty"`
	Environment []string `json:"environment,omitempty"`
}

// ResolvedTool is a validated tool with an absolute, symlink-resolved path.
type ResolvedTool struct {
	Name        string
	Path        string
	Args        []string
	Environment []string
}

// Resolved is the validated form used by the controller. Read has been
// widened by the write grants and by each tool's own path.
type Resolved struct {
	Spec
	WorkingDirectory string
	Read             []string
	Write            []string
	Execute          []string
	Tools            []ResolvedTool
	Digest           string
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Load reads and decodes one version-1 specification. Unknown members,
// trailing documents and oversized inputs are refused.
func Load(path string) (*Spec, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, refuse("path: %v", err)
	}
	f, err := os.Open(abs)
	if err != nil {
		return nil, refuse("open: %v", err)
	}
	defer f.Close()
	decoder := json.NewDecoder(io.LimitReader(f, MaxBytes+1))
	decoder.DisallowUnknownFields()
	var spec Spec
	if err := decoder.Decode(&spec); err != nil {
		return nil, refuse("decode: %v", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, refuse("decode: expected exactly one JSON document")
	}
	if spec.Version != Version {
		return nil, refuse("version: expected %d, got %d", Version, spec.Version)
	}
	return &spec, nil
}

// ValidateFile loads and validates one specification.
func ValidateFile(path string) (*Resolved, error) {
	spec, err := Load(path)
	if err != nil {
		return nil, err
	}
	return Validate(spec)
}

// Validate resolves and checks a specification without mutating the workspace.
func Validate(spec *Spec) (*Resolved, error) {
	if spec == nil {
		return nil, refuse("nil specification")
	}
	if spec.Version != Version {
		return nil, refuse("version: expected %d, got %d", Version, spec.Version)
	}
	root, err := preparedDirectory(spec.WorkingDirectory)
	if err != nil {
		return nil, err
	}
	repository, err := validateRepository(spec.Repository)
	if err != nil {
		return nil, err
	}
	if len(spec.Instructions) > MaxInstructionsBytes {
		return nil, refuse("instructions: %d bytes exceeds %d", len(spec.Instructions), MaxInstructionsBytes)
	}
	if strings.ContainsRune(spec.Instructions, '\x00') {
		return nil, refuse("instructions: NUL is not allowed")
	}

	permissions, err := validatePermissions(root, spec.Permissions)
	if err != nil {
		return nil, err
	}
	network, err := validateNetwork(spec.Network)
	if err != nil {
		return nil, err
	}
	environment, err := validateEnvironment(spec.Environment)
	if err != nil {
		return nil, err
	}
	tools, toolRead, toolExecute, err := validateTools(root, spec.Tools)
	if err != nil {
		return nil, err
	}
	permissions.Read = merge(permissions.Read, toolRead...)
	permissions.Execute = merge(permissions.Execute, toolExecute...)
	// A write grant also grants read for the same path.
	permissions.Read = merge(permissions.Read, permissions.Write...)
	permissions.Read = sortedUnique(permissions.Read)
	permissions.Write = sortedUnique(permissions.Write)
	permissions.Execute = sortedUnique(permissions.Execute)

	resolved := &Resolved{
		Spec: Spec{
			Version:          Version,
			WorkingDirectory: root,
			Repository:       repository,
			Permissions:      permissions,
			Network:          network,
			Tools:            append([]Tool(nil), spec.Tools...),
			Environment:      environment,
			Instructions:     spec.Instructions,
		},
		WorkingDirectory: root,
		Read:             permissions.Read,
		Write:            permissions.Write,
		Execute:          permissions.Execute,
		Tools:            tools,
	}
	digest, err := digest(resolved)
	if err != nil {
		return nil, err
	}
	resolved.Digest = digest
	return resolved, nil
}

func preparedDirectory(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", refuse("working_directory: required")
	}
	if strings.ContainsRune(raw, '\x00') {
		return "", refuse("working_directory: NUL is not allowed")
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", refuse("working_directory: %v", err)
	}
	abs = filepath.Clean(abs)
	info, err := os.Stat(abs)
	if err != nil {
		return "", refuse("working_directory: %v", err)
	}
	if !info.IsDir() {
		return "", refuse("working_directory: %q is not a directory", abs)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", refuse("working_directory: %v", err)
	}
	return resolved, nil
}

func validateRepository(repo *Repository) (*Repository, error) {
	if repo == nil {
		return nil, nil
	}
	out := &Repository{URL: strings.TrimSpace(repo.URL), Branch: strings.TrimSpace(repo.Branch)}
	if out.URL != "" {
		parsed, err := url.Parse(out.URL)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" {
			return nil, refuse("repository.url: invalid absolute URL")
		}
		switch parsed.Scheme {
		case "https", "http", "ssh", "git":
		default:
			return nil, refuse("repository.url: unsupported scheme %q", parsed.Scheme)
		}
		if parsed.User != nil {
			if _, hasPassword := parsed.User.Password(); hasPassword || parsed.Scheme == "https" || parsed.Scheme == "http" {
				return nil, refuse("repository.url: credentials in the URL are not allowed")
			}
		}
	}
	if out.Branch != "" {
		if err := validateBranch(out.Branch); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func validateBranch(branch string) error {
	if strings.HasPrefix(branch, "-") || strings.HasSuffix(branch, "/") || strings.HasSuffix(branch, ".") {
		return refuse("repository.branch: invalid ref %q", branch)
	}
	if strings.Contains(branch, "..") || strings.Contains(branch, "@{") {
		return refuse("repository.branch: invalid ref %q", branch)
	}
	if strings.ContainsAny(branch, " \t\r\n\\~^:?*[") {
		return refuse("repository.branch: invalid ref %q", branch)
	}
	for _, r := range branch {
		if r < 0x20 || r == 0x7f {
			return refuse("repository.branch: control character in %q", branch)
		}
	}
	return nil
}

func validatePermissions(root string, grants Permissions) (Permissions, error) {
	var out Permissions
	var err error
	if out.Read, err = resolveGrants(root, grants.Read, true, false); err != nil {
		return Permissions{}, err
	}
	if out.Write, err = resolveGrants(root, grants.Write, false, false); err != nil {
		return Permissions{}, err
	}
	if out.Execute, err = resolveGrants(root, grants.Execute, true, true); err != nil {
		return Permissions{}, err
	}
	return out, nil
}

func resolveGrants(root string, raw []string, mustExist, executable bool) ([]string, error) {
	out := make([]string, 0, len(raw))
	for _, value := range raw {
		resolved, err := resolveGrant(root, value, mustExist, executable)
		if err != nil {
			return nil, err
		}
		out = append(out, resolved)
	}
	return sortedUnique(out), nil
}

func resolveGrant(root, raw string, mustExist, executable bool) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", refuse("permission: empty path")
	}
	if strings.ContainsRune(value, '\x00') {
		return "", refuse("permission: path contains NUL")
	}
	relative := !filepath.IsAbs(value)
	abs := value
	if relative {
		abs = filepath.Join(root, abs)
	}
	abs = filepath.Clean(abs)
	if !filepath.IsAbs(abs) {
		return "", refuse("permission: %q is not absolute after resolution", raw)
	}
	if relative && !withinLexical(root, abs) {
		return "", refuse("permission: relative path %q escapes the working directory", raw)
	}
	info, err := os.Lstat(abs)
	if err != nil {
		if os.IsNotExist(err) && !mustExist {
			parent, parentErr := filepath.EvalSymlinks(filepath.Dir(abs))
			if parentErr != nil {
				return "", refuse("permission: %q has no existing parent: %v", raw, parentErr)
			}
			return filepath.Join(parent, filepath.Base(abs)), nil
		}
		return "", refuse("permission: %q: %v", raw, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		resolved, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return "", refuse("permission: %q: %v", raw, err)
		}
		abs = resolved
		info, err = os.Stat(abs)
		if err != nil {
			return "", refuse("permission: %q: %v", raw, err)
		}
	}
	if executable {
		if info.IsDir() {
			return abs, nil
		}
		if !info.Mode().IsRegular() || info.Mode()&0111 == 0 {
			return "", refuse("permission: %q is not executable", raw)
		}
	}
	return abs, nil
}

func validateNetwork(raw []NetworkGrant) ([]NetworkGrant, error) {
	out := make([]NetworkGrant, 0, len(raw))
	seen := map[string]bool{}
	for _, grant := range raw {
		host := strings.TrimSpace(grant.Host)
		protocol := strings.ToLower(strings.TrimSpace(grant.Protocol))
		if host == "" {
			return nil, refuse("network: host is required")
		}
		if strings.ContainsAny(host, " \t\r\n\x00") {
			return nil, refuse("network: invalid host %q", grant.Host)
		}
		if grant.Port < 1 || grant.Port > 65535 {
			return nil, refuse("network: port %d is outside 1..65535", grant.Port)
		}
		if protocol != "tcp" && protocol != "udp" {
			return nil, refuse("network: protocol %q must be tcp or udp", grant.Protocol)
		}
		if !validHost(host) {
			return nil, refuse("network: invalid host %q", host)
		}
		key := fmt.Sprintf("%s/%d/%s", strings.ToLower(host), grant.Port, protocol)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, NetworkGrant{Host: host, Port: grant.Port, Protocol: protocol})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Host != out[j].Host {
			return out[i].Host < out[j].Host
		}
		if out[i].Port != out[j].Port {
			return out[i].Port < out[j].Port
		}
		return out[i].Protocol < out[j].Protocol
	})
	return out, nil
}

func validHost(host string) bool {
	if host == "*" {
		return true
	}
	if net.ParseIP(host) != nil {
		return true
	}
	if _, _, err := net.ParseCIDR(host); err == nil {
		return true
	}
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	return true
}

func validateEnvironment(names []string) ([]string, error) {
	out := make([]string, 0, len(names))
	seen := map[string]bool{}
	for _, raw := range names {
		name := strings.TrimSpace(raw)
		if !envName.MatchString(name) {
			return nil, refuse("environment: invalid variable name %q", raw)
		}
		if reservedEnvironment(name) {
			return nil, refuse("environment: %q is reserved by the controller", name)
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	sort.Strings(out)
	return out, nil
}

func reservedEnvironment(name string) bool {
	upper := strings.ToUpper(name)
	return strings.HasPrefix(upper, "KLIP_") || strings.HasPrefix(upper, "MODELROUTER_") || strings.HasPrefix(upper, "OPENCODE_")
}

func validateTools(root string, raw []Tool) ([]ResolvedTool, []string, []string, error) {
	out := make([]ResolvedTool, 0, len(raw))
	var read, execute []string
	seen := map[string]bool{}
	for _, tool := range raw {
		name := strings.TrimSpace(tool.Name)
		if name == "" {
			return nil, nil, nil, refuse("tool: name is required")
		}
		if seen[name] {
			return nil, nil, nil, refuse("tool: duplicate name %q", name)
		}
		seen[name] = true
		path, err := resolveGrant(root, tool.Path, true, true)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("%w: tool %q: %v", ErrLaunchSpec, name, err)
		}
		for _, arg := range tool.Args {
			if strings.ContainsRune(arg, '\x00') {
				return nil, nil, nil, refuse("tool %q: argument contains NUL", name)
			}
		}
		env, err := validateEnvironment(tool.Environment)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("%w: tool %q: %v", ErrLaunchSpec, name, err)
		}
		out = append(out, ResolvedTool{Name: name, Path: path, Args: append([]string(nil), tool.Args...), Environment: env})
		read = append(read, path)
		execute = append(execute, path)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, read, execute, nil
}

func withinLexical(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func merge(base []string, add ...string) []string {
	out := append([]string(nil), base...)
	return append(out, add...)
}

func sortedUnique(values []string) []string {
	out := make([]string, 0, len(values))
	seen := map[string]bool{}
	for _, value := range values {
		if seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

func digest(resolved *Resolved) (string, error) {
	doc := struct {
		Version          int            `json:"version"`
		WorkingDirectory string         `json:"working_directory"`
		Repository       *Repository    `json:"repository,omitempty"`
		Read             []string       `json:"read"`
		Write            []string       `json:"write"`
		Execute          []string       `json:"execute"`
		Network          []NetworkGrant `json:"network"`
		Tools            []ResolvedTool `json:"tools"`
		Environment      []string       `json:"environment"`
		Instructions     string         `json:"instructions"`
	}{
		Version:          Version,
		WorkingDirectory: resolved.WorkingDirectory,
		Repository:       resolved.Spec.Repository,
		Read:             resolved.Read,
		Write:            resolved.Write,
		Execute:          resolved.Execute,
		Network:          resolved.Spec.Network,
		Tools:            resolved.Tools,
		Environment:      resolved.Spec.Environment,
		Instructions:     resolved.Spec.Instructions,
	}
	b, err := json.Marshal(doc)
	if err != nil {
		return "", refuse("digest: %v", err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// Summary is the non-secret projection printed by validate-launch-spec.
type Summary struct {
	Version          int            `json:"version"`
	WorkingDirectory string         `json:"workingDirectory"`
	Repository       *Repository    `json:"repository,omitempty"`
	Read             []string       `json:"read"`
	Write            []string       `json:"write"`
	Execute          []string       `json:"execute"`
	Network          []NetworkGrant `json:"network"`
	Tools            []string       `json:"tools"`
	Environment      []string       `json:"environment"`
	Digest           string         `json:"digest"`
}

// Summary projects the resolved specification without carrying instructions
// or any credential value.
func (r *Resolved) Summary() Summary {
	if r == nil {
		return Summary{}
	}
	tools := make([]string, 0, len(r.Tools))
	for _, tool := range r.Tools {
		tools = append(tools, tool.Name)
	}
	return Summary{
		Version:          Version,
		WorkingDirectory: r.WorkingDirectory,
		Repository:       r.Repository,
		Read:             append([]string(nil), r.Read...),
		Write:            append([]string(nil), r.Write...),
		Execute:          append([]string(nil), r.Execute...),
		Network:          append([]NetworkGrant(nil), r.Spec.Network...),
		Tools:            tools,
		Environment:      append([]string(nil), r.Spec.Environment...),
		Digest:           r.Digest,
	}
}

// ContainedWithin reports whether target resolves inside root. It is the
// enforcement helper for grants that contain symlinks; it never follows a
// target outside the resolved root.
func ContainedWithin(root, target string) bool {
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	target, err = filepath.EvalSymlinks(target)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func refuse(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrLaunchSpec, fmt.Sprintf(format, args...))
}

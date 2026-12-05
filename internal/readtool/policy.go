// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package readtool reads original files through frozen grants without creating
// replacement files. Pagination is a response property, not a storage format.
package readtool

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

var ErrRead = errors.New("original file read refused")

// ErrRange reports a cursor past the end of the file. It is the CALLER's mistake,
// not a refusal, and it is kept distinct so the reader can say so instead of
// reporting a permission failure for an arithmetic slip.
var ErrRange = errors.New("read offset beyond the end of the file")

type Rule struct {
	Action   string `json:"action"`
	Resource string `json:"resource"`
	Effect   string `json:"effect"`
}

type Policy struct {
	Version        int      `json:"version"`
	Root           string   `json:"root"`
	OriginalHome   string   `json:"originalHome"`
	ProtectedRoots []string `json:"protectedRoots"`
	Disabled       bool     `json:"disabled"`
	Rules          []Rule   `json:"rules"`
}

type Grant struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
}

func validText(s string) bool {
	return s != "" && utf8.ValidString(s) && !strings.ContainsAny(s, "\x00\r\n")
}

func inside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) && !filepath.IsAbs(rel)
}

func canonical(path string) bool {
	actual, err := filepath.EvalSymlinks(path)
	return validText(path) && filepath.IsAbs(path) && filepath.Clean(path) == path && err == nil && actual == path
}

func (p Policy) validate() error {
	if p.Version != 1 || !canonical(p.Root) || !validText(p.OriginalHome) || !filepath.IsAbs(p.OriginalHome) || filepath.Clean(p.OriginalHome) != p.OriginalHome || p.ProtectedRoots == nil || p.Rules == nil || len(p.Rules) > 4096 || len(p.ProtectedRoots) > 4096 {
		return ErrRead
	}
	for _, root := range p.ProtectedRoots {
		if !validText(root) || !filepath.IsAbs(root) || filepath.Clean(root) != root {
			return ErrRead
		}
		// Missing credential directories remain protected. Existing ancestors
		// must resolve to the same spelling; dangling links are never accepted.
		for current := root; ; current = filepath.Dir(current) {
			_, err := os.Lstat(current)
			if err == nil {
				if !canonical(current) {
					return ErrRead
				}
				break
			}
			if !os.IsNotExist(err) || filepath.Dir(current) == current {
				return ErrRead
			}
		}
	}
	for _, r := range p.Rules {
		if !validText(r.Action) || !validText(r.Resource) || (r.Effect != "allow" && r.Effect != "deny" && r.Effect != "ask") {
			return ErrRead
		}
	}
	return nil
}

// wildcard matches the native JavaScript UTF-16 wildcard grammar: brackets
// are literal, * spans separators, and ? matches one UTF-16 code unit.
func wildcard(pattern, value string) bool {
	pattern, value = strings.ReplaceAll(pattern, "\\", "/"), strings.ReplaceAll(value, "\\", "/")
	if strings.HasSuffix(pattern, " *") && wildcard(strings.TrimSuffix(pattern, " *"), value) {
		return true
	}
	p, v := utf16.Encode([]rune(pattern)), utf16.Encode([]rune(value))
	i, j, star, retry := 0, 0, -1, 0
	for j < len(v) {
		switch {
		case i < len(p) && p[i] != '*' && (p[i] == '?' || p[i] == v[j]):
			i++
			j++
		case i < len(p) && p[i] == '*':
			star = i
			i++
			retry = j
		case star >= 0:
			retry++
			j = retry
			i = star + 1
		default:
			return false
		}
	}
	for i < len(p) && p[i] == '*' {
		i++
	}
	return i == len(p)
}

func (p Policy) restriction(r Rule, action, path string) bool {
	if r.Effect == "allow" || !wildcard(r.Action, action) {
		return false
	}
	resource := r.Resource
	if resource == "~" || resource == "$HOME" {
		resource = p.OriginalHome
	} else if strings.HasPrefix(resource, "~/") {
		resource = filepath.Join(p.OriginalHome, resource[2:])
	} else if strings.HasPrefix(resource, "$HOME/") {
		resource = filepath.Join(p.OriginalHome, resource[6:])
	}
	rel, _ := filepath.Rel(p.Root, path)
	if wildcard(resource, path) || wildcard(resource, rel) {
		return true
	}
	absolute := resource
	if !filepath.IsAbs(absolute) {
		absolute = filepath.Join(p.Root, absolute)
	}
	absolute = filepath.Clean(absolute)
	prefix := absolute
	if index := strings.IndexAny(prefix, "*?"); index >= 0 {
		prefix = filepath.Dir(prefix[:index])
	}
	for {
		if resolved, err := filepath.EvalSymlinks(prefix); err == nil {
			return wildcard(resolved+absolute[len(prefix):], path)
		}
		parent := filepath.Dir(prefix)
		if parent == prefix {
			return false
		}
		prefix = parent
	}
}

func (p Policy) denied(path, operation string) bool {
	if p.Disabled {
		return true
	}
	rel, _ := filepath.Rel(p.Root, path)
	external := filepath.Join(filepath.Dir(path), "*")
	for _, r := range p.Rules {
		if r.Effect == "allow" {
			continue
		}
		if r.Action == "tool.use" {
			for _, value := range []string{"read:" + path, "read:" + rel, "external_directory:" + external, "repo_" + operation, "repo_" + operation + ":" + path, "repo_" + operation + ":" + rel} {
				if wildcard(r.Resource, value) {
					return true
				}
			}
			action, resource, ok := strings.Cut(r.Resource, ":")
			if !ok {
				continue
			}
			r = Rule{action, resource, "deny"}
		}
		if p.restriction(r, "read", path) || p.restriction(r, "external_directory", external) || p.restriction(r, "repo_"+operation, path) {
			return true
		}
	}
	return false
}

func (p Policy) protected(path string) bool {
	for _, root := range append([]string{"/proc", "/sys", "/dev"}, p.ProtectedRoots...) {
		if inside(root, path) {
			return true
		}
	}
	for _, part := range strings.Split(path, string(os.PathSeparator)) {
		s := strings.ToLower(part)
		switch s {
		case ".git", ".ssh", ".gnupg", ".aws", ".azure", ".config", ".local", ".claude", ".agents", ".opencode", "opencode.json", "opencode.jsonc", "auth.json", "credentials", "credentials.json", "service.json", "service.config.json", ".claude.json":
			return true
		}
		if s == ".env" || strings.HasPrefix(s, ".env.") {
			return true
		}
		for _, suffix := range []string{".db", ".db-wal", ".db-shm", ".pem", ".key"} {
			if strings.HasSuffix(s, suffix) {
				return true
			}
		}
	}
	return false
}

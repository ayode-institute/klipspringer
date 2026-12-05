// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

// Package envpolicy turns a declared environment into the environment a child
// process actually receives, and into the value set a log redactor can use.
//
// The declaration is the client's: which keys a launch needs, which are optional,
// and which are secrets. This package owns the mechanism and has no vocabulary of
// its own. Three properties follow, and each is the point of doing it this way:
//
//   - An undeclared key is ABSENT from the child environment, not merely
//     discouraged. Inheritance is bounded by the declaration and by a fixed set.
//   - A missing required key is refused BY NAME before anything launches, so an
//     unconfigured host fails with a diagnosis rather than mid-run.
//   - Redaction is built from declared values instead of guessed from names, and
//     covers the encodings a transcript actually contains (raw, URL-escaped,
//     base64) rather than the raw value alone.
package envpolicy

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
)

// Version is the only declaration version this package accepts.
const Version = 1

// Placeholder renders a redacted value. The secret's declared name is carried so a
// reader knows WHICH value was removed without seeing any of it.
func Placeholder(name string) string { return "[REDACTED:" + name + "]" }

// Inheritable is the fixed set of host keys a launch may inherit. Everything else
// must be declared explicitly, so "the operator's shell happened to export it" can
// never be the reason a child process sees a value.
var Inheritable = map[string]bool{
	"PATH": true, "HOME": true, "LANG": true, "LC_ALL": true,
	"TZ": true, "TMPDIR": true, "TERM": true, "USER": true, "SHELL": true,
}

var (
	keyPattern   = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
	labelPattern = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
)

// Entry declares one environment key.
type Entry struct {
	Source  string `json:"source"`
	Default string `json:"default,omitempty"`
	Secret  bool   `json:"secret,omitempty"`
}

// Secret declares one value a redactor must remove, and how to find it.
type Secret struct {
	Name      string `json:"name"`
	Source    string `json:"source"`
	Env       string `json:"env,omitempty"`
	MinLength int    `json:"minLength,omitempty"`
}

// Declaration is one role's declared environment.
type Declaration struct {
	Version  int              `json:"version"`
	Inherit  []string         `json:"inherit,omitempty"`
	Required map[string]Entry `json:"required,omitempty"`
	Optional map[string]Entry `json:"optional,omitempty"`
	Secrets  []Secret         `json:"secrets,omitempty"`
}

// ErrPolicy classifies every declaration this package refuses.
var ErrPolicy = errors.New("environment declaration refused")

func refuse(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrPolicy, fmt.Sprintf(format, args...))
}

// Load reads and validates one declaration.
func Load(path string) (Declaration, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Declaration{}, refuse("%s: %v", path, err)
	}
	declaration, err := Parse(data)
	if err != nil {
		return Declaration{}, fmt.Errorf("%s: %w", path, err)
	}
	return declaration, nil
}

// Parse validates a declaration. A committed value is refused: a declaration that
// carries a secret is a secret at rest, in every clone and every backup.
func Parse(data []byte) (Declaration, error) {
	var declaration Declaration
	decoder := newStrictDecoder(data)
	if err := decoder.decode(&declaration); err != nil {
		return Declaration{}, refuse("%v", err)
	}
	if err := declaration.Validate(); err != nil {
		return Declaration{}, err
	}
	return declaration, nil
}

// Validate checks the declaration's invariants.
func (d Declaration) Validate() error {
	if d.Version != Version {
		return refuse("version must be %d", Version)
	}
	for _, name := range d.Inherit {
		if !Inheritable[name] {
			return refuse("inherit %q is outside the host's fixed set", name)
		}
	}
	declared := map[string]Entry{}
	for section, entries := range map[string]map[string]Entry{"required": d.Required, "optional": d.Optional} {
		for name, entry := range entries {
			if !keyPattern.MatchString(name) {
				return refuse("%s.%s must be an UPPER_CASE environment name", section, name)
			}
			if entry.Source != "env" {
				return refuse("%s.%s source must be env", section, name)
			}
			declared[name] = entry
		}
	}
	secretEnv := map[string]bool{}
	seen := map[string]bool{}
	for _, secret := range d.Secrets {
		if !labelPattern.MatchString(secret.Name) {
			return refuse("secret name %q must be a lowercase label", secret.Name)
		}
		if seen[secret.Name] {
			return refuse("secret %q is declared twice", secret.Name)
		}
		seen[secret.Name] = true
		switch secret.Source {
		case "env":
			if !keyPattern.MatchString(secret.Env) {
				return refuse("secret %q env %q must be an UPPER_CASE environment name", secret.Name, secret.Env)
			}
			if _, ok := declared[secret.Env]; !ok {
				return refuse("secret %q names %q, which is not declared in required or optional", secret.Name, secret.Env)
			}
			secretEnv[secret.Env] = true
		case "literal":
			if secret.MinLength < 1 {
				return refuse("literal secret %q must declare minLength", secret.Name)
			}
		default:
			return refuse("secret %q source must be env or literal", secret.Name)
		}
	}
	for name, entry := range declared {
		if entry.Secret && !secretEnv[name] {
			return refuse("%s is marked secret but names no secrets entry", name)
		}
	}
	return nil
}

// Built is the outcome of applying a declaration to a base environment.
type Built struct {
	// Env is the child's environment: inherited keys plus declared keys, and
	// nothing else.
	Env []string
	// Values holds every declared key's resolved value.
	Values map[string]string
	// Redactions maps a secret's literal text (and its common encodings) to the
	// placeholder that replaces it.
	Redactions map[string]string
}

// Build applies the declaration. literals supplies values for literal secrets; a
// literal may never come from the declaration itself.
func (d Declaration) Build(base []string, literals map[string]string) (Built, error) {
	if err := d.Validate(); err != nil {
		return Built{}, err
	}
	present := map[string]string{}
	for _, entry := range base {
		name, value, ok := strings.Cut(entry, "=")
		if ok {
			present[name] = value
		}
	}
	built := Built{Values: map[string]string{}, Redactions: map[string]string{}}
	include := map[string]string{}
	for _, name := range d.Inherit {
		if value, ok := present[name]; ok {
			include[name] = value
		}
	}
	for name, entry := range d.Required {
		value, ok := present[name]
		if !ok || value == "" {
			return Built{}, refuse("missing required environment key %q", name)
		}
		include[name] = value
		built.Values[name] = value
		_ = entry
	}
	for name, entry := range d.Optional {
		value, ok := present[name]
		if !ok || value == "" {
			value = entry.Default
		}
		if value != "" {
			include[name] = value
			built.Values[name] = value
		}
	}
	for _, secret := range d.Secrets {
		var value string
		switch secret.Source {
		case "env":
			value = built.Values[secret.Env]
		case "literal":
			value = literals[secret.Name]
			if len(value) < secret.MinLength {
				return Built{}, refuse("literal secret %q must be supplied at launch with at least %d characters",
					secret.Name, secret.MinLength)
			}
			if secret.Env != "" {
				include[secret.Env] = value
				built.Values[secret.Env] = value
			}
		}
		for _, form := range encodings(value) {
			built.Redactions[form] = Placeholder(secret.Name)
		}
	}
	names := make([]string, 0, len(include))
	for name := range include {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		built.Env = append(built.Env, name+"="+include[name])
	}
	return built, nil
}

// encodings returns the forms of a value that can appear in a transcript.
func encodings(value string) []string {
	if value == "" {
		return nil
	}
	forms := []string{value}
	if escaped := url.QueryEscape(value); escaped != value {
		forms = append(forms, escaped)
	}
	if encoded := base64.StdEncoding.EncodeToString([]byte(value)); encoded != value {
		forms = append(forms, encoded)
	}
	if encoded := base64.RawURLEncoding.EncodeToString([]byte(value)); encoded != value {
		forms = append(forms, encoded)
	}
	return forms
}

// Redact replaces every known secret form with its placeholder, longest first so a
// shorter encoding cannot leave a fragment of a longer value behind.
func Redact(text string, redactions map[string]string) string {
	forms := make([]string, 0, len(redactions))
	for form := range redactions {
		forms = append(forms, form)
	}
	sort.Slice(forms, func(i, j int) bool {
		if len(forms[i]) != len(forms[j]) {
			return len(forms[i]) > len(forms[j])
		}
		return forms[i] < forms[j]
	})
	for _, form := range forms {
		text = strings.ReplaceAll(text, form, redactions[form])
	}
	return text
}

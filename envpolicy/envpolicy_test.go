// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package envpolicy

import (
	"encoding/base64"
	"errors"
	"net/url"
	"strings"
	"testing"
)

const clean = `{
  "version": 1,
  "inherit": ["PATH", "HOME"],
  "required": {"GH_TOKEN": {"source": "env", "secret": true}},
  "optional": {"AWS_REGION": {"source": "env", "default": "us-east-1"}},
  "secrets": [
    {"name": "github-token", "source": "env", "env": "GH_TOKEN"},
    {"name": "pasted-token", "source": "literal", "minLength": 8}
  ]
}`

func parseClean(t *testing.T) Declaration {
	t.Helper()
	declaration, err := Parse([]byte(clean))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return declaration
}

func TestBuildInheritsOnlyWhatIsDeclared(t *testing.T) {
	built, err := parseClean(t).Build([]string{
		"PATH=/usr/bin", "HOME=/home/fixture", "GH_TOKEN=tok_123456789",
		"AWS_SECRET_ACCESS_KEY=never-declared", "LANG=en_US.UTF-8",
	}, map[string]string{"pasted-token": "tok_987654321"})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	joined := strings.Join(built.Env, "\n")
	for _, kept := range []string{"PATH=/usr/bin", "HOME=/home/fixture", "GH_TOKEN=tok_123456789", "AWS_REGION=us-east-1"} {
		if !strings.Contains(joined, kept) {
			t.Fatalf("%q was dropped from the child environment:\n%s", kept, joined)
		}
	}
	for _, dropped := range []string{"AWS_SECRET_ACCESS_KEY", "LANG="} {
		if strings.Contains(joined, dropped) {
			t.Fatalf("%q reached the child environment:\n%s", dropped, joined)
		}
	}
}

func TestMissingRequiredKeyIsRefusedByName(t *testing.T) {
	_, err := parseClean(t).Build([]string{"PATH=/usr/bin"}, map[string]string{"pasted-token": "tok_987654321"})
	if !errors.Is(err, ErrPolicy) || !strings.Contains(err.Error(), "GH_TOKEN") {
		t.Fatalf("Build = %v; want a refusal naming GH_TOKEN", err)
	}
}

func TestLiteralSecretMustBeSupplied(t *testing.T) {
	_, err := parseClean(t).Build([]string{"PATH=/usr/bin", "GH_TOKEN=tok_123456789"}, nil)
	if !errors.Is(err, ErrPolicy) || !strings.Contains(err.Error(), "pasted-token") {
		t.Fatalf("Build = %v; want a refusal naming the literal secret", err)
	}
}

func TestRedactCoversTheEncodingsATranscriptContains(t *testing.T) {
	value := "tok_123456789+/="
	built, err := parseClean(t).Build([]string{"PATH=/x", "GH_TOKEN=" + value},
		map[string]string{"pasted-token": "tok_987654321"})
	if err != nil {
		t.Fatal(err)
	}
	for _, form := range []string{value, url.QueryEscape(value), base64.StdEncoding.EncodeToString([]byte(value))} {
		if got := Redact("prefix "+form+" suffix", built.Redactions); strings.Contains(got, form) {
			t.Fatalf("form %q survived redaction: %q", form, got)
		}
	}
	if got := Redact("the token is "+value, built.Redactions); !strings.Contains(got, Placeholder("github-token")) {
		t.Fatalf("redaction did not name the secret: %q", got)
	}
}

func TestParseRefusalArms(t *testing.T) {
	cases := map[string]string{
		"inherit outside the host set": `{"version":1,"inherit":["PATH","AWS_SECRET_ACCESS_KEY"],"required":{},"secrets":[]}`,
		"committed value":              `{"version":1,"required":{},"secrets":[{"name":"t","source":"literal","minLength":4,"value":"tok_1234"}]}`,
		"undeclared secret env":        `{"version":1,"required":{},"secrets":[{"name":"t","source":"env","env":"GH_TOKEN"}]}`,
		"bad key name":                 `{"version":1,"required":{"gh_token":{"source":"env"}},"secrets":[]}`,
		"wrong version":                `{"version":2,"required":{},"secrets":[]}`,
	}
	for name, document := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse([]byte(document)); !errors.Is(err, ErrPolicy) {
				t.Fatalf("Parse = %v; want ErrPolicy", err)
			}
		})
	}
}

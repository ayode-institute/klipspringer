// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// This fixture reads Blesbok's current journal wire, independently verifies every
// referenced range and complete body, and joins the four payloads by request ID.
func verifyStatelessGateway(t *testing.T, root string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(root, "journal", "*.jsonl"))
	if err != nil || len(files) == 0 {
		t.Fatal("gateway journal absent", err)
	}
	type extent struct {
		File   string
		Offset int64
		Bytes  int64
		SHA256 string
	}
	type payload struct {
		Version int
		Files   []string
		Ranges  []extent
		Bytes   int64
		SHA256  string
	}
	type data struct {
		ReqID   string `json:"req_id"`
		Kind    string
		Status  int
		Payload payload
	}
	type event struct {
		Collection string
		Data       data
	}
	events := []event{}
	payloads := []struct {
		Data data
		Body []byte
	}{}
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range bytes.Split(raw, []byte("\n")) {
			if len(line) == 0 {
				continue
			}
			var row event
			if err := json.Unmarshal(line, &row); err != nil {
				t.Fatal(err)
			}
			events = append(events, row)
			if row.Collection != "payloads" {
				continue
			}
			ref := row.Data.Payload
			var body []byte
			read := func(name string) []byte {
				if !filepath.IsLocal(name) {
					t.Fatal("nonlocal gateway payload")
				}
				b, err := os.ReadFile(filepath.Join(root, name))
				if err != nil {
					t.Fatal(err)
				}
				return b
			}
			if ref.Version == 2 {
				for _, r := range ref.Ranges {
					b := read(r.File)
					if r.Offset < 0 || r.Bytes < 0 || r.Offset > int64(len(b)) || r.Bytes > int64(len(b))-r.Offset {
						t.Fatal("invalid gateway range")
					}
					b = b[r.Offset : r.Offset+r.Bytes]
					h := sha256.Sum256(b)
					if hex.EncodeToString(h[:]) != r.SHA256 {
						t.Fatal("gateway range hash mismatch")
					}
					body = append(body, b...)
				}
			} else {
				for _, name := range ref.Files {
					body = append(body, read(name)...)
				}
			}
			h := sha256.Sum256(body)
			if int64(len(body)) != ref.Bytes || hex.EncodeToString(h[:]) != ref.SHA256 {
				t.Fatal("gateway complete payload mismatch")
			}
			payloads = append(payloads, struct {
				Data data
				Body []byte
			}{row.Data, body})
		}
	}
	ids := map[string]bool{}
	for _, p := range payloads {
		if p.Data.Kind == "incoming" && bytes.Contains(p.Body, []byte("Stateless fixture note.")) {
			ids[p.Data.ReqID] = true
		}
	}
	if len(ids) != 1 {
		t.Fatal("missing or duplicate stateless request", ids)
	}
	var id string
	for key := range ids {
		id = key
	}
	for kind, marker := range map[string]string{"incoming": "Stateless fixture note.", "provider_request": "Stateless fixture note.", "provider_response": "Stateless fixture response.", "outgoing": "Stateless fixture response."} {
		found := false
		for _, p := range payloads {
			if p.Data.ReqID == id && p.Data.Kind == kind && bytes.Contains(p.Body, []byte(marker)) {
				found = true
			}
		}
		if !found {
			t.Fatal("stateless gateway evidence missing", kind)
		}
	}
	completed := false
	for _, e := range events {
		if e.Data.ReqID == id && e.Data.Kind == "completed" && e.Data.Status == 200 {
			completed = true
		}
	}
	if !completed {
		t.Fatal("stateless gateway completion missing")
	}
	t.Log("stateless gateway request, provider request/response, outgoing response and completion all correlated")
}

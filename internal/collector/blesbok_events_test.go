// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package collector

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/ayode-institute/klipspringer/internal/redact"
)

func blesbokBatch(t *testing.T, line string, mutate func(map[string]any)) string {
	t.Helper()
	sum := sha256.Sum256([]byte(line))
	batch := map[string]any{
		"version": 1,
		"run":     "host/20261204/183605s000000Z-1-role",
		"hostId":  "host-fixture",
		"events":  line,
		"bytes":   len(line),
		"sha256":  hex.EncodeToString(sum[:]),
	}
	if mutate != nil {
		mutate(batch)
	}
	body, err := json.Marshal(batch)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func postBlesbok(t *testing.T, base, body, token string) int {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, base+"/blesbok-events", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	return response.StatusCode
}

// TestBlesbokEventBatchIsVerifiedAndRecorded pins the receiver contract: the
// digest is re-verified, the line is stored exactly as sent, and a retried batch
// is the same event rather than a duplicate.
func TestBlesbokEventBatchIsVerifiedAndRecorded(t *testing.T) {
	_, sink, base := setup(t)
	line := `{"hostId":"host-fixture","collection":"requests","sequence":1,"time":"2026-12-04T00:00:00Z"}` + "\n"
	batch := blesbokBatch(t, line, nil)
	if code := postBlesbok(t, base, batch, "token"); code != http.StatusAccepted {
		t.Fatalf("valid batch refused: %d", code)
	}
	if sink.count() != 1 || sink.events[0] != blesbokEventKind {
		t.Fatalf("events = %v", sink.events)
	}
	data, ok := sink.data[0].(map[string]any)
	if !ok || data["run"] != "host/20261204/183605s000000Z-1-role" || data["hostId"] != "host-fixture" {
		t.Fatalf("data = %#v", sink.data[0])
	}
	recorded, ok := data["line"].(map[string]any)
	if !ok || recorded["collection"] != "requests" {
		t.Fatalf("the stored line must be the sender's own record: %#v", data["line"])
	}
	if code := postBlesbok(t, base, batch, "token"); code != http.StatusAccepted {
		t.Fatalf("retried batch refused: %d", code)
	}
	if sink.count() != 1 {
		t.Fatalf("a retried batch must dedupe, got %d events", sink.count())
	}
}

// TestBlesbokEventBatchRefusesWhatItCannotVerify pins the refusals: a receiver
// that accepts a line it cannot verify is storing unproven evidence.
func TestBlesbokEventBatchRefusesWhatItCannotVerify(t *testing.T) {
	_, sink, base := setup(t)
	line := `{"collection":"requests","sequence":1}` + "\n"
	cases := map[string]string{
		"digest mismatch": blesbokBatch(t, line, func(m map[string]any) { m["sha256"] = strings.Repeat("0", 64) }),
		"byte count":      blesbokBatch(t, line, func(m map[string]any) { m["bytes"] = float64(len(line) + 1) }),
		"unknown field":   blesbokBatch(t, line, func(m map[string]any) { m["extra"] = true }),
		"version":         blesbokBatch(t, line, func(m map[string]any) { m["version"] = 2 }),
		"empty events":    blesbokBatch(t, "", func(m map[string]any) { m["bytes"] = 0; m["sha256"] = strings.Repeat("0", 64) }),
		"no run":          blesbokBatch(t, line, func(m map[string]any) { m["run"] = "" }),
		"not json itself": blesbokBatch(t, "not a journal line\n", nil),
	}
	for name, body := range cases {
		if code := postBlesbok(t, base, body, "token"); code != http.StatusBadRequest {
			t.Fatalf("%s accepted: %d", name, code)
		}
	}
	if sink.count() != 0 {
		t.Fatalf("refused batches must not be recorded: %v", sink.events)
	}
	if code := postBlesbok(t, base, blesbokBatch(t, line, nil), "wrong"); code != http.StatusForbidden {
		t.Fatalf("a bad token must be refused: %d", code)
	}
}

// The line must reach the redactor in the value model the redactor accepts. The
// collector decoded with encoding/json, whose numbers are float64; the redactor
// accepts only nil, bool, string, json.Number, map and slice. So it refused every
// record — and because a refusal is archived as a gap rather than returned as a
// failure, the batch was still answered 202: the run reported success and kept no
// gateway evidence at all.
func TestBlesbokLineIsStoredInTheValueModelTheRedactorAccepts(t *testing.T) {
	_, sink, base := setup(t)
	line := `{"hostId":"host-fixture","collection":"attempts","sequence":7,"data":{"pid":3244418,"ticksSinceBoot":"244885746"},"time":"2026-12-06T04:04:00Z"}` + "\n"
	if code := postBlesbok(t, base, blesbokBatch(t, line, nil), "token"); code != http.StatusAccepted {
		t.Fatalf("valid batch refused: %d", code)
	}
	data, ok := sink.data[0].(map[string]any)
	if !ok {
		t.Fatalf("stored data = %#v", sink.data[0])
	}
	recorded, ok := data["line"].(map[string]any)
	if !ok {
		t.Fatalf("stored line = %#v", data["line"])
	}
	number, ok := recorded["sequence"].(json.Number)
	if !ok {
		t.Fatalf("the line's numbers arrive as %T; encoding/json's float64 is refused by the redactor, so every record becomes a gap", recorded["sequence"])
	}
	if number.String() != "7" {
		t.Fatalf("sequence = %q, want 7", number)
	}
	if _, err := redact.NewRedactor(nil).Clean(data); err != nil {
		t.Fatalf("the stored event is refused by the redactor, so it would be archived as a gap: %v", err)
	}
}

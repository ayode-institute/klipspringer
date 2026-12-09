// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package collector

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestRespondCallsTheInstalledResponder(t *testing.T) {
	c, _, base := setup(t)
	posted := ""
	c.SetResponder(func(_ context.Context, raw []byte) (any, error) {
		posted = string(raw)
		return map[string]any{"decision": "answer", "answer": "42"}, nil
	})
	request, _ := http.NewRequest("POST", base+"/respond", strings.NewReader(`{"step":"s1","question":{"questions":[{"question":"What is 6*7?"}]}}`))
	request.Header.Set("Authorization", "Bearer token")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", response.StatusCode)
	}
	var decision map[string]any
	if err := json.NewDecoder(response.Body).Decode(&decision); err != nil {
		t.Fatal(err)
	}
	if decision["decision"] != "answer" || decision["answer"] != "42" {
		t.Fatalf("decision = %v", decision)
	}
	if !strings.Contains(posted, "What is 6*7?") {
		t.Fatalf("responder did not receive the question: %s", posted)
	}
}

func TestRespondRefusesWithoutAResponderOrToken(t *testing.T) {
	c, _, base := setup(t)
	request, _ := http.NewRequest("POST", base+"/respond", strings.NewReader(`{"step":"s1","question":{}}`))
	request.Header.Set("Authorization", "Bearer token")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("uninstalled responder status = %d", response.StatusCode)
	}
	c.SetResponder(func(context.Context, []byte) (any, error) { return nil, errors.New("synthetic") })
	request, _ = http.NewRequest("POST", base+"/respond", strings.NewReader(`{"step":"s1","question":{}}`))
	request.Header.Set("Authorization", "Bearer wrong")
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("wrong token status = %d", response.StatusCode)
	}
}

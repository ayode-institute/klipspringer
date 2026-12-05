// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package journal

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strconv"

	"github.com/ayode-institute/klipspringer/internal/artifact"
	"github.com/ayode-institute/klipspringer/rawjson"
)

// Configuration acceptance refers to a bounded exact file. Replay must reject
// corruption or growth before acknowledging the retained registry reference.
func (s *Store) checkConfiguration(body []byte) error {
	v, err := rawjson.Decode(body)
	if err != nil {
		return ErrRaw
	}
	m, ok := v.(map[string]any)
	if !ok || len(m) != 4 || m["version"] != json.Number("1") || m["path"] != "configuration.json" {
		return ErrRaw
	}
	n, ok := m["bytes"].(json.Number)
	if !ok {
		return ErrRaw
	}
	length, err := strconv.ParseInt(string(n), 10, 64)
	if err != nil || length < 1 || length > 8<<20 {
		return ErrRaw
	}
	path := filepath.Join(s.path, "configuration.json")
	g, err := artifact.Open(nil, []string{path})
	if err != nil {
		return ErrRaw
	}
	defer g.Close()
	b, err := g.Read(context.Background(), path, length)
	if err != nil || int64(len(b)) != length || sum(b) != m["sha256"] {
		return ErrRaw
	}
	if _, err = rawjson.Decode(b); err != nil {
		return ErrRaw
	}
	return nil
}

// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package collector

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/ayode-institute/klipspringer/internal/readtool"
	"github.com/ayode-institute/klipspringer/rawjson"
)

// SetReader is a startup-only capability. Task/tool arguments cannot add grants
// or replace the policy after the collector starts listening.
func (c *Collector) SetReader(reader *readtool.Reader) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if reader == nil || c.reader != nil || c.server != nil || c.closed {
		return ErrCollector
	}
	c.reader = reader
	return nil
}

func (c *Collector) serveRead(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	reader, failed := c.reader, c.failure != nil
	c.mu.Unlock()
	if reader == nil || failed {
		http.Error(w, "reader unavailable", http.StatusServiceUnavailable)
		return
	}
	if r.ContentLength < 0 || r.ContentLength > 16<<10 {
		http.Error(w, "invalid read request", http.StatusBadRequest)
		return
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, (16<<10)+1))
	if err != nil || int64(len(data)) != r.ContentLength {
		http.Error(w, "invalid read request", http.StatusBadRequest)
		return
	}
	v, err := rawjson.Decode(data)
	if err != nil {
		http.Error(w, "invalid read request", http.StatusBadRequest)
		return
	}
	m, ok := v.(map[string]any)
	if !ok || m["version"] != json.Number("1") || (m["operation"] != "read" && m["operation"] != "list") {
		http.Error(w, "invalid read request", http.StatusBadRequest)
		return
	}
	operation := m["operation"].(string)
	q := readtool.Request{}
	list := readtool.ListRequest{}
	for key, value := range m {
		switch key {
		case "version", "operation":
		case "path":
			q.Path, ok = value.(string)
			if !ok {
				http.Error(w, "invalid read request", http.StatusBadRequest)
				return
			}
		case "after":
			list.After, ok = value.(string)
			if !ok || operation != "list" {
				http.Error(w, "invalid list request", http.StatusBadRequest)
				return
			}
		case "offset", "limit", "part":
			if operation == "list" && key != "limit" {
				http.Error(w, "invalid list request", http.StatusBadRequest)
				return
			}
			number, isNumber := value.(json.Number)
			n, e := strconv.Atoi(string(number))
			if !isNumber || e != nil || n < 1 {
				http.Error(w, "invalid read request", http.StatusBadRequest)
				return
			}
			switch key {
			case "offset":
				q.Offset = n
			case "limit":
				q.Limit = n
			case "part":
				q.Part = n
			}
		default:
			http.Error(w, "invalid read request", http.StatusBadRequest)
			return
		}
	}
	var text string
	var meta any
	if operation == "read" {
		page, readErr := reader.Read(r.Context(), q)
		text, meta, err = page.Text, page.Metadata, readErr
	} else {
		list.Path, list.Limit = q.Path, q.Limit
		page, listErr := reader.List(r.Context(), list)
		text, meta, err = page.Text, page.Metadata, listErr
	}
	if err != nil {
		// A cursor past the end is a REQUEST problem. Reporting it as 403
		// "original repository access refused" presented an arithmetic slip as a
		// permission decision and cost a whole review run.
		if errors.Is(err, readtool.ErrRange) {
			http.Error(w, "read offset beyond the end of the file", http.StatusRequestedRangeNotSatisfiable)
			return
		}
		http.Error(w, "original repository access refused", http.StatusForbidden)
		return
	}
	// Publish compact identity before releasing the tool result.
	metadataBytes, err := json.Marshal(meta)
	if err != nil {
		http.Error(w, "read metadata encoding", http.StatusInternalServerError)
		return
	}
	metadata, err := rawjson.Decode(metadataBytes)
	if err != nil {
		http.Error(w, "read metadata encoding", http.StatusInternalServerError)
		return
	}
	if _, err = c.Emit("repository."+operation, metadata, ""); err != nil {
		c.fail(err)
		http.Error(w, "read publication failed", http.StatusServiceUnavailable)
		return
	}
	response, err := json.Marshal(map[string]any{"ok": true, "text": text, "metadata": meta})
	if err != nil || len(response) > 512<<10 {
		http.Error(w, "read response bound", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(response)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(response)
}

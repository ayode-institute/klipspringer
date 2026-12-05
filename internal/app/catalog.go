// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package app

import (
	"context"
	"github.com/ayode-institute/klipspringer/internal/collector"
	"github.com/ayode-institute/klipspringer/internal/process"
	"net/url"
)

func waitBaseCatalog(ctx context.Context, processes []*process.Process, c *collector.Collector, base, authorization, directory, providerID, model string) (any, error) {
	query := url.Values{"location[directory]": []string{directory}}.Encode()
	return waitFor(ctx, processes, func(ctx context.Context) (any, bool, error) {
		v, e := api(ctx, base, "/api/model?"+query, authorization, nil)
		if e != nil {
			return nil, false, e
		}
		if !c.PluginAt(directory) {
			return nil, false, nil
		}
		m, e := mapping(v)
		if e != nil {
			return nil, false, e
		}
		rows, ok := m["data"].([]any)
		if !ok {
			return nil, false, ErrOperation
		}
		found := false
		for _, r := range rows {
			x, e := mapping(r)
			if e != nil {
				return nil, false, e
			}
			if x["providerID"] != providerID {
				return nil, false, nil
			}
			found = found || x["id"] == model
		}
		return v, found, nil
	})
}

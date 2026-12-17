// Copyright (C) 2015 The Gravitee team (http://gravitee.io)
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//         http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package aicmd

import (
	"encoding/json"

	"gravitee.io/gctl/internal/clierr"
)

// ProxyStats is the one document of `mcp-proxy stats` and `llm-proxy stats`
// (WP8R1-F8): the request count and the status ranges of a proxy over a
// window, from management v2 analytics.
type ProxyStats struct {
	StatusRanges map[string]int64 `json:"statusRanges"`
	ID           string           `json:"id"`
	From         int64            `json:"from"`
	To           int64            `json:"to"`
	Requests     int64            `json:"requests"`
}

// statusRangeNames maps the v2 analytics range keys to status classes.
var statusRangeNames = map[string]string{
	"100.0-200.0": "1xx", "200.0-300.0": "2xx", "300.0-400.0": "3xx", "400.0-500.0": "4xx", "500.0-600.0": "5xx",
	"unknown": "unknown",
}

// NewProxyStats builds the stats document from the raw requests-count
// ({total}) and response-status-ranges ({ranges}) answers.
func NewProxyStats(id string, from, to int64, count, ranges []byte) (ProxyStats, error) {
	var c struct {
		Total int64 `json:"total"`
	}

	var r struct {
		Ranges map[string]int64 `json:"ranges"`
	}

	if err := json.Unmarshal(count, &c); err != nil {
		return ProxyStats{}, clierr.Wrap(err, "unexpected requests-count answer")
	}

	if err := json.Unmarshal(ranges, &r); err != nil {
		return ProxyStats{}, clierr.Wrap(err, "unexpected response-status-ranges answer")
	}

	out := ProxyStats{ID: id, From: from, To: to, Requests: c.Total, StatusRanges: map[string]int64{}}

	for k, v := range r.Ranges {
		if name, ok := statusRangeNames[k]; ok {
			out.StatusRanges[name] = v
		}
	}

	return out, nil
}

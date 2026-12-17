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
	"maps"
	"testing"
)

// TestNewProxyStatsMapsEveryStatusRange pins the v2 analytics range keys to
// their status classes, one distinct count per range, so a swapped class
// (5xx reported as 4xx) cannot pass.
func TestNewProxyStatsMapsEveryStatusRange(t *testing.T) {
	tests := []struct {
		want   map[string]int64
		name   string
		ranges string
	}{
		{
			name:   "all six ranges",
			ranges: `{"ranges":{"100.0-200.0":1,"200.0-300.0":20,"300.0-400.0":3,"400.0-500.0":40,"500.0-600.0":5,"unknown":6}}`,
			want:   map[string]int64{"1xx": 1, "2xx": 20, "3xx": 3, "4xx": 40, "5xx": 5, "unknown": 6},
		},
		{
			name:   "4xx and 5xx both non-zero",
			ranges: `{"ranges":{"400.0-500.0":7,"500.0-600.0":11}}`,
			want:   map[string]int64{"4xx": 7, "5xx": 11},
		},
		{
			name:   "only 5xx",
			ranges: `{"ranges":{"500.0-600.0":9}}`,
			want:   map[string]int64{"5xx": 9},
		},
		{
			name:   "only 1xx and 3xx",
			ranges: `{"ranges":{"100.0-200.0":2,"300.0-400.0":4}}`,
			want:   map[string]int64{"1xx": 2, "3xx": 4},
		},
		{
			name:   "unknown range keys are dropped",
			ranges: `{"ranges":{"600.0-700.0":8,"200.0-300.0":1}}`,
			want:   map[string]int64{"2xx": 1},
		},
		{
			name:   "no ranges",
			ranges: `{"ranges":{}}`,
			want:   map[string]int64{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NewProxyStats("p1", 10, 20, []byte(`{"total":77}`), []byte(tt.ranges))
			if err != nil {
				t.Fatalf("NewProxyStats: %v", err)
			}

			if !maps.Equal(got.StatusRanges, tt.want) {
				t.Errorf("statusRanges = %v, want %v", got.StatusRanges, tt.want)
			}

			if got.ID != "p1" || got.From != 10 || got.To != 20 || got.Requests != 77 {
				t.Errorf("header = %+v, want id p1, from 10, to 20, requests 77", got)
			}
		})
	}
}

func TestNewProxyStatsRefusesMalformedAnswers(t *testing.T) {
	if _, err := NewProxyStats("p1", 0, 1, []byte(`not json`), []byte(`{"ranges":{}}`)); err == nil {
		t.Error("malformed requests-count answer: want an error")
	}

	if _, err := NewProxyStats("p1", 0, 1, []byte(`{"total":1}`), []byte(`[`)); err == nil {
		t.Error("malformed response-status-ranges answer: want an error")
	}
}

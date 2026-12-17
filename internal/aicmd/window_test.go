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
	"testing"
	"time"
)

func TestWindowResolve(t *testing.T) {
	at := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		w        Window
		name     string
		from, to int64
		wantCode int
	}{
		{name: "default 24h", w: Window{}, from: at.Add(-24 * time.Hour).UnixMilli(), to: at.UnixMilli()},
		{name: "7d", w: Window{Since: "7d"}, from: at.Add(-7 * 24 * time.Hour).UnixMilli(), to: at.UnixMilli()},
		{name: "rfc3339", w: Window{From: "2026-12-14T10:00:00Z", To: "2026-12-14T11:00:00Z"}, from: at.Add(-2 * time.Hour).UnixMilli(), to: at.Add(-time.Hour).UnixMilli()},
		{name: "epoch ms", w: Window{From: "1000", To: "2000"}, from: 1000, to: 2000},
		{name: "bad since", w: Window{Since: "yesterday"}, wantCode: 2},
		{name: "negative since", w: Window{Since: "-1h"}, wantCode: 2},
		{name: "bad from", w: Window{From: "x"}, wantCode: 2},
		{name: "reversed", w: Window{From: "2000", To: "1000"}, wantCode: 2},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			from, to, err := tt.w.Resolve(at)
			if got := code(err); got != tt.wantCode {
				t.Fatalf("exit = %d, want %d (%v)", got, tt.wantCode, err)
			}

			if err == nil && (from != tt.from || to != tt.to) {
				t.Fatalf("window = [%d, %d], want [%d, %d]", from, to, tt.from, tt.to)
			}
		})
	}
}

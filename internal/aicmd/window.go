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
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/clierr"
)

// Window holds the analytics time-window flags.
type Window struct {
	Since string
	From  string
	To    string
}

// DefaultSince is the default analytics window.
const DefaultSince = "24h"

// AddWindowFlags registers --since (default 24h), --from and --to.
func AddWindowFlags(cmd *cobra.Command, w *Window) {
	cmd.Flags().StringVar(&w.Since, "since", DefaultSince, "Window ending now: a duration such as 30m, 24h or 7d")
	cmd.Flags().StringVar(&w.From, "from", "", "Window start: RFC3339 or epoch milliseconds (overrides --since)")
	cmd.Flags().StringVar(&w.To, "to", "", "Window end: RFC3339 or epoch milliseconds (default now)")
}

var daysRE = regexp.MustCompile(`^(\d+)d$`)

// Resolve returns the window as epoch milliseconds [from, to].
func (w Window) Resolve(at time.Time) (int64, int64, error) {
	to := at

	if w.To != "" {
		t, err := parseInstant(w.To)
		if err != nil {
			return 0, 0, clierr.Usage("invalid --to %q: use RFC3339 or epoch milliseconds", clierr.Sanitize(w.To))
		}

		to = t
	}

	var from time.Time

	if w.From != "" {
		t, err := parseInstant(w.From)
		if err != nil {
			return 0, 0, clierr.Usage("invalid --from %q: use RFC3339 or epoch milliseconds", clierr.Sanitize(w.From))
		}

		from = t
	} else {
		d, err := parseSince(w.Since)
		if err != nil {
			return 0, 0, err
		}

		from = to.Add(-d)
	}

	if !from.Before(to) {
		return 0, 0, clierr.Usage("the window start must be before its end")
	}

	return from.UnixMilli(), to.UnixMilli(), nil
}

func parseSince(s string) (time.Duration, error) {
	if s == "" {
		s = DefaultSince
	}

	if m := daysRE.FindStringSubmatch(s); m != nil {
		n, _ := strconv.Atoi(m[1])

		return time.Duration(n) * 24 * time.Hour, nil
	}

	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, clierr.Usage("invalid --since %q: use a positive duration such as 30m, 24h or 7d", clierr.Sanitize(s))
	}

	return d, nil
}

func parseInstant(s string) (time.Time, error) {
	s = strings.TrimSpace(s)

	if ms, err := strconv.ParseInt(s, 10, 64); err == nil {
		return time.UnixMilli(ms), nil
	}

	return time.Parse(time.RFC3339, s)
}

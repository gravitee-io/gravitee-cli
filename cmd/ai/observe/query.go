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

package observe

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
)

// now is the clock used for time windows (tests pin it).
var now = time.Now

// filterNameRE is the shape of an observability filter name (API,
// AUTHZ_DECISION, additional-metrics.long_pii_total, custom.actor …).
var filterNameRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,127}$`)

// Filter is one condition of a search or analytics body (SB-OBS-1):
// {"name", "operator", "value"}; IN carries an array.
type Filter struct {
	Value    any    `json:"value"`
	Name     string `json:"name"`
	Operator string `json:"operator"`
}

// ParseFilter reads NAME=VALUE (EQ), NAME=V1,V2 (IN), NAME>=N (GTE) or
// NAME<=N (LTE).
func ParseFilter(s string) (Filter, error) {
	for _, op := range []struct{ sep, name string }{{">=", "GTE"}, {"<=", "LTE"}, {"=", "EQ"}} {
		name, value, ok := strings.Cut(s, op.sep)
		if !ok {
			continue
		}

		if !filterNameRE.MatchString(name) || value == "" {
			break
		}

		switch {
		case op.name != "EQ":
			if _, err := strconv.ParseFloat(value, 64); err != nil {
				return Filter{}, clierr.Usage("invalid --filter %q: %s needs a number", clierr.Sanitize(s), op.sep)
			}

			return Filter{Name: name, Operator: op.name, Value: json.Number(value)}, nil
		case strings.Contains(value, ","):
			return Filter{Name: name, Operator: "IN", Value: strings.Split(value, ",")}, nil
		default:
			return Filter{Name: name, Operator: "EQ", Value: value}, nil
		}
	}

	return Filter{}, clierr.Usage("invalid --filter %q: use NAME=VALUE, NAME=V1,V2, NAME>=N or NAME<=N", clierr.Sanitize(s)).
		WithHint("run 'gctl ai observe filter list' for the filter names")
}

// ParseFilters parses every --filter value.
func ParseFilters(raw []string) ([]Filter, error) {
	out := make([]Filter, 0, len(raw))

	for _, s := range raw {
		fl, err := ParseFilter(s)
		if err != nil {
			return nil, err
		}

		out = append(out, fl)
	}

	return out, nil
}

// apiFilter narrows to one API (EQ) or several (IN).
func apiFilter(ids []string) []Filter {
	switch len(ids) {
	case 0:
		return nil
	case 1:
		return []Filter{{Name: "API", Operator: "EQ", Value: ids[0]}}
	default:
		return []Filter{{Name: "API", Operator: "IN", Value: ids}}
	}
}

// TimeRange is the {from,to} of a body, ISO-8601 in UTC.
type TimeRange struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// resolveWindow turns the window flags into a TimeRange.
func resolveWindow(w aicmd.Window) (TimeRange, error) {
	from, to, err := w.Resolve(now())
	if err != nil {
		return TimeRange{}, err
	}

	iso := func(ms int64) string { return time.UnixMilli(ms).UTC().Format(time.RFC3339) }

	return TimeRange{From: iso(from), To: iso(to)}, nil
}

// searchFlags are the flags of every log and trace search.
type searchFlags struct {
	window  aicmd.Window
	apis    []string
	filters []string
	page    aicmd.PageOpts
}

func addSearchFlags(cmd *cobra.Command, s *searchFlags, apiUsage string) {
	aicmd.AddWindowFlags(cmd, &s.window)
	aicmd.AddPageFlags(cmd, &s.page)
	cmd.Flags().StringSliceVar(&s.apis, "api", nil, apiUsage)
	cmd.Flags().StringArrayVar(&s.filters, "filter", nil,
		"Filter NAME=VALUE, NAME=V1,V2 (any of), NAME>=N or NAME<=N; repeatable (see 'observe filter list')")
}

// searchBody builds {timeRange, filters?} from the flags plus extra
// conditions.
func (s *searchFlags) body(extra ...Filter) (map[string]any, error) {
	if err := s.page.Validate(); err != nil {
		return nil, err
	}

	tr, err := resolveWindow(s.window)
	if err != nil {
		return nil, err
	}

	filters, err := ParseFilters(s.filters)
	if err != nil {
		return nil, err
	}

	filters = append(append(apiFilter(s.apis), extra...), filters...)

	body := map[string]any{"timeRange": tr}
	if len(filters) > 0 {
		body["filters"] = filters
	}

	return body, nil
}

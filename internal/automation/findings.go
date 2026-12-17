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

package automation

import (
	"encoding/json"
	"errors"
	"strings"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/redact"
)

// maxFindingLen caps one server finding in the output.
const maxFindingLen = 300

// Findings are the server dry-run findings: severe ones fail with exit 7,
// warnings are reported. Spike S3 (4.14.3): a dry-run or real PUT that fails
// validation answers 200 with errors{severe,warning} in the state; a request
// the server refuses outright answers 400 with the HttpError shape
// {httpStatus,message,technicalCode,parameters,details[{message,location}]}.
// Every string is server text: redacted, sanitised, scrubbed and capped.
type Findings struct {
	Severe  []string `json:"severe"`
	Warning []string `json:"warning"`
}

// HasSevere reports whether a severe finding is present.
func (f Findings) HasSevere() bool {
	return len(f.Severe) > 0
}

// Merge appends other's findings.
func (f *Findings) Merge(other Findings) {
	f.Severe = append(f.Severe, other.Severe...)
	f.Warning = append(f.Warning, other.Warning...)
}

// Empty returns findings with non-nil lists (stable JSON).
func Empty() Findings {
	return Findings{Severe: []string{}, Warning: []string{}}
}

// CleanFinding prepares one server string for output.
func CleanFinding(s string) string {
	return redact.Truncate(redact.ScrubKnownString(redact.Sanitize(redact.String(s))), maxFindingLen)
}

// ParseState reads errors{severe,warning} from a 200 state body.
func ParseState(body []byte) Findings {
	out := Empty()

	var state struct {
		Errors *Findings `json:"errors"`
	}

	if json.Unmarshal(body, &state) != nil || state.Errors == nil {
		return out
	}

	for _, s := range state.Errors.Severe {
		out.Severe = append(out.Severe, CleanFinding(s))
	}

	for _, s := range state.Errors.Warning {
		out.Warning = append(out.Warning, CleanFinding(s))
	}

	return out
}

// ParseError turns a 400 answer into severe findings, so a refused item
// reports why. ok is false when err is not a 400 API error.
func ParseError(err error) (Findings, bool) {
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) || apiErr.Status != 400 {
		return Findings{}, false
	}

	out := ParseState(apiErr.Body)
	if out.HasSevere() {
		return out, true
	}

	var body struct {
		Message       string `json:"message"`
		TechnicalCode string `json:"technicalCode"`
		Details       []struct {
			Message  string `json:"message"`
			Location string `json:"location"`
		} `json:"details"`
	}

	if json.Unmarshal(apiErr.Body, &body) != nil {
		out.Severe = append(out.Severe, "the server rejected the request (HTTP 400)")

		return out, true
	}

	for _, d := range body.Details {
		msg := d.Message
		if d.Location != "" {
			msg = d.Location + ": " + msg
		}

		out.Severe = append(out.Severe, CleanFinding(msg))
	}

	if len(out.Severe) == 0 {
		msg := strings.TrimSpace(body.Message)
		if body.TechnicalCode != "" {
			msg = strings.TrimSpace(body.TechnicalCode + ": " + msg)
		}

		if msg == "" {
			msg = "the server rejected the request (HTTP 400)"
		}

		out.Severe = append(out.Severe, CleanFinding(msg))
	}

	return out, true
}

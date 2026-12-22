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

package doctor

import "sort"

// APIVersion marks the DoctorReport envelope.
const APIVersion = "gctl.gravitee.io/v1alpha1"

// Severities.
const (
	SeverityError   = "error"
	SeverityWarning = "warning"
	SeverityInfo    = "info"
)

// Statuses.
const (
	StatusPass = "pass"
	StatusFail = "fail"
	StatusSkip = "skip"
)

// Resource names the object a finding is about. Name is server text: it is
// carried as data, never interpolated into Message or Remediation.
type Resource struct {
	Kind string `json:"kind"`
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

// Finding is one result of one check. Message is gctl-authored; Evidence
// holds field paths and booleans or counts only, never server values.
type Finding struct {
	Resource        *Resource      `json:"resource,omitempty"`
	Evidence        map[string]any `json:"evidence,omitempty"`
	ID              string         `json:"id"`
	Severity        string         `json:"severity"`
	Status          string         `json:"status"`
	Title           string         `json:"title"`
	Message         string         `json:"message"`
	Remediation     string         `json:"remediation,omitempty"`
	RemediationArgv []string       `json:"remediationArgv,omitempty"`
}

// Server is the server block of the report.
type Server struct {
	Modules  map[string]string `json:"modules"`
	APIM     string            `json:"apim"`
	Verified bool              `json:"verified"`
}

// Summary counts the findings.
type Summary struct {
	Pass     int  `json:"pass"`
	Fail     int  `json:"fail"`
	Skip     int  `json:"skip"`
	Errors   int  `json:"errors"`
	Warnings int  `json:"warnings"`
	Infos    int  `json:"infos"`
	Strict   bool `json:"strict"`
	// Failed is true when the run exits 10: an error-severity failure, or a
	// warning-severity failure under --strict.
	Failed bool `json:"failed"`
}

// Report is the DoctorReport envelope.
type Report struct {
	APIVersion string    `json:"apiVersion"`
	Kind       string    `json:"kind"`
	Server     Server    `json:"server"`
	Checks     []Finding `json:"checks"`
	Summary    Summary   `json:"summary"`
}

// Unreachable reports whether AI-CONN-001 found the management API
// unreachable or failing (a transient error): the run then exits 9.
func (r Report) Unreachable() bool {
	for _, f := range r.Checks {
		if f.ID == "AI-CONN-001" && f.Status == StatusFail && f.Evidence["user.transient"] == true {
			return true
		}
	}

	return false
}

// NewReport builds a report from findings, sorted by check id, then
// resource id, so the output is byte-stable.
func NewReport(server Server, findings []Finding, strict bool) Report {
	if findings == nil {
		findings = []Finding{}
	}

	if server.Modules == nil {
		server.Modules = map[string]string{}
	}

	sort.SliceStable(findings, func(i, j int) bool {
		a, b := findings[i], findings[j]
		if a.ID != b.ID {
			return a.ID < b.ID
		}

		return resourceKey(a) < resourceKey(b)
	})

	s := Summary{Strict: strict}

	for _, f := range findings {
		switch f.Status {
		case StatusPass:
			s.Pass++
		case StatusSkip:
			s.Skip++
		case StatusFail:
			s.Fail++

			switch f.Severity {
			case SeverityError:
				s.Errors++
				s.Failed = true
			case SeverityWarning:
				s.Warnings++
				s.Failed = s.Failed || strict
			default:
				s.Infos++
			}
		}
	}

	return Report{APIVersion: APIVersion, Kind: "DoctorReport", Server: server, Checks: findings, Summary: s}
}

func resourceKey(f Finding) string {
	if f.Resource == nil {
		return ""
	}

	return f.Resource.Kind + "/" + f.Resource.ID + "/" + f.Severity
}

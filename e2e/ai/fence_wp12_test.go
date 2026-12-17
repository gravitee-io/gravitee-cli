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

//go:build e2e_gamma

package aie2e

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// wp12-observe fence hooks (07 §16.2): the create collections and their
// identity pointers, and the read-only POST searches the owner approved (N1,
// amendment 2026-12-14), allowed in nonpersist and write mode only.
func init() {
	registerCreateCollection("dashboards", "/title")
	registerCreateCollection("approval-rules", "/name")
	registerCreateCollection("approval-notifications", "/name")
	registerCreateCollection("connections", "/name")

	const gamma = `^/gamma/organizations/[^/]+/environments/[^/]+/observability/`

	registerNonpersist(http.MethodPost, gamma+`(logs|traces)/search$`)
	registerNonpersist(http.MethodPost, gamma+`analytics/(measures|facets|time-series)$`)
	registerNonpersist(http.MethodPost, gamma+`filters/resolve$`)
	registerNonpersist(http.MethodPost, `^/management/v2/organizations/[^/]+/environments/[^/]+/analytics/(measures|facets|time-series)$`)

	// Metric definitions are named under a server namespace (custom.… or
	// additional-metrics.<type>_…, SB-OBS-3b) and the record routes take the
	// name as a query value, so the positional fence cannot see whose they
	// are: a declare must name this run's metric in the body, an update or
	// delete in its one name parameter (amendment 2026-12-15).
	registerOwnedWrite(http.MethodPost, gamma+`metric-definitions$`, metricDeclareIsThisRuns)
	registerOwnedWrite(http.MethodPut, gamma+`metric-definitions/record$`, metricRecordIsThisRuns)
	registerOwnedWrite(http.MethodDelete, gamma+`metric-definitions/record$`, metricRecordIsThisRuns)

	// ESM explorer reads are POSTs that persist nothing; the server connects
	// to the cluster behind the connection named in the body, so the
	// connection must be this run's (created by it, so registered). The
	// connection test connects to the draft's bootstrap servers: only the
	// run's Kafka fixture (E2E_KAFKA_BOOTSTRAP) is allowed (amendment
	// 2026-12-15).
	const esm = `^/gamma/organizations/[^/]+/environments/[^/]+/modules/esm/kafka-explorer/`

	registerOwnedWrite(http.MethodPost, esm+`(describe-cluster|describe-broker|describe-topic|describe-consumer-group)$`, esmExplorerIsThisRuns)
	registerOwnedWrite(http.MethodPost, esm+`(list-topics|list-consumer-groups)$`, esmListIsThisRuns)
	registerOwnedWrite(http.MethodPost, esm+`browse-messages$`, esmBrowseIsThisRuns)
	registerOwnedWrite(http.MethodPost, esm+`connections/_test$`, esmTestTargetsTheFixture)

	// An APIM environment group of this run (the ESM group leaves need one;
	// the environment has none of its own).
	registerCreateCollection("groups", "/name")

	// A disposable user of this run for the ESM member leaves (N-3 default,
	// the same registration as wp11's; the pointer sets merge): POST
	// {V1ORG}/users named by /firstname and /email with the run prefix. Its
	// id is registered on create, so the member routes that carry it are
	// owned (amendment 2026-12-15, wp12 r1s3).
	registerCreateCollection("users", "/firstname", "/email")
}

// esmExplorerIsThisRuns: no query, a JSON body whose connectionId is this
// run's and that names no other id.
func esmExplorerIsThisRuns(r *http.Request, body []byte, _ string, owned func(string) bool) bool {
	return r.URL.RawQuery == "" && explorerBodyIsThisRuns(body, owned)
}

// esmListIsThisRuns: as esmExplorerIsThisRuns, with at most one page and
// one perPage query parameter, each a number (the paged explorer lists,
// wp12 r2s3).
func esmListIsThisRuns(r *http.Request, body []byte, _ string, owned func(string) bool) bool {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return false
	}

	for k, v := range q {
		if (k != "page" && k != "perPage") || len(v) != 1 {
			return false
		}

		if _, err := strconv.Atoi(v[0]); err != nil {
			return false
		}
	}

	return explorerBodyIsThisRuns(body, owned)
}

// esmBrowseIsThisRuns: as esmExplorerIsThisRuns, with exactly one limit
// query parameter.
func esmBrowseIsThisRuns(r *http.Request, body []byte, _ string, owned func(string) bool) bool {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q) != 1 || len(q["limit"]) != 1 {
		return false
	}

	return explorerBodyIsThisRuns(body, owned)
}

func explorerBodyIsThisRuns(body []byte, owned func(string) bool) bool {
	var doc map[string]any
	if json.Unmarshal(body, &doc) != nil {
		return false
	}

	for _, k := range []string{"id", "crossId"} {
		if _, ok := doc[k]; ok {
			return false
		}
	}

	conn, _ := doc["connectionId"].(string)

	return conn != "" && owned(conn)
}

// esmTestTargetsTheFixture: no query, and the draft's bootstrap servers are
// exactly one of the configured fixture listeners (plain or SASL).
func esmTestTargetsTheFixture(r *http.Request, body []byte, _ string, _ func(string) bool) bool {
	if r.URL.RawQuery != "" {
		return false
	}

	var doc struct {
		Target struct {
			BootstrapServers string `json:"bootstrapServers"`
		} `json:"target"`
	}

	if json.Unmarshal(body, &doc) != nil {
		return false
	}

	for _, fixture := range []string{kafkaBootstrap(), kafkaSASLBootstrap()} {
		if fixture != "" && doc.Target.BootstrapServers == fixture {
			return true
		}
	}

	return false
}

// kafkaBootstrap is the run's Kafka fixture (E2E_KAFKA_BOOTSTRAP, host:port
// as the ESM backend reaches it), or "" when the run has none.
func kafkaBootstrap() string {
	return strings.TrimSpace(getenv("E2E_KAFKA_BOOTSTRAP"))
}

// kafkaSASLBootstrap is the fixture's SASL listener
// (E2E_KAFKA_SASL_BOOTSTRAP), or "" when the run has none.
func kafkaSASLBootstrap() string {
	return strings.TrimSpace(getenv("E2E_KAFKA_SASL_BOOTSTRAP"))
}

// metricNameIsThisRuns holds for custom.<prefix>… and
// additional-metrics.<type>_<prefix>… (one lower-case type word).
func metricNameIsThisRuns(name, prefix string) bool {
	if rest, ok := strings.CutPrefix(name, "custom."); ok {
		return strings.HasPrefix(rest, prefix)
	}

	rest, ok := strings.CutPrefix(name, "additional-metrics.")
	if !ok {
		return false
	}

	kind, rest, ok := strings.Cut(rest, "_")
	if !ok || kind == "" || strings.Trim(kind, "abcdefghijklmnopqrstuvwxyz") != "" {
		return false
	}

	return strings.HasPrefix(rest, prefix)
}

// metricDeclareIsThisRuns: no query, a JSON object body whose name is this
// run's and which names no other object by id.
func metricDeclareIsThisRuns(r *http.Request, body []byte, prefix string, _ func(string) bool) bool {
	if r.URL.RawQuery != "" {
		return false
	}

	var doc map[string]any
	if json.Unmarshal(body, &doc) != nil {
		return false
	}

	if _, ok := doc["id"]; ok {
		return false
	}

	name, _ := doc["name"].(string)

	return metricNameIsThisRuns(name, prefix)
}

// metricRecordIsThisRuns: exactly one query parameter, name, once, and it
// is this run's.
func metricRecordIsThisRuns(r *http.Request, _ []byte, prefix string, _ func(string) bool) bool {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q) != 1 || len(q["name"]) != 1 {
		return false
	}

	return metricNameIsThisRuns(q["name"][0], prefix)
}

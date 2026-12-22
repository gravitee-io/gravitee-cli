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

// Package explain holds `gctl ai explain`: what happened to one gateway
// request. It joins the management v2 environment log search (by transaction
// id, then by request id) with the Gamma authorization decision records of
// that request id, and adds a likely cause from a constant table. It reads
// only; headers, bodies and approval data are never part of the result.
package explain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aileaf"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/redact"
)

// Polling and search bounds.
const (
	// DefaultWait is how long the log is polled for: ingestion lags about 6 s
	// on 4.14.3 (observed live).
	DefaultWait = 15 * time.Second
	// MaxWait caps --wait.
	MaxWait = 60 * time.Second
	// PollInterval is the pause between two searches.
	PollInterval = 2 * time.Second
	// Lookback is how far back the log search reaches.
	Lookback = 30 * 24 * time.Hour
	// decisionSlack is the window around the log's timestamp in which its
	// decision records are searched.
	decisionSlack = 5 * time.Minute
	// MaxDecisions is the most decision records the result lists.
	MaxDecisions = 20
	// maxIDLength bounds an id.
	maxIDLength = 128
)

// Match modes: which v2 filter found the log.
const (
	MatchTransactionID = "TRANSACTION_ID"
	MatchRequestID     = "REQUEST_ID"
)

// noDecision is the note of a request without any authorization record.
const noDecision = "no authz decision for this request"

// Clock seams (tests pin them).
var (
	now   = time.Now
	sleep = time.Sleep
)

// idRE is a safe id: a UUID or a short token of letters, digits and the
// characters "._:-". It is checked before any call.
var idRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]*$`)

// ValidID reports whether id is a safe id to search or print in a command.
func ValidID(id string) bool {
	return len(id) <= maxIDLength && idRE.MatchString(id) && !strings.Contains(id, "..")
}

func checkID(name, id string) error {
	if ValidID(id) {
		return nil
	}

	return clierr.Usage("invalid %s: use a transaction or request id (letters, digits and . _ : -, at most %d characters)",
		name, maxIDLength).WithHint("copy the X-Gravitee-Transaction-Id or X-Gravitee-Request-Id response header of the call")
}

// Result is the explanation of one request. Every field is on an allow-list:
// no headers, bodies, entrypoint request, payload or approval data.
type Result struct {
	ID        string `json:"id"`
	MatchedBy string `json:"matchedBy"`
	// Matches is the number of request logs the id matched, when more than
	// one (a transaction id shared by several requests): the newest is
	// explained, OtherRequestIDs lists the others (at most maxOthers).
	Matches         int      `json:"matches,omitempty"`
	OtherRequestIDs []string `json:"otherRequestIds,omitempty"`
	// Source is "decisions" when no request log exists (an A2A proxy
	// request on 4.14) and the result comes from the decision records.
	Source      string   `json:"source,omitempty"`
	Log         Log      `json:"log"`
	Authz       Authz    `json:"authz"`
	LikelyCause Cause    `json:"likelyCause"`
	Next        []string `json:"next"`
}

// Log is the allow-listed part of a v2 connection log.
type Log struct {
	Plan               *Ref      `json:"plan,omitempty"`
	Application        *Ref      `json:"application,omitempty"`
	Timestamp          string    `json:"timestamp,omitempty"`
	TransactionID      string    `json:"transactionId,omitempty"`
	RequestID          string    `json:"requestId"`
	APIID              string    `json:"apiId"`
	APIName            string    `json:"apiName,omitempty"`
	APIType            string    `json:"apiType,omitempty"`
	Method             string    `json:"method,omitempty"`
	Gateway            string    `json:"gateway,omitempty"`
	ErrorKey           string    `json:"errorKey,omitempty"`
	ErrorComponentName string    `json:"errorComponentName,omitempty"`
	ErrorComponentType string    `json:"errorComponentType,omitempty"`
	MCPMethod          string    `json:"mcpMethod,omitempty"`
	Endpoint           string    `json:"endpoint,omitempty"`
	Warnings           []Warning `json:"warnings"`
	Status             int       `json:"status"`
}

// Ref is a plan or an application.
type Ref struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// Warning is one log diagnostic, without its message.
type Warning struct {
	Key           string `json:"key"`
	ComponentType string `json:"componentType,omitempty"`
	ComponentName string `json:"componentName,omitempty"`
}

// Authz is the authorization side: the decision records of the request id.
type Authz struct {
	Note      string     `json:"note,omitempty"`
	Decisions []Decision `json:"decisions"`
	Total     int        `json:"total"`
	Found     bool       `json:"found"`
}

// Decision is the allow-listed part of one AUTHZ_DECISION record (no
// subject, no authz request context).
type Decision struct {
	EventID            string   `json:"eventId"`
	Decision           string   `json:"decision"`
	Outcome            string   `json:"outcome,omitempty"`
	Enforced           string   `json:"enforced,omitempty"`
	IndeterminateCause string   `json:"indeterminateCause,omitempty"`
	TargetPdpID        string   `json:"targetPdpId,omitempty"`
	PolicyGeneration   string   `json:"policyGeneration,omitempty"`
	Action             string   `json:"action,omitempty"`
	ResourceType       string   `json:"resourceType,omitempty"`
	ResourceID         string   `json:"resourceId,omitempty"`
	MatchedRules       []Rule   `json:"matchedRules"`
	Reasons            []string `json:"reasons"`
}

// Rule is one matched GAPL rule.
type Rule struct {
	ID     string `json:"id,omitempty"`
	Name   string `json:"name,omitempty"`
	Effect string `json:"effect,omitempty"`
}

type options struct {
	api  string
	wait time.Duration
}

// NewCommands returns `gctl ai explain`.
func NewCommands(f *factory.Factory) []*cobra.Command {
	o := &options{}

	cmd := &cobra.Command{
		Use:   "explain <transactionId|requestId>",
		Short: "Explain what happened to one gateway request",
		Long: "Explain one gateway request from its transaction id or request id (the X-Gravitee-Transaction-Id or " +
			"X-Gravitee-Request-Id response header). It searches the environment's request logs (POST {V2}/logs/search, " +
			"a read: TRANSACTION_ID, then REQUEST_ID; --api narrows it) for the last 30 days, polling until --wait runs " +
			"out because logs are indexed a few seconds after the call. It then reads the GAPL authorization decisions " +
			"of that request id (POST {GAMMA}/observability/logs/search with RECORD_TYPE=AUTHZ_DECISION and REQUEST_ID, " +
			"then GET logs/decisions/{eventId}). The result holds the API, plan, application, status, error key and " +
			"component, warnings, MCP method and endpoint (no userinfo or query), the decisions (decision, matched " +
			"rules, reasons, PDP, policy generation), a likely cause from a fixed table, and read-only next commands. " +
			"Headers, bodies, the subject and approval data are never part of it. Limits: verified on self-hosted " +
			"4.14.3 only (SaaS not verified); A2A proxy requests are not in the environment log search on 4.14.3; " +
			"approval state is not joined; EL condition and plan-selection failures are not recorded in warnings on " +
			"4.14, so a fail-open condition shows as a success with no error. When several requests share a transaction " +
			"id, the newest is explained and matches/otherRequestIds name the others (explain each by its request id). " +
			"An id with no request log (an A2A proxy request) is explained from its decision records (source: " +
			"decisions) when it has any; an id with neither within --wait exits 5.",
		Example: "  gctl ai explain <transactionId>\n" +
			"  gctl ai explain <requestId> --api <apiId> --wait 30s -o json",
		Args: aicmd.ExactArgs("transactionId|requestId"),
		RunE: func(_ *cobra.Command, args []string) error {
			return run(f, o, args[0])
		},
	}

	cmd.Flags().StringVar(&o.api, "api", "", "Narrow the log search to this API id")
	cmd.Flags().DurationVar(&o.wait, "wait", DefaultWait, "How long to poll for the log to be indexed (0 to 60s)")
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement, cmdmeta.SurfaceGamma)
	cmdmeta.VerifiedOn(cmd, "4.14.3")
	// Names, rule text and keys are written by API publishers and policy
	// authors, or echo what a client sent.
	cmdmeta.UntrustedOutputFields(cmd, "log.apiName", "log.plan.name", "log.application.name", "log.errorKey",
		"log.errorComponentName", "log.warnings", "log.mcpMethod", "log.endpoint", "log.gateway",
		"authz.decisions.matchedRules", "authz.decisions.reasons", "authz.decisions.action",
		"authz.decisions.resourceId", "authz.decisions.targetPdpId")

	return []*cobra.Command{cmd}
}

func run(f *factory.Factory, o *options, id string) error {
	p := aicmd.NewPrinter(f)
	if p.Format() == printer.FormatID {
		return clierr.Usage("-o id is not supported by ai explain").WithHint("use -o table, json or yaml")
	}

	if err := checkID("id", id); err != nil {
		return err
	}

	if o.api != "" {
		if err := checkID("--api", o.api); err != nil {
			return err
		}
	}

	if o.wait < 0 || o.wait > MaxWait {
		return clierr.Usage("--wait must be between 0s and %s", MaxWait)
	}

	svc, err := aileaf.Service(f)
	if err != nil {
		return err
	}

	deadline := now().Add(o.wait)

	hit, err := findLog(svc, id, o.api, deadline, o.wait)
	if err != nil && clierr.Classify(err).Code == clierr.CodeNotFound {
		// No request log: an A2A proxy request is not in the environment
		// log search on 4.14, but its decisions are in the Gamma one.
		res, found, ferr := fromDecisions(svc, id, o.api)
		if ferr != nil || !found {
			return err
		}

		return printResult(f, p, res)
	}

	if err != nil {
		return err
	}

	res := Result{ID: id, MatchedBy: hit.by, Log: toLog(hit.item)}
	if hit.total > 1 {
		res.Matches, res.OtherRequestIDs = hit.total, hit.others
	}

	res.Authz, err = findDecisions(svc, res.Log, deadline)
	if err != nil {
		return err
	}

	return printResult(f, p, res)
}

func printResult(f *factory.Factory, p *aicmd.Printer, res Result) error {
	res.LikelyCause = likelyCause(res.Log, res.Authz)
	res.Next = nextCommands(rootName(f), res)

	if aicmd.IsStructured(p.Format()) {
		return p.Value(res)
	}

	return printText(f, res)
}

// maxOthers caps the other request ids listed for a shared transaction id.
const maxOthers = 10

// logHit is the newest request log an id matched, how it matched, and the
// other requests of the same id.
type logHit struct {
	item   map[string]any
	by     string
	total  int
	others []string
}

// fromDecisions explains an id that has no request log from its
// AUTHZ_DECISION records (REQUEST_ID, then TRANSACTION_ID). found is false
// when there is none; a search the server refuses counts as none.
func fromDecisions(svc gamma.Service, id, api string) (Result, bool, error) {
	for _, by := range []string{MatchRequestID, MatchTransactionID} {
		filters := []map[string]any{
			{"name": "RECORD_TYPE", "operator": "EQ", "value": "AUTHZ_DECISION"},
			{"name": by, "operator": "EQ", "value": id},
		}

		if api != "" {
			filters = append(filters, map[string]any{"name": "API", "operator": "EQ", "value": api})
		}

		t := now().UTC()

		data, err := svc.SearchLogsFirstPage(map[string]any{"timeRange": window(t.Add(-Lookback), t.Add(time.Minute)), "filters": filters})
		if err != nil {
			if c := clierr.Classify(err); c != nil && c.Code == clierr.CodeInvalid {
				continue // the server does not take this filter
			}

			return Result{}, false, err
		}

		items, _, err := decodePage(data)
		if err != nil {
			return Result{}, false, err
		}

		if len(items) == 0 {
			continue
		}

		l := toLog(items[0])
		if ms, ok := items[0]["timestampEpochMs"].(json.Number); ok {
			if v, perr := ms.Int64(); perr == nil {
				l.Timestamp = time.UnixMilli(v).UTC().Format(time.RFC3339Nano)
			}
		}

		a, err := searchDecisions(svc, l)
		if err != nil {
			return Result{}, false, err
		}

		a.Note = "no request log: the result comes from the authorization decision records only (A2A proxy " +
			"requests are not in the environment log search on 4.14)"

		return Result{ID: id, MatchedBy: "AUTHZ_DECISION." + by, Source: "decisions", Log: l, Authz: a}, true, nil
	}

	return Result{}, false, nil
}

// rootName is the binary the next commands name: gctl or gctl-ro.
func rootName(f *factory.Factory) string {
	if f.ReadOnly {
		return "gctl-ro"
	}

	return "gctl"
}

// findLog searches the v2 environment logs by transaction id, then by
// request id, until one answers or the deadline passes.
func findLog(svc gamma.Service, id, api string, deadline time.Time, wait time.Duration) (logHit, error) {
	for {
		for _, by := range []string{MatchTransactionID, MatchRequestID} {
			hit, err := searchLog(svc, id, api, by)
			if err != nil || hit.item != nil {
				return hit, err
			}
		}

		left := deadline.Sub(now())
		if left <= 0 {
			return logHit{}, clierr.NotFound("no log found within %s; indexing can lag, or logging may be disabled on the API", wait).
				WithHint("retry with a longer --wait (at most 60s); logs older than 30 days are not searched")
		}

		sleep(min(PollInterval, left))
	}
}

// searchLog returns the newest log the id matches by the filter, the
// number of matches and the request ids of the others (a transaction id
// can be shared by several requests).
func searchLog(svc gamma.Service, id, api, by string) (logHit, error) {
	t := now().UTC()
	filters := []map[string]any{{"name": by, "operator": "EQ", "value": id}}

	if api != "" {
		filters = append(filters, map[string]any{"name": "API", "operator": "EQ", "value": api})
	}

	body := map[string]any{"timeRange": window(t.Add(-Lookback), t.Add(time.Minute)), "filters": filters}

	data, err := svc.SearchEnvLogs(body)
	if err != nil {
		return logHit{}, err
	}

	items, total, err := decodePage(data)
	if err != nil || len(items) == 0 {
		return logHit{}, err
	}

	hit := logHit{item: items[0], by: by, total: total}

	for _, it := range items[1:] {
		if r := clean(it["requestId"]); ValidID(r) && len(hit.others) < maxOthers {
			hit.others = append(hit.others, r)
		}
	}

	return hit, nil
}

func window(from, to time.Time) map[string]string {
	return map[string]string{"from": from.UTC().Format(time.RFC3339), "to": to.UTC().Format(time.RFC3339)}
}

// decodePage reads {data, pagination{totalCount}} keeping numbers exact.
func decodePage(data []byte) ([]map[string]any, int, error) {
	var page struct {
		Data       []map[string]any `json:"data"`
		Pagination struct {
			TotalCount int `json:"totalCount"`
		} `json:"pagination"`
	}

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	if err := dec.Decode(&page); err != nil {
		return nil, 0, clierr.Wrap(err, "unexpected log search answer")
	}

	return page.Data, max(page.Pagination.TotalCount, len(page.Data)), nil
}

// findDecisions reads the AUTHZ_DECISION records of the log's request id.
// A GAPL refusal without a record yet is searched again until the deadline
// (decisions are indexed like logs).
func findDecisions(svc gamma.Service, l Log, deadline time.Time) (Authz, error) {
	if !ValidID(l.RequestID) {
		return Authz{Decisions: []Decision{}, Note: noDecision}, nil
	}

	for {
		a, err := searchDecisions(svc, l)
		if err != nil || a.Found || l.ErrorKey != gaplAuthzErrorKey {
			return a, err
		}

		left := deadline.Sub(now())
		if left <= 0 {
			return a, nil
		}

		sleep(min(PollInterval, left))
	}
}

func searchDecisions(svc gamma.Service, l Log) (Authz, error) {
	from, to := now().Add(-Lookback), now().Add(time.Minute)

	if ts, err := time.Parse(time.RFC3339Nano, l.Timestamp); err == nil {
		from, to = ts.Add(-decisionSlack), ts.Add(decisionSlack)
	}

	filters := []map[string]any{
		{"name": "RECORD_TYPE", "operator": "EQ", "value": "AUTHZ_DECISION"},
		{"name": "REQUEST_ID", "operator": "EQ", "value": l.RequestID},
	}

	if ValidID(l.APIID) {
		filters = append(filters, map[string]any{"name": "API", "operator": "EQ", "value": l.APIID})
	}

	search := func(extra ...map[string]any) ([]map[string]any, int, error) {
		data, err := svc.SearchLogsFirstPage(map[string]any{"timeRange": window(from, to), "filters": append(filters, extra...)})
		if err != nil {
			return nil, 0, err
		}

		return decodePage(data)
	}

	items, total, err := search()
	if err != nil {
		return Authz{}, err
	}

	// The first page may miss a refusal among many permits (a tools/list
	// call has one record per tool): read the refusals on their own.
	if total > len(items) {
		denied, _, err := search(map[string]any{"name": "AUTHZ_DECISION", "operator": "IN",
			"value": []string{decisionForbid, decisionNotApplicable}})
		if err != nil {
			return Authz{}, err
		}

		items = append(denied, items...)
	}

	a := Authz{Decisions: []Decision{}, Total: total}
	seen := map[string]bool{}

	for _, it := range items {
		d := toDecision(it)
		if seen[d.EventID] || len(a.Decisions) == MaxDecisions {
			continue
		}

		seen[d.EventID] = true
		a.Decisions = append(a.Decisions, d)
	}

	// Refusals first (FORBID, then NOT_APPLICABLE), each group in the
	// server's order: the deciding record leads the list.
	sort.SliceStable(a.Decisions, func(i, j int) bool { return rank(a.Decisions[i]) < rank(a.Decisions[j]) })

	a.Found = len(a.Decisions) > 0
	if !a.Found {
		a.Note = noDecision

		return a, nil
	}

	return a, detail(svc, &a, l.APIID)
}

// detail re-reads the deciding record (the first FORBID, else the first
// NOT_APPLICABLE, else the first) with GET logs/decisions/{eventId}. A
// record gone since the search keeps the search's copy.
func detail(svc gamma.Service, a *Authz, apiID string) error {
	i := primary(a.Decisions)
	if !ValidID(a.Decisions[i].EventID) || !ValidID(apiID) {
		return nil
	}

	data, err := svc.GetDecision(a.Decisions[i].EventID, apiID)

	if err != nil {
		if clierr.Classify(err).Code == clierr.CodeNotFound {
			return nil
		}

		return err
	}

	var rec map[string]any

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	if dec.Decode(&rec) == nil && rec != nil {
		if d := toDecision(rec); d.Decision != "" {
			a.Decisions[i] = d
		}
	}

	return nil
}

func rank(d Decision) int {
	switch d.Decision {
	case decisionForbid:
		return 0
	case decisionNotApplicable:
		return 1
	}

	return 2
}

func primary(ds []Decision) int {
	for _, want := range []string{decisionForbid, decisionNotApplicable} {
		for i, d := range ds {
			if d.Decision == want {
				return i
			}
		}
	}

	return 0
}

// clean is the hostile-text rule for a server string: controls, escapes and bidi
// characters removed, line breaks shown as one symbol, secrets redacted.
func clean(v any) string {
	var s string

	switch t := v.(type) {
	case string:
		s = t
	case json.Number:
		s = t.String()
	case bool, float64, int:
		s = fmt.Sprint(t)
	default:
		return ""
	}

	return redact.Sanitize(redact.String(s))
}

func toRef(v any) *Ref {
	m, ok := v.(map[string]any)
	if !ok || clean(m["id"]) == "" {
		return nil
	}

	return &Ref{ID: clean(m["id"]), Name: clean(m["name"])}
}

func toLog(m map[string]any) Log {
	l := Log{
		Plan: toRef(m["plan"]), Application: toRef(m["application"]),
		Timestamp: clean(m["timestamp"]), TransactionID: clean(m["transactionId"]), RequestID: clean(m["requestId"]),
		APIID: clean(m["apiId"]), APIName: clean(m["apiName"]), APIType: clean(m["apiType"]), Method: clean(m["method"]),
		Gateway: clean(m["gateway"]), ErrorKey: clean(m["errorKey"]), ErrorComponentName: clean(m["errorComponentName"]),
		ErrorComponentType: clean(m["errorComponentType"]), MCPMethod: clean(m["mcpMethod"]),
		Endpoint: endpoint(m["endpoint"]), Warnings: []Warning{},
	}

	if n, ok := m["status"].(json.Number); ok {
		if v, err := n.Int64(); err == nil {
			l.Status = int(v)
		}
	}

	ws, _ := m["warnings"].([]any)
	for _, w := range ws {
		if wm, ok := w.(map[string]any); ok {
			l.Warnings = append(l.Warnings, Warning{Key: clean(wm["key"]), ComponentType: clean(wm["componentType"]),
				ComponentName: clean(wm["componentName"])})
		}
	}

	return l
}

// endpoint is the URL the gateway called, without userinfo, query or
// fragment; anything that is not an absolute http(s) URL is left out.
func endpoint(v any) string {
	s, _ := v.(string)

	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}

	u.User, u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = nil, "", false, "", ""

	return clean(u.String())
}

func toDecision(rec map[string]any) Decision {
	m, _ := rec["authz"].(map[string]any)

	d := Decision{
		EventID: clean(m["eventId"]), Decision: clean(m["decision"]), Outcome: clean(m["outcome"]),
		Enforced: clean(m["enforced"]), IndeterminateCause: clean(m["indeterminateCause"]),
		TargetPdpID: clean(m["targetPdpId"]), PolicyGeneration: clean(m["policyGeneration"]),
		Action: clean(m["action"]), ResourceType: clean(m["resourceType"]), ResourceID: clean(m["resourceId"]),
		MatchedRules: []Rule{}, Reasons: []string{},
	}

	rules, _ := m["matchedRules"].([]any)
	for _, r := range rules {
		if rm, ok := r.(map[string]any); ok {
			d.MatchedRules = append(d.MatchedRules, Rule{ID: clean(rm["id"]), Name: clean(rm["name"]), Effect: clean(rm["effect"])})
		}
	}

	reasons, _ := m["reasons"].([]any)
	for _, r := range reasons {
		if s := clean(r); s != "" {
			d.Reasons = append(d.Reasons, s)
		}
	}

	return d
}

// nextCommands are constant read-only templates filled with validated ids
// only; an id that is not safe drops its command.
func nextCommands(bin string, r Result) []string {
	next := []string{}
	api := r.Log.APIID

	if !ValidID(api) {
		return next
	}

	if ValidID(r.Log.RequestID) {
		next = append(next, bin+" ai observe log get "+r.Log.RequestID+" --api "+api)
	}

	if len(r.Authz.Decisions) > 0 {
		if ev := r.Authz.Decisions[primary(r.Authz.Decisions)].EventID; ValidID(ev) {
			next = append(next, bin+" ai observe decision "+ev+" --api "+api)
		}
	}

	return append(next, bin+" ai doctor --api "+api)
}

func printText(f *factory.Factory, r Result) error {
	if f.Quiet {
		return nil
	}

	var b strings.Builder

	row := func(label, value string) {
		if value != "" {
			fmt.Fprintf(&b, "%-13s %s\n", label, aicmd.Cell(value))
		}
	}

	ref := func(x *Ref) string {
		if x == nil {
			return "-"
		}

		return strings.TrimSpace(x.Name + " (" + x.ID + ")")
	}

	l := r.Log
	row("ID", r.ID+" (matched by "+r.MatchedBy+")")

	if r.Matches > 1 {
		row("MATCHES", fmt.Sprintf("%d requests share this id; the newest is explained; others: %s", r.Matches,
			strings.Join(r.OtherRequestIDs, ", ")))
	}

	if r.Source == "decisions" {
		row("SOURCE", "decision records only (no request log for this id)")
	}
	row("API", strings.TrimSpace(l.APIName+" ("+l.APIID+") "+l.APIType))
	row("STATUS", fmt.Sprint(l.Status))
	row("PLAN", ref(l.Plan))
	row("APPLICATION", ref(l.Application))

	if l.ErrorKey != "" {
		component := strings.Trim(l.ErrorComponentName+", "+l.ErrorComponentType, ", ")
		if component != "" {
			component = " (" + component + ")"
		}

		row("ERROR", l.ErrorKey+component)
	}

	row("MCP METHOD", l.MCPMethod)
	row("ENDPOINT", l.Endpoint)

	for _, w := range l.Warnings {
		row("WARNING", strings.TrimSpace(w.Key+" "+w.ComponentType+" "+w.ComponentName))
	}

	if !r.Authz.Found {
		row("AUTHZ", noDecision)
	}

	for _, d := range r.Authz.Decisions {
		rules := make([]string, 0, len(d.MatchedRules))
		for _, ru := range d.MatchedRules {
			rules = append(rules, ru.Name+" "+ru.Effect)
		}

		row("AUTHZ", fmt.Sprintf("%s %s on %s (pdp %s, generation %s) rules: %s", d.Decision, d.Action, d.ResourceID,
			d.TargetPdpID, d.PolicyGeneration, strings.Join(rules, ", ")))
	}

	if r.Authz.Total > len(r.Authz.Decisions) {
		row("", fmt.Sprintf("%d of %d decision records shown", len(r.Authz.Decisions), r.Authz.Total))
	}

	row("LIKELY CAUSE", r.LikelyCause.Text)

	for _, n := range r.Next {
		row("NEXT", n)
	}

	_, err := f.IOStreams.Out.Write([]byte(b.String()))

	return err
}

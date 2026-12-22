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

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/gamma"
)

// Concurrency is how many per-API reads run at once (03 discovery: 4).
const Concurrency = 4

// DefaultSyncMaxAge is the default --sync-max-age of AI-AUTHZ-002.
const DefaultSyncMaxAge = 7 * 24 * time.Hour

// Options select and tune a doctor run.
type Options struct {
	Now        func() time.Time
	Only       []string
	Skip       []string
	API        string
	SyncMaxAge time.Duration
	Strict     bool
}

// API is one AI API of the v2 list, as the checks need it.
type API struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

// Env is the shared, lazily filled state of one doctor run. Every read is
// done at most once and every server body stays in memory.
type Env struct {
	svc  gamma.Service
	ext  gamma.DiscoveryExt
	opts Options

	capsOnce sync.Once
	caps     *gamma.Capabilities
	capsErr  error

	apisOnce sync.Once
	apis     []API
	apisErr  error

	statesOnce sync.Once
	states     map[string]string
	stateErrs  map[string]error
	gone       map[string]bool

	detailsOnce sync.Once
	details     map[string]map[string]any
	detailErrs  map[string]error
}

// errAbort carries an error that stops the whole run (401: exit 3).
type errAbort struct{ err error }

func (e errAbort) Error() string { return e.err.Error() }

// Run executes the selected checks and returns the report. A 401 anywhere
// aborts the run with that error (exit 3, AI-CONN-001). When AI-CONN-001
// finds the management API unreachable (or answering 5xx), the report says
// so (Report.Unreachable) and the command exits 9 after printing it.
func Run(svc gamma.Service, opts Options) (Report, error) {
	if opts.Now == nil {
		opts.Now = time.Now
	}

	if opts.SyncMaxAge <= 0 {
		opts.SyncMaxAge = DefaultSyncMaxAge
	}

	checks, err := Select(opts.Only, opts.Skip)
	if err != nil {
		return Report{}, err
	}

	e := &Env{svc: svc, opts: opts}
	e.ext, _ = gamma.ExtOf(svc)

	var findings []Finding

	for _, c := range checks {
		out, abort := e.runOne(c)
		if abort != nil {
			return Report{}, abort
		}

		findings = append(findings, out...)
	}

	server := Server{}
	if caps, err := e.capabilities(); err == nil {
		server = Server{APIM: caps.APIM, Modules: caps.Modules, Verified: caps.Verified}
	}

	return NewReport(server, findings, opts.Strict), nil
}

// Select returns the checks to run: --check limits, --skip removes. An
// unknown id is a usage error.
func Select(only, skip []string) ([]Check, error) {
	for _, id := range append(append([]string{}, only...), skip...) {
		if _, ok := Lookup(id); !ok {
			return nil, clierr.Usage("unknown check id %q", clierr.Sanitize(id)).WithHint("run 'gctl ai doctor --list-checks'")
		}
	}

	want := map[string]bool{}
	for _, id := range only {
		want[id] = true
	}

	drop := map[string]bool{}
	for _, id := range skip {
		drop[id] = true
	}

	var out []Check

	for _, c := range Checks() {
		if (len(want) == 0 || want[c.ID]) && !drop[c.ID] {
			out = append(out, c)
		}
	}

	return out, nil
}

func (e *Env) runOne(c Check) (out []Finding, abort error) {
	defer func() {
		if r := recover(); r != nil {
			a, ok := r.(errAbort)
			if !ok {
				panic(r)
			}

			out, abort = nil, a.err
		}
	}()

	if c.Standalone {
		return c.Run(e), nil
	}

	caps, err := e.capabilities()
	if err != nil {
		return []Finding{e.skipErr(c, err)}, nil
	}

	for _, m := range c.Requires {
		if _, ok := caps.Modules[m]; !ok {
			return []Finding{skip(c, "the "+m+" module is absent")}, nil
		}
	}

	return c.Run(e), nil
}

// --- finding builders ------------------------------------------------------

func pass(c Check, message string) Finding {
	return Finding{ID: c.ID, Severity: c.Severity, Status: StatusPass, Title: c.Title, Message: message}
}

func skip(c Check, reason string) Finding {
	return Finding{ID: c.ID, Severity: c.Severity, Status: StatusSkip, Title: c.Title, Message: reason}
}

// fail builds a failure with a remediation from a constant template and
// validated ids. A template that cannot be filled (an unsafe id) leaves the
// remediation to the fallback template, which has no id.
func fail(c Check, severity, message string, res *Resource, evidence map[string]any, fallback []string, template []string, ids ...string) Finding {
	f := Finding{ID: c.ID, Severity: severity, Status: StatusFail, Title: c.Title, Message: message,
		Resource: res, Evidence: evidence}

	rem, err := BuildRemediation(template, ids...)
	if err != nil {
		rem, err = BuildRemediation(fallback)
	}

	if err == nil {
		f.Remediation, f.RemediationArgv = rem.Command, rem.Argv
	}

	return f
}

// skipErr turns a read error into a skip, or aborts the run on a 401.
func (e *Env) skipErr(c Check, err error) Finding {
	ce := clierr.Classify(err)

	switch ce.Code {
	case clierr.CodeAuth:
		panic(errAbort{err: err})
	case clierr.CodeForbidden:
		return skip(c, "insufficient permission to read what this check needs")
	case clierr.CodeNotFound, clierr.CodeUnsupported:
		return skip(c, "the server does not offer what this check needs")
	default:
		return skip(c, "the server could not be read ("+ce.Code.Name()+")")
	}
}

// --- shared reads ----------------------------------------------------------

func (e *Env) capabilities() (*gamma.Capabilities, error) {
	e.capsOnce.Do(func() { e.caps, e.capsErr = e.svc.Capabilities() })

	return e.caps, e.capsErr
}

// AIAPIs returns the AI APIs (every page, AI types only), limited to --api.
func (e *Env) AIAPIs() ([]API, error) {
	e.apisOnce.Do(func() {
		page, err := e.svc.ListAIAPIs()
		if err != nil {
			e.apisErr = err

			return
		}

		for _, raw := range page.Items {
			var a API
			if json.Unmarshal(raw, &a) != nil || a.ID == "" {
				continue
			}

			if e.opts.API == "" || a.ID == e.opts.API {
				e.apis = append(e.apis, a)
			}
		}

		sort.Slice(e.apis, func(i, j int) bool { return e.apis[i].ID < e.apis[j].ID })
	})

	return e.apis, e.apisErr
}

// States returns each AI API's deploymentState (AIM deployable general),
// read with Concurrency workers.
func (e *Env) States() (map[string]string, map[string]error, error) {
	apis, err := e.AIAPIs()
	if err != nil {
		return nil, nil, err
	}

	e.statesOnce.Do(func() {
		e.states, e.stateErrs = map[string]string{}, map[string]error{}
		e.gone = map[string]bool{}

		var mu sync.Mutex

		forEach(apis, func(a API) {
			s, err := e.svc.DeploymentState(a.ID)
			gone := err != nil && APIGone(e.svc, a.ID, err)

			mu.Lock()
			defer mu.Unlock()

			switch {
			case gone:
				e.gone[a.ID] = true
			case err != nil:
				e.stateErrs[a.ID] = err
			default:
				e.states[a.ID] = s
			}
		})
	})

	return e.states, e.stateErrs, nil
}

// Gone reports whether States found the API deleted after the v2 list.
func (e *Env) Gone(id string) bool {
	return e.gone[id]
}

// APIGone reports whether a per-API read failed because the API was deleted
// after the v2 list (a concurrent delete): err is a 404 and the v2 detail
// GET {V2}/apis/{id} is a 404 too. A 404 on an API that still exists is not
// "gone": the caller keeps it as an error, since dropping it would hide the
// API.
func APIGone(svc gamma.DeployableService, id string, err error) bool {
	if clierr.Classify(err).Code != clierr.CodeNotFound {
		return false
	}

	_, derr := svc.APIDefinition(id)

	return derr != nil && clierr.Classify(derr).Code == clierr.CodeNotFound
}

// Details returns each AI API's v2 detail, decoded in memory (redacted by
// the service). It is never printed: checks keep only booleans.
func (e *Env) Details() (map[string]map[string]any, map[string]error, error) {
	apis, err := e.AIAPIs()
	if err != nil {
		return nil, nil, err
	}

	e.detailsOnce.Do(func() {
		e.details, e.detailErrs = map[string]map[string]any{}, map[string]error{}

		var mu sync.Mutex

		forEach(apis, func(a API) {
			data, err := e.svc.APIDefinition(a.ID)

			var doc map[string]any
			if err == nil {
				if uerr := json.Unmarshal(data, &doc); uerr != nil {
					err = uerr
				}
			}

			mu.Lock()
			defer mu.Unlock()

			switch {
			case err != nil && clierr.Classify(err).Code == clierr.CodeNotFound:
				// Deleted after the v2 list: nothing left to check.
			case err != nil:
				e.detailErrs[a.ID] = err
			default:
				e.details[a.ID] = doc
			}
		})
	})

	return e.details, e.detailErrs, nil
}

// forEach runs fn over apis with Concurrency workers.
func forEach(apis []API, fn func(API)) {
	work := make(chan API)

	var wg sync.WaitGroup

	for range min(Concurrency, max(len(apis), 1)) {
		wg.Add(1)

		go func() {
			defer wg.Done()

			for a := range work {
				fn(a)
			}
		}()
	}

	for _, a := range apis {
		work <- a
	}

	close(work)
	wg.Wait()
}

// firstAbort panics with the first 401 among errs (it aborts the run).
func firstAbort(errs map[string]error) {
	for _, err := range errs {
		if clierr.Classify(err).Code == clierr.CodeAuth {
			panic(errAbort{err: err})
		}
	}
}

// proxyWord maps a v2 API type to its `gctl ai` group word.
func proxyWord(apiType string) string {
	switch apiType {
	case "LLM_PROXY":
		return "llm-proxy"
	case "MCP_PROXY":
		return "mcp-proxy"
	case "A2A_PROXY":
		return "a2a-proxy"
	}

	return ""
}

func apiResource(a API) *Resource {
	return &Resource{Kind: a.Type, ID: a.ID, Name: a.Name}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", one)
	}

	return fmt.Sprintf("%d %s", n, many)
}

// ParseIDs splits a comma list of check ids.
func ParseIDs(v string) []string {
	var out []string

	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}

	return out
}

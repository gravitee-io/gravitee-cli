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

// Package automation is the Automation API adapter (declarative upsert by
// hrid, idempotent, dryRun). It must not import factory.
package automation

import (
	"encoding/json"
	"errors"
	"fmt"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/redact"
)

// ErrNoServerDryRun is returned, before any request, when a dry run is
// asked of an operation whose server ignores dryRun (spikes S3, SB-AUTO-1:
// such a request would persist or delete for real).
var ErrNoServerDryRun = errors.New("the server has no dry run for this operation")

// Ref addresses one object: its kind, the parent hrid of a nested kind, and
// its hrid.
type Ref struct {
	Kind   *Kind
	Parent string
	Hrid   string
}

// String renders the ref as Kind/[parent/]hrid for messages.
func (r Ref) String() string {
	if r.Kind == nil {
		return r.Hrid
	}

	if r.Parent != "" {
		return r.Kind.Name + "/" + r.Parent + "/" + r.Hrid
	}

	return r.Kind.Name + "/" + r.Hrid
}

// PutResult is the answer to an upsert: the redacted state and the findings
// it carries.
type PutResult struct {
	State    json.RawMessage
	Findings Findings
}

// Client is the Automation API surface used by apply, diff, export and
// delete. Every method returns redacted JSON, except the …Unredacted
// variants, which only internal/apply may call (SEC-01).
type Client interface {
	// Get reads one object by hrid (redacted). 404 hrid.notFound when absent.
	Get(ref Ref) ([]byte, error)
	// GetUnredacted reads one object for the subset compare of apply/diff.
	GetUnredacted(ref Ref) ([]byte, error)
	// GetAPIByUUID reads a console-created v4 API by its UUID
	// (hridContainsUUID=true), redacted, for export --from-console.
	GetAPIByUUID(id string) ([]byte, error)
	// Put upserts one object. dryRun=true is refused with ErrNoServerDryRun,
	// before any request, for a kind without a server dry run.
	Put(ref Ref, body json.RawMessage, dryRun bool) (*PutResult, error)
	// Delete deletes one object. dryRun=true is refused with
	// ErrNoServerDryRun for a kind whose DELETE ignores dryRun.
	Delete(ref Ref, dryRun bool) error
	// Path returns the request path of ref (for plans), or an error for an
	// invalid id.
	Path(ref Ref, collection bool) (string, error)
	// REST returns the module-API surface on the same client.
	REST() REST
}

type automationClient struct {
	client   client.GraviteeClient
	resolved *config.ResolvedContext
}

// NewClient builds the Automation client on the shared, hardened client.
func NewClient(c client.GraviteeClient, r *config.ResolvedContext) Client {
	return &automationClient{client: c, resolved: r}
}

func (a *automationClient) base() *client.PathBuilder {
	return client.NewPath("/automation/organizations").ID(a.resolved.Org).Lit("environments").ID(a.resolved.Env)
}

// collection returns the PathBuilder of ref's collection.
func (a *automationClient) collection(ref Ref) (*client.PathBuilder, error) {
	if ref.Kind == nil {
		return nil, errors.New("no kind")
	}

	p := a.base()

	if ref.Kind.Nested() {
		if ref.Parent == "" {
			return nil, fmt.Errorf("%s needs %s", ref.Kind.Name, ref.Kind.ParentField)
		}

		p = p.Lit(ref.Kind.ParentRoute).ID(ref.Parent)
	}

	return p.Lit(ref.Kind.Route), nil
}

func (a *automationClient) Path(ref Ref, collection bool) (string, error) {
	p, err := a.collection(ref)
	if err != nil {
		return "", err
	}

	if !collection {
		p = p.ID(ref.Hrid)
	}

	return p.Build()
}

func (a *automationClient) GetUnredacted(ref Ref) ([]byte, error) {
	path, err := a.Path(ref, false)
	if err != nil {
		return nil, err
	}

	return a.client.Get(path)
}

func (a *automationClient) Get(ref Ref) ([]byte, error) {
	body, err := a.GetUnredacted(ref)
	if err != nil {
		return nil, err
	}

	return redact.JSON(body)
}

func (a *automationClient) GetAPIByUUID(id string) ([]byte, error) {
	path, err := a.base().Lit("apis").UUID(id).Query("hridContainsUUID", "true").Build()
	if err != nil {
		return nil, err
	}

	body, err := a.client.Get(path)
	if err != nil {
		return nil, err
	}

	return redact.JSON(body)
}

func (a *automationClient) Put(ref Ref, body json.RawMessage, dryRun bool) (*PutResult, error) {
	if dryRun && (ref.Kind == nil || !ref.Kind.DryRunPut) {
		return nil, ErrNoServerDryRun
	}

	p, err := a.collection(ref)
	if err != nil {
		return nil, err
	}

	if dryRun {
		p = p.Query("dryRun", "true")
	}

	path, err := p.Build()
	if err != nil {
		return nil, err
	}

	resp, err := a.client.Put(path, body)
	if err != nil {
		return nil, err
	}

	state, err := redact.JSON(resp)
	if err != nil {
		state = nil
	}

	return &PutResult{State: state, Findings: ParseState(resp)}, nil
}

func (a *automationClient) Delete(ref Ref, dryRun bool) error {
	if dryRun && (ref.Kind == nil || !ref.Kind.DryRunDelete) {
		return ErrNoServerDryRun
	}

	p, err := a.collection(ref)
	if err != nil {
		return err
	}

	p = p.ID(ref.Hrid)
	if dryRun {
		p = p.Query("dryRun", "true")
	}

	path, err := p.Build()
	if err != nil {
		return err
	}

	return a.client.Delete(path)
}

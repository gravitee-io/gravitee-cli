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
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/redact"
)

// REST is the narrow module-API surface the client-reconcile kinds and
// export --from-console use. It lives here, next to the Automation client,
// so commands never touch the raw client. Get redacts; the
// …Unredacted methods return raw bodies and may only be called from
// internal/apply (a grep test).
type REST interface {
	Get(path string) ([]byte, error)
	GetUnredacted(path string) ([]byte, error)
	PostUnredacted(path string, body any) ([]byte, error)
	PutUnredacted(path string, body any) ([]byte, error)
	// PutIfMatchUnredacted is a conditional PUT (If-Match: etag), for the
	// objects whose update answers 428 without one (guardrails). A client
	// without If-Match support is an unsupported operation.
	PutIfMatchUnredacted(path string, body any, etag string) ([]byte, error)
	Delete(path string) error
	// Gamma is {GAMMA} = /gamma/organizations/{org}/environments/{env}.
	Gamma() *client.PathBuilder
	// Module is {GAMMA}/modules/<name>.
	Module(name string) *client.PathBuilder
	// V2 is /management/v2/organizations/{org}/environments/{env}.
	V2() *client.PathBuilder
	// V1 is /management/organizations/{org}/environments/{env} (console
	// applications are read there).
	V1() *client.PathBuilder
}

type restClient struct {
	client   client.GraviteeClient
	resolved *config.ResolvedContext
}

// NewREST builds the module-API surface on the shared, hardened client.
func NewREST(c client.GraviteeClient, r *config.ResolvedContext) REST {
	return &restClient{client: c, resolved: r}
}

// REST returns the module-API surface on the same client.
func (a *automationClient) REST() REST {
	return NewREST(a.client, a.resolved)
}

func (r *restClient) Gamma() *client.PathBuilder {
	return client.NewPath("/gamma/organizations").ID(r.resolved.Org).Lit("environments").ID(r.resolved.Env)
}

func (r *restClient) Module(name string) *client.PathBuilder {
	return r.Gamma().Lit("modules", name)
}

func (r *restClient) V2() *client.PathBuilder {
	return client.NewPath("/management/v2/organizations").ID(r.resolved.Org).Lit("environments").ID(r.resolved.Env)
}

func (r *restClient) V1() *client.PathBuilder {
	return client.NewPath("/management/organizations").ID(r.resolved.Org).Lit("environments").ID(r.resolved.Env)
}

func (r *restClient) Get(path string) ([]byte, error) {
	body, err := r.client.Get(path)
	if err != nil {
		return nil, err
	}

	return redact.JSON(body)
}

func (r *restClient) GetUnredacted(path string) ([]byte, error) {
	return r.client.Get(path)
}

func (r *restClient) PostUnredacted(path string, body any) ([]byte, error) {
	return r.client.Post(path, body)
}

func (r *restClient) PutUnredacted(path string, body any) ([]byte, error) {
	return r.client.Put(path, body)
}

func (r *restClient) PutIfMatchUnredacted(path string, body any, etag string) ([]byte, error) {
	im, ok := r.client.(client.IfMatchClient)
	if !ok {
		return nil, clierr.Unsupported("this client cannot send a conditional update (If-Match)")
	}

	return im.PutIfMatch(path, body, etag)
}

func (r *restClient) Delete(path string) error {
	return r.client.Delete(path)
}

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
	"bytes"
	"io"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
)

type streams struct {
	out *bytes.Buffer
	err *bytes.Buffer
}

func testFactory(c client.GraviteeClient, ctxName string, protected bool) (*factory.Factory, streams) {
	s := streams{out: &bytes.Buffer{}, err: &bytes.Buffer{}}

	return &factory.Factory{
		Resolved: &config.ResolvedContext{
			Name: ctxName, URL: "https://user:pw@apim.example.com:8443/base", Token: "tok",
			Org: "DEFAULT", Env: "DEFAULT", Protected: protected,
		},
		Client:       c,
		IOStreams:    factory.IOStreams{Out: s.out, Err: s.err, In: io.NopCloser(&bytes.Buffer{})},
		OutputFormat: "json",
		Version:      "1.0.0-test",
	}, s
}

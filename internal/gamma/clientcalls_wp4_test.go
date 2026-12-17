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

package gamma

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// SEC-01 (review F10a): a raw response body is read only in the service's
// own helpers. Every direct s.client.<verb>( call in internal/gamma sits in
// one of these functions: get/post (redacting), getUnredacted (named
// callers only), the wp4 PUT/PATCH/DELETE helpers (redacting or bodiless),
// and the other area helpers listed below, each read before it was
// allowed. A new direct call fails this test.
func TestDirectClientCallsStayInTheHelpers(t *testing.T) {
	allowed := map[string]bool{
		"get": true, "getUnredacted": true, "post": true,
		"wp4Put": true, "wp4Patch": true, "wp4Delete": true,
		// wp5's helpers: the PUT redacts its response, the DELETE has none.
		"wp5Put": true, "wp5Delete": true,
		// wp3's helpers: PUT and POST redact a non-empty response, DELETE has none.
		"mcpPut": true, "mcpPost": true, "mcpDelete": true,
		// wp1's helpers: PUT and PATCH redact, DELETE has no body;
		// AMAgentCreate returns the redacted body and the client secret only
		// as the opaque OneTimeSecret.
		"w1Put": true, "w1Patch": true, "w1Delete": true, "AMAgentCreate": true,
		// wp5's CreateAgentIdentityAM: the same pattern, the client secret
		// only as the opaque secretout.Secret, the body redacted.
		"CreateAgentIdentityAM": true,
		// wp12's helpers: PUT, POST and the POST search pager redact,
		// DELETE has no body.
		"observePut": true, "observePost": true, "observeDelete": true, "observePostList": true,
		// wp11's shared write helpers (service_write.go): put and patch
		// redact, del has no body, getText masks value patterns in a CSV.
		"put": true, "patch": true, "del": true, "getText": true,
		// wp2's helpers: PUT and POST redact a non-empty response, DELETE
		// has no body.
		"authzPut": true, "authzPost": true, "authzDelete": true,
		// wp6's portal service: the subscription-form PUT redacts its
		// response; the two DELETEs have no body.
		"RemovePortalNavItem": true, "UpdateSubscriptionForm": true, "DeleteSubscriptionForm": true,
	}

	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}

	fset := token.NewFileSet()
	seen := 0

	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}

		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}

		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}

			ast.Inspect(fn.Body, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok {
					return true
				}

				if inner, ok := sel.X.(*ast.SelectorExpr); ok && inner.Sel.Name == "client" {
					seen++

					if !allowed[fn.Name.Name] {
						t.Errorf("%s: %s calls s.client.%s directly; use the redacting helpers (SEC-01)",
							fset.Position(sel.Pos()), fn.Name.Name, sel.Sel.Name)
					}
				}

				return true
			})
		}
	}

	if seen == 0 {
		t.Fatal("no s.client call found; the scan is vacuous")
	}
}

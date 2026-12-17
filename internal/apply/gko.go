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

package apply

import (
	"regexp"
	"strings"

	"gravitee.io/gctl/internal/automation"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/redact"
)

// secretTemplateRE matches GKO secret templating, [[ secret … ]] (APPLY-002).
var secretTemplateRE = regexp.MustCompile(`\[\[\s*secret\b`)

// buildDoc turns one normalised document into a Doc. Two shapes are
// accepted: a GKO manifest (apiVersion, kind, metadata, spec) and a bare
// spec (kind plus the spec fields at the top level).
func buildDoc(raw any, source, dir string) (*Doc, []Finding, error) {
	m, err := normalise(raw)
	if err != nil || m == nil {
		return nil, nil, clierr.Usage("%s is not a mapping", source)
	}

	kind, _ := m["kind"].(string)
	if kind == "" {
		return nil, nil, clierr.Usage("%s has no kind", source)
	}

	apiVersion, _ := m["apiVersion"].(string)
	meta, _ := m["metadata"].(map[string]any)
	name, _ := meta["name"].(string)

	body, shape := splitShape(m)

	doc := &Doc{Source: source, Dir: dir, APIVersion: apiVersion, Kind: kind, Shape: shape, Name: name, Body: body}

	if path := maskedPath(body, ""); path != "" {
		return nil, nil, clierr.Usage("%s: %s holds the mask value %s (APPLY-002)", source, path, redact.Mask).
			WithHint("put the real value, a secret:// reference, or valueFrom {file|env} in the manifest")
	}

	if rk := reconcileKindByName(kind); rk != nil {
		return buildReconcileDoc(doc, rk, apiVersion)
	}

	k := automation.KindByName(kind)
	if k == nil {
		return nil, nil, unknownKind(kind, source)
	}

	doc.auto = k

	return buildAutomationDoc(doc, meta)
}

// splitShape returns the request body and the shape name.
func splitShape(m map[string]any) (map[string]any, string) {
	if spec, ok := m["spec"].(map[string]any); ok {
		return spec, "gko"
	}

	body := map[string]any{}

	for k, v := range m {
		if k != "apiVersion" && k != "kind" && k != "metadata" {
			body[k] = v
		}
	}

	return body, "spec"
}

func unknownKind(kind, source string) *clierr.Error {
	if hint := automation.ImperativeHint(kind); hint != "" {
		return clierr.Unsupported("%s: kind %s cannot be applied declaratively", source, kind).
			WithHint("use " + hint)
	}

	return clierr.Unsupported("%s: unknown kind %s", source, clierr.Sanitize(kind)).
		WithHint("run 'gctl ai schema' to list the kinds apply supports")
}

func buildAutomationDoc(doc *Doc, meta map[string]any) (*Doc, []Finding, error) {
	var warns []Finding

	k := doc.auto

	if v := doc.APIVersion; v != "" && v != GctlAPIVersion && !strings.HasPrefix(v, "gravitee.io/") {
		warns = append(warns, Finding{Rule: "APPLY-003", Severity: "warning", Source: doc.Source,
			Message: "unexpected apiVersion; the document is read as an Automation " + k.Name})
	}

	if _, ok := doc.Body["contextRef"]; ok {
		delete(doc.Body, "contextRef")

		warns = append(warns, Finding{Rule: "APPLY-003", Severity: "warning", Source: doc.Source,
			Message: "spec.contextRef is ignored: gctl targets the current context"})
	}

	hrid, _ := doc.Body["hrid"].(string)
	if hrid == "" {
		hrid = doc.Name

		if ns, _ := meta["namespace"].(string); ns != "" && hrid != "" {
			warns = append(warns, Finding{Rule: "APPLY-003", Severity: "warning", Source: doc.Source,
				Message: "metadata.namespace without spec.hrid: GKO would use <namespace>-<name>, gctl uses metadata.name"})
		}

		if hrid != "" {
			doc.Body["hrid"] = hrid
		}
	}

	if !automation.ValidHridFor(k, hrid) {
		chars := "letters, digits, '_', '.', '-'"
		if k.NoDotHrid() {
			chars = "letters, digits, '_', '-'; no '.'"
		}

		return nil, nil, clierr.Usage("%s: %s needs a valid hrid (%s; 3 to 256 characters)",
			doc.Source, k.Name, chars).WithHint("set spec.hrid, or metadata.name for the GKO shape")
	}

	doc.Hrid = hrid

	if k.Nested() {
		parent, _ := doc.Body[k.ParentField].(string)
		if !automation.ValidHrid(parent) {
			return nil, nil, clierr.Usage("%s: %s needs %s, the hrid of its parent", doc.Source, k.Name, k.ParentField)
		}

		doc.Parent = parent
	}

	return doc, warns, nil
}

// maskedPath returns the JSON pointer of the first string that contains the
// redaction mask, or "".
func maskedPath(v any, path string) string {
	switch t := v.(type) {
	case map[string]any:
		for _, k := range sortedKeys(t) {
			if p := maskedPath(t[k], path+"/"+escapePointer(k)); p != "" {
				return p
			}
		}
	case []any:
		for i, c := range t {
			if p := maskedPath(c, path+"/"+itoa(i)); p != "" {
				return p
			}
		}
	case string:
		// A partly masked value (a URL's userinfo, "Bearer ********") is
		// refused too: it would overwrite the real credential.
		if redact.ContainsMask(t) {
			return path
		}
	}

	return ""
}

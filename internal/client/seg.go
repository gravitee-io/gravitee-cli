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

package client

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

// MaxIDLength is the longest id accepted in a path segment.
const MaxIDLength = 256

var uuidRE = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// ValidateID rejects ids that could change the shape of a request path:
// empty, ".", "..", control characters, "/", "?", "#", "%" and anything
// longer than MaxIDLength (SEC-09). Dots and colons inside an id are fine
// (authz entity ids such as "policy.x" or "Type::id").
func ValidateID(id string) error {
	switch {
	case id == "":
		return &IDError{Reason: "the id is empty"}
	case id == "." || id == "..":
		return &IDError{Reason: "the id is a dot segment"}
	case len(id) > MaxIDLength:
		return &IDError{Reason: "the id is longer than 256 characters"}
	case strings.ContainsAny(id, "/?#%\\"):
		return &IDError{Reason: "the id contains one of / ? # % \\"}
	}

	for _, r := range id {
		if unicode.IsControl(r) {
			return &IDError{Reason: "the id contains a control character"}
		}
	}

	return nil
}

// printableIDRE is the alphabet of an id gctl prints raw for -o id: no
// whitespace, quotes, shell metacharacters, bidi or zero-width characters.
var printableIDRE = regexp.MustCompile(`^[A-Za-z0-9._:@+=~-]+$`)

// ValidatePrintableID is the stricter check for ids printed one per line by
// -o id, which agents pipe into xargs or a shell word (SEC-09). On top of
// ValidateID it allows only [A-Za-z0-9._:@+=~-], refuses a leading "-" (it
// would be read as a flag) and any segment that starts with "..".
func ValidatePrintableID(id string) error {
	if err := ValidateID(id); err != nil {
		return err
	}

	switch {
	case !printableIDRE.MatchString(id):
		return &IDError{Reason: "the id contains a character that is unsafe to print raw"}
	case strings.HasPrefix(id, "-"):
		return &IDError{Reason: "the id starts with '-'"}
	case strings.HasPrefix(id, ".."):
		return &IDError{Reason: "the id starts with '..'"}
	}

	return nil
}

// ValidateUUID requires a canonical UUID.
func ValidateUUID(id string) error {
	if !uuidRE.MatchString(id) {
		return &IDError{Reason: "expected a UUID"}
	}

	return nil
}

// Seg validates an id and escapes it for use as one path segment.
func Seg(id string) (string, error) {
	if err := ValidateID(id); err != nil {
		return "", err
	}

	return url.PathEscape(id), nil
}

// PathBuilder assembles a request path from constant segments and validated,
// escaped id segments. The first error wins and is returned by Build.
type PathBuilder struct {
	err   error
	query url.Values
	b     strings.Builder
}

// NewPath starts a path from a trusted base such as "/gamma/organizations".
func NewPath(base string) *PathBuilder {
	p := &PathBuilder{}
	p.b.WriteString(strings.TrimRight(base, "/"))

	return p
}

// Lit appends constant, trusted segments (never user or server data).
func (p *PathBuilder) Lit(segs ...string) *PathBuilder {
	for _, s := range segs {
		p.b.WriteByte('/')
		p.b.WriteString(strings.Trim(s, "/"))
	}

	return p
}

// ID appends one validated and escaped id segment.
func (p *PathBuilder) ID(id string) *PathBuilder {
	seg, err := Seg(id)
	if err != nil && p.err == nil {
		p.err = err
	}

	p.b.WriteByte('/')
	p.b.WriteString(seg)

	return p
}

// UUID appends one id segment that must be a UUID.
func (p *PathBuilder) UUID(id string) *PathBuilder {
	if err := ValidateUUID(id); err != nil && p.err == nil {
		p.err = err
	}

	return p.ID(id)
}

// Query sets query parameters; empty values are omitted.
func (p *PathBuilder) Query(key, value string) *PathBuilder {
	if value == "" {
		return p
	}

	if p.query == nil {
		p.query = url.Values{}
	}

	p.query.Set(key, value)

	return p
}

// Build returns the path, with the encoded query when one was set.
func (p *PathBuilder) Build() (string, error) {
	if p.err != nil {
		return "", p.err
	}

	if len(p.query) == 0 {
		return p.b.String(), nil
	}

	return p.b.String() + "?" + p.query.Encode(), nil
}

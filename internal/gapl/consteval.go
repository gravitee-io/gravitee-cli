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

package gapl

import "strconv"

// truth is the static value of a condition: constant true, constant false,
// or unknown (it depends on the request).
type truth int

const (
	truthUnknown truth = iota
	truthTrue
	truthFalse
)

func (t truth) not() truth {
	switch t {
	case truthTrue:
		return truthFalse
	case truthFalse:
		return truthTrue
	}

	return truthUnknown
}

// requestVars are the variables a condition reads; `x == x` on one of them
// holds for every request.
var requestVars = map[string]bool{"principal": true, "action": true, "resource": true, "context": true}

// constTruth evaluates a condition body made only of literals: true/false,
// numbers and strings compared with == != < <= > >=, joined by && || ! and
// parentheses, plus `v == v` on a request variable. Anything else is
// unknown. It is a guard against an always-true condition hiding an
// unconditional permit (GAPL-010), not a GAPL evaluator: an empty body is
// treated as true (it constrains nothing).
func constTruth(toks []token) truth {
	if len(toks) == 0 {
		return truthTrue
	}

	if parts := splitTop(toks, "||"); len(parts) > 1 {
		return junction(parts, truthTrue)
	}

	if parts := splitTop(toks, "&&"); len(parts) > 1 {
		return junction(parts, truthFalse)
	}

	if toks[0].is(tokPunct, "!") {
		if len(toks) == 1 {
			return truthUnknown
		}

		return constTruth(toks[1:]).not()
	}

	if toks[0].is(tokPunct, "(") && skipGroup(toks, 0) == len(toks)-1 {
		if len(toks) == 2 {
			return truthUnknown
		}

		return constTruth(toks[1 : len(toks)-1])
	}

	if len(toks) == 1 {
		switch {
		case toks[0].is(tokIdent, "true"):
			return truthTrue
		case toks[0].is(tokIdent, "false"):
			return truthFalse
		}

		return truthUnknown
	}

	return compareTruth(toks)
}

// junction evaluates an || (decisive = true) or && (decisive = false) of
// parts: one decisive part decides it; all parts constant and none decisive
// gives the other value; otherwise it is unknown.
func junction(parts [][]token, decisive truth) truth {
	all := decisive.not()

	for _, p := range parts {
		switch constTruth(p) {
		case decisive:
			return decisive
		case truthUnknown:
			all = truthUnknown
		}
	}

	return all
}

// compareTruth evaluates `a OP b` where a and b are literals, or the same
// request variable on both sides.
func compareTruth(toks []token) truth {
	for i, t := range toks {
		if t.Kind != tokPunct || (t.Text != "==" && t.Text != "!=" && !comparisons[t.Text]) {
			continue
		}

		left, lok := literal(toks[:i])
		right, rok := literal(toks[i+1:])

		if !lok || !rok {
			if t.Text == "==" && sameVar(toks[:i], toks[i+1:]) {
				return truthTrue
			}

			return truthUnknown
		}

		return compareLiterals(left, right, t.Text)
	}

	return truthUnknown
}

// lit is a literal value: its kind and canonical text.
type lit struct {
	kind kind
	text string
}

// literal reads one literal (a string, a number with an optional leading
// minus, or true/false).
func literal(toks []token) (lit, bool) {
	switch {
	case len(toks) == 1 && (toks[0].Kind == tokString || toks[0].Kind == tokNumber):
		return lit{kind: toks[0].Kind, text: toks[0].Text}, true
	case len(toks) == 1 && (toks[0].is(tokIdent, "true") || toks[0].is(tokIdent, "false")):
		return lit{kind: tokIdent, text: toks[0].Text}, true
	case len(toks) == 2 && toks[0].is(tokPunct, "-") && toks[1].Kind == tokNumber:
		return lit{kind: tokNumber, text: "-" + toks[1].Text}, true
	}

	return lit{}, false
}

func compareLiterals(a, b lit, op string) truth {
	if a.kind == tokNumber && b.kind == tokNumber {
		x, xerr := strconv.ParseInt(a.text, 10, 64)
		y, yerr := strconv.ParseInt(b.text, 10, 64)

		if xerr != nil || yerr != nil {
			return truthUnknown
		}

		return boolTruth(map[string]bool{"==": x == y, "!=": x != y, "<": x < y, "<=": x <= y, ">": x > y, ">=": x >= y}[op])
	}

	switch op {
	case "==":
		return boolTruth(a == b)
	case "!=":
		return boolTruth(a != b)
	}

	return truthUnknown
}

func boolTruth(b bool) truth {
	if b {
		return truthTrue
	}

	return truthFalse
}

// sameVar reports `v == v` on the same bare request variable.
func sameVar(a, b []token) bool {
	return len(a) == 1 && len(b) == 1 && a[0].Kind == tokIdent && requestVars[a[0].Text] && a[0].Text == b[0].Text
}

// splitTop splits toks at the top-level occurrences of the punct op.
func splitTop(toks []token, op string) [][]token {
	var (
		out   [][]token
		start int
		depth int
	)

	for i, t := range toks {
		if t.Kind != tokPunct {
			continue
		}

		switch t.Text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		case op:
			if depth == 0 {
				out = append(out, toks[start:i])
				start = i + 1
			}
		}
	}

	return append(out, toks[start:])
}

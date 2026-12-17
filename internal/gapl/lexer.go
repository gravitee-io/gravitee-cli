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

import (
	"strings"
	"unicode"
)

// kind is a token kind.
type kind int

const (
	tokIdent  kind = iota // permit, principal, Group, unless …
	tokString             // "…" (Text holds the unquoted value)
	tokNumber             // 42
	tokSlot               // ?principal, ?resource
	tokPunct              // :: == != <= >= < > && || ! ( ) [ ] { } , ; . @ - + *
)

// token is one lexeme with its 1-based position (columns count runes).
type token struct {
	Text string
	Kind kind
	Line int
	Col  int
}

func (t token) is(k kind, text string) bool {
	return t.Kind == k && t.Text == text
}

// twoCharPuncts are matched before single characters.
var twoCharPuncts = []string{"::", "==", "!=", "<=", ">=", "&&", "||"}

// lex splits policy text into tokens. Comments (// to the end of the line,
// and /* … */ blocks, which the server accepts) and whitespace are dropped;
// an unterminated block comment runs to the end of the text. It never fails: an unterminated string runs to
// the end of its line, and an unknown character becomes a punct token, so the
// rules still see the rest of the text.
func lex(src string) []token {
	sc := &scanner{rs: []rune(src), line: 1, col: 1}

	for len(sc.rs) > 0 {
		sc.step()
	}

	return sc.out
}

// scanner walks the runes of a policy text and tracks the position.
type scanner struct {
	rs        []rune
	out       []token
	line, col int
}

func (sc *scanner) advance(n int) {
	for i := 0; i < n && len(sc.rs) > 0; i++ {
		if sc.rs[0] == '\n' {
			sc.line++
			sc.col = 1
		} else {
			sc.col++
		}

		sc.rs = sc.rs[1:]
	}
}

// emit records a token of the first n runes and consumes them.
func (sc *scanner) emit(k kind, text string, n int) {
	sc.out = append(sc.out, token{Kind: k, Text: text, Line: sc.line, Col: sc.col})
	sc.advance(n)
}

// span counts the runes from start that satisfy ok.
func (sc *scanner) span(start int, ok func(rune) bool) int {
	n := start
	for n < len(sc.rs) && ok(sc.rs[n]) {
		n++
	}

	return n
}

func (sc *scanner) step() {
	rs := sc.rs
	r := rs[0]

	switch {
	case r == '/' && len(rs) > 1 && rs[1] == '/':
		sc.advance(sc.span(0, func(c rune) bool { return c != '\n' }))
	case r == '/' && len(rs) > 1 && rs[1] == '*':
		sc.advance(blockCommentLen(rs))
	case unicode.IsSpace(r):
		sc.advance(1)
	case r == '"':
		text, n := lexString(rs)
		sc.emit(tokString, text, n)
	case isIdentStart(r):
		n := sc.span(1, isIdentPart)
		sc.emit(tokIdent, string(rs[:n]), n)
	case r == '?' && len(rs) > 1 && isIdentStart(rs[1]):
		n := sc.span(2, isIdentPart)
		sc.emit(tokSlot, string(rs[:n]), n)
	case unicode.IsDigit(r):
		n := sc.span(1, unicode.IsDigit)
		sc.emit(tokNumber, string(rs[:n]), n)
	default:
		n := 1

		for _, p := range twoCharPuncts {
			if string(rs[:min(2, len(rs))]) == p {
				n = 2

				break
			}
		}

		sc.emit(tokPunct, string(rs[:n]), n)
	}
}

// blockCommentLen is the rune length of the /* … */ comment at rs[0] (the
// whole rest of the text when it is not closed).
func blockCommentLen(rs []rune) int {
	for n := 2; n+1 < len(rs); n++ {
		if rs[n] == '*' && rs[n+1] == '/' {
			return n + 2
		}
	}

	return len(rs)
}

// lexString reads a double-quoted string starting at rs[0] and returns its
// unescaped value and the number of runes consumed (the line break of an
// unterminated string is not consumed).
func lexString(rs []rune) (string, int) {
	var b strings.Builder

	n := 1

	for n < len(rs) {
		switch rs[n] {
		case '\\':
			if n+1 < len(rs) && rs[n+1] != '\n' {
				b.WriteRune(rs[n+1])
				n += 2

				continue
			}

			n++
		case '"':
			return b.String(), n + 1
		case '\n':
			return b.String(), n
		default:
			b.WriteRune(rs[n])
			n++
		}
	}

	return b.String(), n
}

func isIdentStart(r rune) bool {
	return r == '_' || (r < unicode.MaxASCII && unicode.IsLetter(r))
}

func isIdentPart(r rune) bool {
	return isIdentStart(r) || (r < unicode.MaxASCII && unicode.IsDigit(r))
}

// statement is one policy: the tokens from its first annotation or effect up
// to (not including) its closing ";".
type statement struct {
	Tokens []token
}

// effect returns the permit/forbid token, or ok=false.
func (s statement) effect() (token, bool) {
	for i := 0; i < len(s.Tokens); i++ {
		t := s.Tokens[i]
		if t.is(tokPunct, "@") {
			// Skip the annotation: @name( … ).
			i = skipGroup(s.Tokens, i+2)

			continue
		}

		if t.Kind == tokIdent && (t.Text == "permit" || t.Text == "forbid") {
			return t, true
		}

		return token{}, false
	}

	return token{}, false
}

// scope returns the tokens between the effect's parentheses and the index
// after the closing parenthesis.
func (s statement) scope() ([]token, int) {
	for i, t := range s.Tokens {
		if t.Kind == tokIdent && (t.Text == "permit" || t.Text == "forbid") {
			if i+1 < len(s.Tokens) && s.Tokens[i+1].is(tokPunct, "(") {
				end := skipGroup(s.Tokens, i+1)

				return s.Tokens[i+2 : max(i+2, end)], end + 1
			}
		}
	}

	return nil, len(s.Tokens)
}

// condition is a when or unless clause and its body tokens.
type condition struct {
	Keyword token
	Body    []token
}

// conditions returns the when/unless clauses after the scope.
func (s statement) conditions() []condition {
	_, i := s.scope()

	var out []condition

	for i < len(s.Tokens) {
		t := s.Tokens[i]
		if t.Kind == tokIdent && i+1 < len(s.Tokens) && s.Tokens[i+1].is(tokPunct, "{") {
			end := skipGroup(s.Tokens, i+1)
			out = append(out, condition{Keyword: t, Body: s.Tokens[i+2 : max(i+2, end)]})
			i = end + 1

			continue
		}

		i++
	}

	return out
}

// skipGroup returns the index of the bracket that closes the one at open
// ("(", "[" or "{"), or len(toks) when it is unbalanced.
func skipGroup(toks []token, open int) int {
	if open >= len(toks) {
		return len(toks)
	}

	depth := 0

	for i := open; i < len(toks); i++ {
		if toks[i].Kind != tokPunct {
			continue
		}

		switch toks[i].Text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
			if depth == 0 {
				return i
			}
		}
	}

	return len(toks)
}

// split groups tokens into statements at top-level ";".
func split(toks []token) []statement {
	var (
		out   []statement
		cur   []token
		depth int
	)

	for _, t := range toks {
		if t.Kind == tokPunct {
			switch t.Text {
			case "(", "[", "{":
				depth++
			case ")", "]", "}":
				depth--
			case ";":
				if depth <= 0 {
					if len(cur) > 0 {
						out = append(out, statement{Tokens: cur})
					}

					cur, depth = nil, 0

					continue
				}
			}
		}

		cur = append(cur, t)
	}

	if len(cur) > 0 {
		out = append(out, statement{Tokens: cur})
	}

	return out
}

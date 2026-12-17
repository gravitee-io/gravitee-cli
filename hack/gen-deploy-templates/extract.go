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

package main

import (
	"regexp"
	"strings"
)

// block is one fenced code block of a docs page, with its context.
type block struct {
	line      int    // 1-based line of the opening fence
	lang      string // info string
	body      string // dedented body
	heading   string // nearest heading, cleaned
	anchor    string // its anchor id
	codeTitle string // GitBook {% code title %} or {% tab title %}
	context   string // prose since the nearest heading
}

var (
	fenceRE     = regexp.MustCompile("^(\\s*)(`{3,}|~{3,})\\s*([^\\s`]*)")
	headingRE   = regexp.MustCompile(`^(#{1,6})\s+(.*)$`)
	anchorIDRE  = regexp.MustCompile(`<a [^>]*id="([^"]+)"[^>]*>\s*</a>`)
	htmlTagRE   = regexp.MustCompile(`<[^>]+>`)
	mdLinkRE    = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	codeTitleRE = regexp.MustCompile(`\{%\s*code[^%]*title="([^"]*)"`)
	tabTitleRE  = regexp.MustCompile(`\{%\s*tab\s+title="([^"]*)"`)
	slugDropRE  = regexp.MustCompile(`[^a-z0-9 -]`)
)

// scanner walks a markdown page and collects its fenced blocks.
type scanner struct {
	lines     []string
	heading   string
	anchor    string
	tabTitle  string
	codeTitle string
	context   []string
	blocks    []block
}

func extractBlocks(page string) []block {
	s := &scanner{lines: strings.Split(page, "\n")}

	for i := 0; i < len(s.lines); i++ {
		if m := fenceRE.FindStringSubmatch(s.lines[i]); m != nil {
			i = s.readFence(i, m)

			continue
		}

		s.prose(s.lines[i])
	}

	return s.blocks
}

func (s *scanner) prose(line string) {
	trimmed := strings.TrimSpace(line)

	if m := headingRE.FindStringSubmatch(trimmed); m != nil {
		s.heading, s.anchor = cleanHeading(m[2])
		s.context = nil

		return
	}

	switch {
	case tabTitleRE.MatchString(trimmed):
		s.tabTitle = tabTitleRE.FindStringSubmatch(trimmed)[1]
	case strings.HasPrefix(trimmed, "{% endtab"):
		s.tabTitle = ""
	case codeTitleRE.MatchString(trimmed):
		s.codeTitle = codeTitleRE.FindStringSubmatch(trimmed)[1]
	case strings.HasPrefix(trimmed, "{% endcode"):
		s.codeTitle = ""
	}

	s.context = append(s.context, line)
}

// readFence reads the block opened at line i and returns the index of its
// closing fence.
func (s *scanner) readFence(i int, m []string) int {
	indent, fence, lang := len(m[1]), m[2], m[3]
	j := i + 1

	var body []string

	for ; j < len(s.lines); j++ {
		if strings.HasPrefix(strings.TrimSpace(s.lines[j]), fence[:3]) {
			break
		}

		body = append(body, dedent(s.lines[j], indent))
	}

	title := s.codeTitle
	if title == "" {
		title = s.tabTitle
	}

	s.blocks = append(s.blocks, block{
		line: i + 1, lang: strings.ToLower(lang), body: strings.Join(body, "\n"),
		heading: s.heading, anchor: s.anchor, codeTitle: title,
		context: strings.Join(s.context, "\n"),
	})
	s.codeTitle = ""

	return j
}

// dedent removes up to n leading spaces (the fence's list indentation).
func dedent(line string, n int) string {
	k := 0
	for k < n && k < len(line) && line[k] == ' ' {
		k++
	}

	return line[k:]
}

// cleanHeading strips anchors, tags, links and emphasis from a heading and
// returns it with its anchor id (GitBook's explicit id, else a slug).
func cleanHeading(h string) (string, string) {
	anchor := ""
	if m := anchorIDRE.FindStringSubmatch(h); m != nil {
		anchor = m[1]
	}

	h = anchorIDRE.ReplaceAllString(h, "")
	h = htmlTagRE.ReplaceAllString(h, "")
	h = mdLinkRE.ReplaceAllString(h, "$1")
	h = strings.NewReplacer("**", "", "`", "", "&#x20;", "", "\\", "").Replace(h)
	h = strings.Join(strings.Fields(h), " ")

	if anchor == "" {
		anchor = slugify(h)
	}

	return h, anchor
}

func slugify(s string) string {
	s = slugDropRE.ReplaceAllString(strings.ToLower(s), "")

	return strings.Join(strings.Fields(strings.ReplaceAll(s, "-", " ")), "-")
}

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

package redact

import (
	"encoding/base64"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Value-pattern rule (SEC-): applied to every string of MinPatternLength
// characters or more, including free text. Matches are replaced in place. The
// "name=value" credential rules (shortPatterns) apply at any length: a
// connection string such as "Pwd=hunter2;Srv=a" is short.

// MinPatternLength is the shortest string the pattern rule inspects.
const MinPatternLength = 20

type pattern struct {
	re   *regexp.Regexp
	repl string
}

// shortValue is the value of a "name=value" credential: a quoted string on
// one line (JAAS: password="…") or a bare run up to a separator.
const shortValue = `(?P<v>"[^"\n]+"|'[^'\n]+'|[^;&\s"',]+)`

// bareValue is a value without quotes. The api_key and header patterns keep
// it: a quoted value after them is mostly code (api_key="unused" in an SDK
// snippet), and under a JSON key the key rule masks the value anyway.
const bareValue = `(?P<v>[^;&\s"',]+)`

// shortPatterns name the secret, so they are safe on short strings too. The
// value is the group "v"; a quoted value keeps its quotes (maskValues).
var shortPatterns = []*regexp.Regexp{
	// Connection strings and free text: "Password=…;", "pwd=…", "password: …",
	// "passphrase=…".
	regexp.MustCompile(`(?i)\b(?:password|passwd|pwd|passphrase)\s*[=:]\s*` + shortValue),
	// A "token=" / "secret=" pair that starts a word.
	regexp.MustCompile(`(?i)(?:^|[\s;,(])(?:token|secret|client_secret|access_token|refresh_token)=` + shortValue),
	// "secret: …", "api_key: …", "api-key=…". The value may not
	// start with "/", so a "secret://…" reference is left alone.
	regexp.MustCompile(`(?i)(?:^|[\s;,(])(?:secret|client[_-]?secret|api[_-]?key)\s*[=:]\s*(?P<v>[^/;&\s"',][^;&\s"',]*)`),
	// Azure storage and Service Bus connection strings.
	regexp.MustCompile(`(?i)\b(?:AccountKey|SharedAccessKey|SharedAccessSignature)\s*=\s*` + shortValue),
	// A header credential written as "Name: value".
	regexp.MustCompile(`(?i)\b(?:x-api-key|api-key|x-auth-token|ocp-apim-subscription-key)\s*:\s*` + bareValue),
	regexp.MustCompile(`(?i)\b(?:proxy-)?authorization\s*:\s*(?:(?:token|bearer|basic|digest|apikey)\s+)*` + bareValue),
}

// maskValues masks the "v" group of every match of re in s. A quoted value
// is masked inside its quotes, so the surrounding text still parses; a
// reference (secret://…, an EL variable) is kept, as under a secret key.
func maskValues(re *regexp.Regexp, s string) string {
	return maskValuesIf(re, s, func(string) bool { return true })
}

// maskValuesIf is maskValues for the values (without quotes) that mask
// accepts.
func maskValuesIf(re *regexp.Regexp, s string, mask func(inner string) bool) string {
	vi := re.SubexpIndex("v")
	matches := re.FindAllStringSubmatchIndex(s, -1)

	if len(matches) == 0 {
		return s
	}

	var b strings.Builder

	last := 0

	for _, m := range matches {
		vs, ve := m[2*vi], m[2*vi+1]
		val := s[vs:ve]

		b.WriteString(s[last:vs])

		inner := strings.Trim(val, `"'`)
		if isReference(inner) || inner == "" || !mask(inner) {
			b.WriteString(val)
		} else if q := val[0]; (q == '"' || q == '\'') && len(val) >= 2 && val[len(val)-1] == q {
			b.WriteByte(q)
			b.WriteString(Mask)
			b.WriteByte(q)
		} else {
			b.WriteString(Mask)
		}

		last = ve
	}

	b.WriteString(s[last:])

	return b.String()
}

var patterns = []pattern{
	{regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY(?: BLOCK)?-----(?s:.*?)(?:-----END [A-Z ]*PRIVATE KEY(?: BLOCK)?-----|$)`), Mask},
	{regexp.MustCompile(`eyJ[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]*`), Mask},
	{regexp.MustCompile(`(?i)(bearer[\s\x{200b}-\x{200d}\x{2060}\x{feff}]+)\S{16,}`), "${1}" + Mask},
	// Secret query parameters (the OAuth and
	// pre-signed-URL names, the "-" spellings, access-token).
	{queryCredentialRE, "${1}" + Mask},
	// Vault service tokens, Stripe-style live and test keys.
	{regexp.MustCompile(`\bhvs\.[A-Za-z0-9_-]{20,}`), Mask},
	{regexp.MustCompile(`\b(?:sk|rk)_(?:live|test)_[A-Za-z0-9]{16,}`), Mask},
	// Webhook URLs that carry their secret in the path.
	{regexp.MustCompile(`(https://hooks\.slack\.com/(?:services|workflows|triggers)/)[^\s"'?#]+`), "${1}" + Mask},
	{regexp.MustCompile(`(https://(?:discord|discordapp)\.com/api/webhooks/)[^\s"'?#]+`), "${1}" + Mask},
	{regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{16,}`), Mask},
	{regexp.MustCompile(`\b(?:AKIA|ASIA)[A-Z0-9]{16}\b`), Mask},
	{regexp.MustCompile(`\bghp_[A-Za-z0-9]{20,}`), Mask},
	{regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}`), Mask},
	{regexp.MustCompile(`\bxox[abpr]-[A-Za-z0-9-]{10,}`), Mask},
	{regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{30,}`), Mask},
	{regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}`), Mask},
	// xAI and Groq API keys.
	{regexp.MustCompile(`\bxai-[A-Za-z0-9]{20,}`), Mask},
	{regexp.MustCompile(`\bgsk_[A-Za-z0-9]{20,}`), Mask},
}

// basicRE finds "Basic <base64>"; maskBasic masks it only when the base64
// decodes to "user:password", so prose such as "Basic authentication" stays.
// It runs at any length: "Basic dXNlcjpwYXNz" is short.
// queryCredentialRE is a credential-named query parameter (?key=…, &token=…).
var queryCredentialRE = regexp.MustCompile(`(?i)([?&](?:key|api[-_]?key|token|access[-_]?token|refresh[-_]?token|id[-_]?token|auth[-_]?token|` +
	`client[-_]?secret|secret|sig|signature|password|x-amz-signature|x-amz-credential|x-amz-security-token|` +
	`x[-_]?api[-_]?key|code|client[-_]?assertion)=)[^&\s#"']+`)

var basicRE = regexp.MustCompile(`(?i)\bbasic\s+[A-Za-z0-9+/]{4,}={0,2}`)

func maskBasic(match string) string {
	fields := strings.Fields(match)
	cred := fields[len(fields)-1]

	decoded, err := base64.StdEncoding.DecodeString(cred)
	if err != nil || !strings.Contains(string(decoded), ":") {
		return match
	}

	return strings.TrimSuffix(match, cred) + Mask
}

// userinfoRE finds URL userinfo: an optional user, ":", a password, then the
// "@" before the host. The user part may be empty ("redis://:pw@h"), and the
// password may hold "/" or further "@": the match
// runs to the last "@" of the authority.
var userinfoRE = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)[^/\s:@]*:[^\s@]*@(?:[^\s@/?#]*@)*`)

// portPathRE is "host:port/…": what userinfoRE also matches when a URL has
// a port, a path and an "@" later on ("https://h.example.com:8080/p?mail=a@b").
// The port is 1 to 5 digits; the host must also look like one (hostLike), or
// "https://user:1234/abc@h" would keep the password "1234/abc".
var portPathRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://([^/\s:@]*):[0-9]{1,5}(?:[/?#]|$)`)

// hostLike reports whether s reads as a host name: a dotted name or
// address, or localhost. A bare word ("user", "admin") reads as a user name.
func hostLike(s string) bool {
	return strings.Contains(s, ".") || strings.EqualFold(s, "localhost")
}

func maskUserinfo(match string) string {
	if m := portPathRE.FindStringSubmatch(match); m != nil && hostLike(m[1]) {
		return match
	}

	scheme, _, _ := strings.Cut(match, "://")

	return scheme + "://" + Mask + "@"
}

// String applies the value-pattern rule to free text.
func String(s string) string {
	for _, re := range shortPatterns {
		s = maskValues(re, s)
	}

	s = basicRE.ReplaceAllStringFunc(s, maskBasic)

	if utf8.RuneCountInString(s) < MinPatternLength {
		return s
	}

	s = userinfoRE.ReplaceAllStringFunc(s, maskUserinfo)

	for _, p := range patterns {
		s = p.re.ReplaceAllString(s, p.repl)
	}

	return s
}

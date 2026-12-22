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

package cmdutil

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/redact"
)

// Environment variable names for CLI overrides.
// Per-product: GCTL_APIM_URL, GCTL_APIM_TOKEN, GCTL_AM_URL, GCTL_AM_TOKEN.
// Shared: GCTL_ORG, GCTL_ENV (apply to whichever product is used).
const (
	EnvOrg = "GCTL_ORG"
	EnvEnv = "GCTL_ENV"
)

func productEnvURL(product string) string {
	return "GCTL_" + strings.ToUpper(product) + "_URL"
}

func productEnvToken(product string) string {
	return "GCTL_" + strings.ToUpper(product) + "_TOKEN"
}

// SetupConfig loads the unified config file. Idempotent - skips if already loaded.
// Called from product PersistentPreRunE and root-level commands (login, context).
func SetupConfig(f *factory.Factory) error {
	if f.Config != nil {
		return nil
	}

	p, err := config.Path()
	if err != nil {
		return err
	}

	f.ConfigPath = p

	cfg, err := config.LoadFrom(p)
	if err != nil {
		return err
	}

	f.Config = cfg

	return nil
}

// ResolveProductContext resolves the product-specific block from the unified config
// and creates the HTTP client. Called from each product's PersistentPreRunE.
// Priority: env vars > CLI flags > config file > defaults.
func ResolveProductContext(f *factory.Factory, product string) error {
	f.Product = product

	// Env vars can bypass config entirely (useful for CI/CD).
	envURL := os.Getenv(productEnvURL(product))
	envToken := os.Getenv(productEnvToken(product))

	if envURL != "" && envToken != "" {
		envURL = normalizeEnvURL(f, productEnvURL(product), envURL)

		f.Resolved = &config.ResolvedContext{
			Name:   "env",
			URL:    envURL,
			Token:  envToken,
			Type:   product,
			Org:    envOrDefault(EnvOrg, f.Overrides.Org, config.DefaultOrg),
			Env:    envOrDefault(EnvEnv, f.Overrides.EnvID, config.DefaultEnv),
			Domain: f.Overrides.Domain,
		}

		f.Client = client.NewHTTPClient(client.HTTPClientConfig{
			BaseURL:  f.Resolved.URL,
			Token:    f.Resolved.Token,
			Debug:    f.Debug,
			DebugOut: f.IOStreams.Err,
		})

		return nil
	}

	resolved, err := f.Config.Resolve(f.Overrides, product)
	if err != nil {
		// Allow commands that don't need a context (login, context).
		f.ContextResolveErr = err

		return nil
	}

	// Env vars override individual fields even when using config file.
	if envOrg := os.Getenv(EnvOrg); envOrg != "" {
		resolved.Org = envOrg
	}

	if envEnv := os.Getenv(EnvEnv); envEnv != "" {
		resolved.Env = envEnv
	}

	f.Resolved = resolved
	f.Client = client.NewHTTPClient(client.HTTPClientConfig{
		BaseURL:  resolved.URL,
		Token:    resolved.Token,
		Debug:    f.Debug,
		DebugOut: f.IOStreams.Err,
	})

	return nil
}

// normalizeEnvURL keeps the path prefix of a GCTL_<PRODUCT>_URL (for example
// https://host/am) and drops a /management... path, a console or UI path, a
// query or a fragment pasted with it, with a warning on stderr that never
// shows the query or fragment. A URL that does not parse is returned
// unchanged, so the request reports the problem as before.
func normalizeEnvURL(f *factory.Factory, name, raw string) string {
	parsed, err := ParseLoginURLDetail(raw)
	if err != nil || !parsed.HasDropped() {
		return raw
	}

	if f.IOStreams.Err != nil {
		fmt.Fprint(f.IOStreams.Err, DroppedURLWarning(name, parsed))
	}

	return parsed.Base
}

func envOrDefault(envKey, flagValue, defaultValue string) string {
	if v := os.Getenv(envKey); v != "" {
		return v
	}

	if flagValue != "" {
		return flagValue
	}

	return defaultValue
}

// ContextHeader returns a formatted string showing the current context info for help display.
// Shows the actual resolved values (env vars > flags > config).
func ContextHeader(f *factory.Factory, product string) string {
	if f.Resolved == nil {
		return ""
	}

	r := f.Resolved

	source := r.Name
	if r.Name == "env" {
		source = fmt.Sprintf("env (%s, %s)", productEnvURL(product), productEnvToken(product))
	}

	return fmt.Sprintf("\n  Context:   %s\n  URL:       %s\n  Org:       %s\n  Env:       %s\n",
		source, r.URL, r.Org, r.Env)
}

// AddOutputFlags adds -o/--output, -q/--quiet, and --no-headers as persistent flags on a command.
// Call this on resource parent commands (api, plan, domain...) so that only
// commands producing output expose these flags.
func AddOutputFlags(cmd *cobra.Command, f *factory.Factory) {
	cmd.PersistentFlags().StringVarP(&f.OutputFormat, "output", "o", "table", "Output format: table, json, yaml, id")
	cmd.PersistentFlags().BoolVarP(&f.Quiet, "quiet", "q", false, "Suppress output on success (errors still go to stderr)")
	cmd.PersistentFlags().BoolVar(&f.NoHeaders, "no-headers", false, "Hide table headers (only applies to table output)")
}

// RequireContext returns an error if no context is configured.
func RequireContext(f *factory.Factory) error {
	if f.ContextResolveErr != nil {
		return f.ContextResolveErr
	}

	if f.Resolved == nil {
		product := f.Product
		if product == "" {
			product = "apim"
		}

		return fmt.Errorf("no context configured\nHint: run 'gctl login %s' to get started", product)
	}

	return nil
}

// V2EnvPath builds a V2 environment-scoped API path.
func V2EnvPath(f *factory.Factory, path string) string {
	return client.V2Path(f.Resolved.Env, path)
}

// V1EnvPath builds a V1 org+env-scoped API path.
func V1EnvPath(f *factory.Factory, path string) string {
	return client.V1Path(f.Resolved.Org, f.Resolved.Env, path)
}

// AMEnvPath builds an AM environment-scoped API path using factory context.
func AMEnvPath(f *factory.Factory, path string) string {
	return client.AMEnvPath(f.Resolved.Org, f.Resolved.Env, path)
}

// AMDomainPath builds an AM domain-scoped API path using factory context.
func AMDomainPath(f *factory.Factory, path string) string {
	return client.AMDomainPath(f.Resolved.Org, f.Resolved.Env, f.Resolved.Domain, path)
}

func AMGatewayURL(f *factory.Factory, flag, domainID string) (string, error) {
	if flag != "" {
		return strings.TrimRight(flag, "/"), nil
	}

	if env := os.Getenv("AM_GATEWAY"); env != "" {
		return strings.TrimRight(env, "/"), nil
	}

	data, err := f.AM().GetEntrypoints(domainID)
	if err != nil {
		return "", fmt.Errorf("cannot read the gateway URL of domain %s, pass --gateway: %w", domainID, err)
	}

	var entrypoints []struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(data, &entrypoints); err != nil {
		return "", fmt.Errorf("failed to parse the entrypoints of domain %s: %w", domainID, err)
	}

	for _, e := range entrypoints {
		if e.URL != "" {
			return strings.TrimRight(e.URL, "/"), nil
		}
	}

	return "", fmt.Errorf("domain %s has no gateway entrypoint, pass --gateway", domainID)
}

// AMDomainPathFor builds a domain-scoped path using an explicit domainID.
func AMDomainPathFor(f *factory.Factory, domainID, path string) string {
	return client.AMDomainPath(f.Resolved.Org, f.Resolved.Env, domainID, path)
}

// RequireAMContext returns an error if no AM context is configured.
func RequireAMContext(f *factory.Factory) error {
	if f.Resolved == nil {
		return fmt.Errorf("no AM context configured\nHint: run 'gctl login am' to get started")
	}

	if f.Resolved.Type != "am" {
		return fmt.Errorf("current context '%s' is not an AM context (type: %s)\nHint: switch to an AM context with 'gctl config use-context <am-context>'", f.Resolved.Name, f.Resolved.Type)
	}

	return nil
}

// RequireAMDomain returns an error if no AM domain is set in the context.
func RequireAMDomain(f *factory.Factory) error {
	if err := RequireAMContext(f); err != nil {
		return err
	}

	if f.Resolved.Domain == "" {
		return fmt.Errorf("no domain selected\nHint: run 'gctl am set domain <id>' to select a domain")
	}

	return nil
}

// ReadJSONFile reads a JSON file and returns the raw content.
func ReadJSONFile(path string) (json.RawMessage, error) {
	return ReadJSONInput(path, nil)
}

// AcceptFlagAs lets a command take alias for its flag name (--application
// for --app): one option, whichever of the two names the caller learned from
// another command. The help shows name only.
func AcceptFlagAs(cmd *cobra.Command, name, alias string) {
	cmd.Flags().SetNormalizeFunc(func(_ *pflag.FlagSet, n string) pflag.NormalizedName {
		if n == alias {
			n = name
		}

		return pflag.NormalizedName(n)
	})
}

// ReadJSONInput reads JSON from a file if path is non-empty, otherwise from r.
// A path of "-" reads from r, so "-f -" works on every command that takes a
// JSON file. If r is a terminal (nothing piped), it returns an error immediately.
//
// Input that still holds the redaction mask is refused (exit 2): gctl's
// printed output is redacted, so a get or export saved from stdout and sent
// back would store the mask as the credential.
func ReadJSONInput(path string, r io.Reader) (json.RawMessage, error) {
	data, err := readJSONInput(path, r)
	if err != nil {
		return nil, err
	}

	if err := rejectMasked(data); err != nil {
		return nil, err
	}

	return data, nil
}

// ReadJSONInputKeepMask is ReadJSONInput without the masked-value refusal,
// for a command that restores masked values from the stored object itself
// (apim api update). The caller must refuse what it cannot restore.
func ReadJSONInputKeepMask(path string, r io.Reader) (json.RawMessage, error) {
	return readJSONInput(path, r)
}

// RejectMasked refuses (exit 2) a JSON document with a masked value in any
// string, as ReadJSONInput does.
func RejectMasked(data []byte) error {
	return rejectMasked(data)
}

// rejectMasked refuses a JSON document with a masked value in any string.
func rejectMasked(data []byte) error {
	if !bytes.Contains(data, []byte(redact.Mask)) {
		return nil
	}

	var doc any
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil
	}

	paths := redact.MaskedPaths(doc)
	if len(paths) == 0 {
		return nil
	}

	shown := paths
	if len(shown) > 5 {
		shown = shown[:5]
	}

	return clierr.Usage("the input holds %d masked value(s) (%s): printed output is redacted, so a value read back "+
		"from it is not the real one; nothing was sent", len(paths), clierr.Sanitize(strings.Join(shown, ", "))).
		WithHint("put the real values back (or a secret:// or EL reference), or save the object with " +
			"'gctl apim api export <id> -f <file>' or --show-secrets")
}

func readJSONInput(path string, r io.Reader) (json.RawMessage, error) {
	if path == "-" {
		path = ""
	}

	if path != "" {
		path = filepath.Clean(path)
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("failed to read '%s': %w", path, err)
		}
		if !json.Valid(data) {
			return nil, fmt.Errorf("failed to read '%s': invalid JSON", path)
		}
		return data, nil
	}

	if r == nil || isTerminal(r) {
		return nil, fmt.Errorf("no input provided\nHint: use -f <file> or pipe JSON to stdin\nExample: envsubst < config.json | gctl ...")
	}

	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("failed to read stdin: %w", err)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("stdin: empty input\nHint: use -f <file> or pipe JSON to stdin\nExample: envsubst < config.json | gctl ...")
	}
	if !json.Valid(data) {
		return nil, fmt.Errorf("stdin: invalid JSON")
	}
	return data, nil
}

func ReadPatchFile(path string, r io.Reader) (map[string]any, error) {
	body := map[string]any{}
	if path == "" {
		return body, nil
	}

	data, err := ReadJSONInput(path, r)
	if err != nil {
		return nil, err
	}

	if err := json.Unmarshal(data, &body); err != nil {
		return nil, fmt.Errorf("patch file must hold a JSON object: %w", err)
	}
	if body == nil {
		return nil, fmt.Errorf("patch file must hold a JSON object, not null")
	}

	return body, nil
}

func isTerminal(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}

// NewPrinter creates a Printer from the factory settings, validating the output format.
func NewPrinter(f *factory.Factory) (*printer.Printer, error) {
	switch f.OutputFormat {
	case printer.FormatTable, printer.FormatJSON, printer.FormatYAML, printer.FormatID:
		return printer.New(f.OutputFormat, f.IOStreams.Out, f.IOStreams.Err, f.Quiet, f.NoHeaders), nil
	default:
		return nil, fmt.Errorf("invalid output format %q\nHint: allowed values are table, json, yaml, id", f.OutputFormat)
	}
}

// MaskToken masks a token for display, showing only the last 3 characters.
func MaskToken(token string) string {
	if len(token) <= 3 {
		return "***"
	}

	return strings.Repeat("*", len(token)-3) + token[len(token)-3:]
}

// PrintPaginationHint prints the "Showing X-Y of Z (page M/N)" message for APIM paginated responses.
func PrintPaginationHint(p *printer.Printer, page, perPage, pageCount, totalCount, pageItemsCount int, isAll bool) {
	if totalCount == 0 {
		return
	}

	start := (page-1)*perPage + 1
	end := start + pageItemsCount - 1

	if pageCount > 1 {
		hint := " Use --all to fetch all results."
		if isAll || page == pageCount {
			hint = ""
		}

		p.PrintHint("Showing %d-%d of %d (page %d/%d).%s",
			start, end, totalCount, page, pageCount, hint)
	} else {
		p.PrintHint("Showing %d-%d of %d (page %d/%d).",
			start, end, totalCount, page, pageCount)
	}
}

// ValidateURL checks that a URL is well-formed with a scheme and host.
func ValidateURL(rawURL string) error {
	if rawURL == "" {
		return fmt.Errorf("URL is required")
	}

	if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
		return fmt.Errorf("invalid URL %q\nHint: URL must start with http:// or https://", rawURL)
	}

	return nil
}

var loginURLPathRE = regexp.MustCompile(`^/management/organizations/([^/]+)(?:/environments/([^/]+))?`)

// LoginURL is a control-plane URL split into what gctl stores and what it
// drops. Base keeps any path prefix in front of /management (a reverse
// proxy that serves AM under https://host/am, for example).
type LoginURL struct {
	// Base is scheme://host[:port][/prefix], without a trailing slash and
	// without userinfo.
	Base string
	// Org and Env come from a /management/organizations/<org>[/environments/<env>] path.
	Org string
	Env string
	// Prefix is the path kept in Base ("" when none).
	Prefix string
	// Management is true when the path had a /management segment, so the
	// prefix is the part in front of it rather than the whole path.
	Management bool
	// Dropped is the path that is not kept in Base: the /management...
	// path, or the whole path of a console or UI URL. Empty when no path
	// was dropped. It never holds the query or the fragment, which can
	// carry credentials: see DroppedQuery and DroppedFragment.
	Dropped string
	// UIPath is true when Dropped is a console or UI path (a /console or
	// /ui segment) rather than a /management path.
	UIPath bool
	// DroppedQuery and DroppedFragment report a query string or fragment
	// that was dropped. Their values are never kept or shown.
	DroppedQuery    bool
	DroppedFragment bool
}

// uiSegments are path segments of the APIM console and AM UI URLs
// (https://host/console/, https://host/am/ui/). A URL with one of them and
// no /management segment is a UI URL: its path is no API prefix.
var uiSegments = []string{"console", "ui"}

// ParseLoginURLDetail splits a control-plane URL. The path up to the first
// /management segment is a prefix and is kept in Base; the /management path
// itself (gctl adds API paths) is dropped and reported in Dropped, so
// callers can say what they removed. A path without /management is kept
// whole, unless it is a console or UI path (a /console or /ui segment):
// that one is dropped like before the prefix was kept, and UIPath is set.
// Any query or fragment is dropped and only reported as present.
func ParseLoginURLDetail(raw string) (LoginURL, error) {
	if err := ValidateURL(raw); err != nil {
		return LoginURL{}, err
	}

	u, perr := url.Parse(raw)
	if perr != nil {
		return LoginURL{}, fmt.Errorf("invalid URL %q: %w", raw, perr)
	}

	prefix, suffix := splitManagementPath(u.EscapedPath())
	prefix = strings.TrimRight(prefix, "/")

	out := LoginURL{Management: suffix != "", Dropped: suffix}

	if !out.Management && isUIPath(prefix) {
		out.Dropped, out.UIPath, prefix = prefix, true, ""
	}

	out.Prefix = prefix
	out.Base = u.Scheme + "://" + u.Host + prefix

	if m := loginURLPathRE.FindStringSubmatch(suffix); m != nil {
		out.Org = m[1]
		out.Env = m[2]
	}

	out.DroppedQuery = u.RawQuery != "" || u.ForceQuery
	out.DroppedFragment = u.Fragment != ""

	return out, nil
}

// isUIPath reports whether an escaped path has a console or UI segment.
func isUIPath(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		for _, ui := range uiSegments {
			if strings.EqualFold(seg, ui) {
				return true
			}
		}
	}

	return false
}

// splitManagementPath cuts an escaped URL path before its first
// "/management" segment: "/am/management/organizations/X" gives "/am" and
// "/management/organizations/X". A path without that segment is all prefix.
func splitManagementPath(p string) (prefix, suffix string) {
	for i := 0; i+len("/management") <= len(p); i++ {
		if !strings.HasPrefix(p[i:], "/management") {
			continue
		}

		if end := i + len("/management"); end == len(p) || p[end] == '/' {
			return p[:i], p[i:]
		}
	}

	return p, ""
}

// ParseLoginURL takes a raw management URL - either a base (https://host, or
// https://host/prefix behind a reverse proxy) or one including a
// /management/organizations/<org>[/environments/<env>[/...]] path - and
// returns the base URL plus the extracted org and env. The base keeps any
// path prefix in front of /management; the /management path, a console or
// UI path, the query and the fragment are dropped (see ParseLoginURLDetail).
// Only the URL scheme prefix is validated.
func ParseLoginURL(raw string) (baseURL, org, env string, err error) {
	parsed, err := ParseLoginURLDetail(raw)
	if err != nil {
		return "", "", "", err
	}

	return parsed.Base, parsed.Org, parsed.Env, nil
}

// HasDropped reports whether any part of the URL is not kept in Base.
func (l LoginURL) HasDropped() bool {
	return l.Dropped != "" || l.DroppedQuery || l.DroppedFragment
}

// DroppedURLWarning is the stderr text printed when part of a URL is not
// stored: it names what was dropped and the URL gctl keeps. It is empty
// when nothing was dropped. The query and fragment are named, never shown:
// they can carry tokens.
func DroppedURLWarning(source string, parsed LoginURL) string {
	if !parsed.HasDropped() {
		return ""
	}

	var parts []string

	if parsed.Dropped != "" {
		parts = append(parts, fmt.Sprintf("%q", parsed.Dropped))
	}

	if parsed.DroppedQuery {
		parts = append(parts, "the query string")
	}

	if parsed.DroppedFragment {
		parts = append(parts, "the fragment")
	}

	if parsed.UIPath {
		return fmt.Sprintf("Warning: %s: %q looks like a console or UI path; dropped %s; using %s\n"+
			"         If the management API is served under a path prefix, use that URL: %s/<prefix>\n",
			source, parsed.Dropped, strings.Join(parts, ", "), parsed.Base, parsed.Base)
	}

	return fmt.Sprintf("Warning: %s: dropped %s (gctl adds API paths itself); using %s\n",
		source, strings.Join(parts, ", "), parsed.Base)
}

// PrefixNotice is the stderr text printed when a login URL without a
// /management segment keeps a path prefix: gctl cannot tell an API prefix
// from a page path, so it names the prefix and where requests go. Empty
// when no prefix is kept or the prefix came from a /management URL.
func PrefixNotice(source string, parsed LoginURL) string {
	if parsed.Prefix == "" || parsed.Management {
		return ""
	}

	return fmt.Sprintf("Note: %s: keeping the path prefix %q; requests go to %s/management/...\n"+
		"      If this is a console or portal URL, use the management API URL instead.\n",
		source, parsed.Prefix, parsed.Base)
}

// DisplayURL is a URL as gctl shows it in human output: without userinfo,
// query or fragment, which can carry credentials. Input that does not parse
// is shown only when it has no "@" and no "?".
func DisplayURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		if strings.ContainsAny(raw, "@?#") {
			return "<unparseable URL>"
		}

		return raw
	}

	u.User = nil
	u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = "", false, "", ""

	return u.String()
}

// ParseCurl extracts the URL and bearer token from a curl command string.
// Accepts shell-style quoting (single or double quotes) and ignores curl flags
// other than -H / --header. The first http(s) token is taken as the URL; the
// first -H value whose content matches "Authorization: Bearer <token>" (case
// insensitive on the keywords) yields the token. Returns errors when the URL or
// the Authorization header cannot be found.
func ParseCurl(cmd string) (rawURL, token string, err error) {
	tokens, err := shellSplit(cmd)
	if err != nil {
		return "", "", fmt.Errorf("curl command: %w", err)
	}

	rawURL, token = scanCurlTokens(tokens)

	if rawURL == "" {
		return "", "", fmt.Errorf("curl command: missing URL\nHint: use devtools \"Copy as cURL\" so the request URL is included")
	}

	if token == "" {
		return "", "", fmt.Errorf("curl command: missing Authorization: Bearer header\nHint: the curl must include -H 'Authorization: Bearer <token>'")
	}

	return rawURL, token, nil
}

func scanCurlTokens(tokens []string) (rawURL, token string) {
	for i := 0; i < len(tokens); i++ {
		tk := tokens[i]

		if rawURL == "" && (strings.HasPrefix(tk, "http://") || strings.HasPrefix(tk, "https://")) {
			rawURL = tk
			continue
		}

		switch {
		case tk == "-H" || tk == "--header":
			if i+1 < len(tokens) {
				if t := extractBearer(tokens[i+1]); t != "" && token == "" {
					token = t
				}

				i++
			}
		case strings.HasPrefix(tk, "--header="):
			if t := extractBearer(strings.TrimPrefix(tk, "--header=")); t != "" && token == "" {
				token = t
			}
		}
	}

	return rawURL, token
}

// extractBearer returns the token from a header value like
// "Authorization: Bearer xxx" (case insensitive on the keywords), or "" if the
// value does not match.
func extractBearer(headerValue string) string {
	h := strings.TrimSpace(headerValue)

	const authPrefix = "Authorization:"
	if len(h) < len(authPrefix) || !strings.EqualFold(h[:len(authPrefix)], authPrefix) {
		return ""
	}

	rest := strings.TrimSpace(h[len(authPrefix):])

	const bearerPrefix = "Bearer "
	if len(rest) < len(bearerPrefix) || !strings.EqualFold(rest[:len(bearerPrefix)], bearerPrefix) {
		return ""
	}

	return strings.TrimSpace(rest[len(bearerPrefix):])
}

// shellSplit tokenizes a command line the way a POSIX shell would, for the
// subset of syntax used by curl commands pasted from browser devtools: single
// quotes (literal), double quotes (with \" and \\ escapes), backslash escapes
// outside quotes, and whitespace as token separators.
func shellSplit(s string) ([]string, error) {
	l := &shellLexer{s: s}

	for i := 0; i < len(s); i++ {
		skip, err := l.step(i)
		if err != nil {
			return nil, err
		}

		i += skip
	}

	if l.inSingle || l.inDouble {
		return nil, fmt.Errorf("unterminated quoted string")
	}

	l.flush()

	return l.tokens, nil
}

type shellLexer struct {
	s          string
	tokens     []string
	cur        strings.Builder
	hasContent bool
	inSingle   bool
	inDouble   bool
}

func (l *shellLexer) step(i int) (int, error) {
	switch {
	case l.inSingle:
		l.stepSingle(l.s[i])

		return 0, nil
	case l.inDouble:
		return l.stepDouble(i), nil
	default:
		return l.stepUnquoted(i)
	}
}

func (l *shellLexer) stepSingle(c byte) {
	if c == '\'' {
		l.inSingle = false
	} else {
		l.cur.WriteByte(c)
	}
}

func (l *shellLexer) stepDouble(i int) int {
	c := l.s[i]

	if c == '"' {
		l.inDouble = false

		return 0
	}

	if c == '\\' && i+1 < len(l.s) {
		next := l.s[i+1]
		if next == '"' || next == '\\' || next == '$' || next == '`' {
			l.cur.WriteByte(next)

			return 1
		}
	}

	l.cur.WriteByte(c)

	return 0
}

func (l *shellLexer) stepUnquoted(i int) (int, error) {
	c := l.s[i]

	switch c {
	case '\'':
		l.inSingle = true
		l.hasContent = true
	case '"':
		l.inDouble = true
		l.hasContent = true
	case '\\':
		if i+1 >= len(l.s) {
			return 0, fmt.Errorf("trailing backslash")
		}

		l.cur.WriteByte(l.s[i+1])
		l.hasContent = true

		return 1, nil
	case ' ', '\t', '\n', '\r':
		l.flush()
	default:
		l.cur.WriteByte(c)
		l.hasContent = true
	}

	return 0, nil
}

func (l *shellLexer) flush() {
	if l.hasContent {
		l.tokens = append(l.tokens, l.cur.String())
		l.cur.Reset()

		l.hasContent = false
	}
}

// StringField extracts a value from a map[string]any and formats it as a string.
func StringField(item any, key string) string {
	m, ok := item.(map[string]any)
	if !ok {
		return ""
	}

	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}

	if f, ok := v.(float64); ok {
		return strconv.FormatInt(int64(f), 10)
	}

	return fmt.Sprintf("%v", v)
}

// ValidatePagination checks that page and perPage are positive.
func ValidatePagination(page, perPage int) error {
	if page < 1 {
		return fmt.Errorf("--page must be >= 1, got %d", page)
	}

	if perPage < 1 {
		return fmt.Errorf("--per-page must be >= 1, got %d", perPage)
	}

	return nil
}

// TimestampField extracts a timestamp from a map[string]any and formats it as ISO 8601.
// Handles both string timestamps (returned as-is) and numeric epoch milliseconds.
func TimestampField(item any, key string) string {
	m, ok := item.(map[string]any)
	if !ok {
		return ""
	}

	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}

	switch ts := v.(type) {
	case string:
		return ts
	case float64:
		return time.UnixMilli(int64(ts)).UTC().Format(time.RFC3339)
	}

	return fmt.Sprintf("%v", v)
}

// ValidateEnum checks that a value is in the allowed set.
func ValidateEnum(value, flag string, allowed []string) error {
	for _, a := range allowed {
		if value == a {
			return nil
		}
	}

	return fmt.Errorf("invalid value '%s' for flag --%s\nHint: allowed values are %s", value, flag, strings.Join(allowed, ", "))
}

// RequireNonEmpty rejects empty or whitespace-only values for required
// positional args and flag values. cobra.ExactArgs and MarkFlagRequired
// check presence, not content, so "" passes through otherwise.
func RequireNonEmpty(name, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s cannot be empty", name)
	}

	return nil
}

// PrintActionResult renders the outcome of an action verb (delete, start,
// stop, deploy...) that the server acknowledges without returning a body.
// In structured formats it emits a stable {id, status} envelope so scripts
// can parse. In -o id it prints the id alone. Otherwise it falls back to
// the human message.
func PrintActionResult(p *printer.Printer, id, status, humanMsg string) error {
	if printer.IsStructured(p.Format) || p.Format == printer.FormatID {
		return p.PrintDetail(map[string]string{"id": id, "status": status})
	}

	p.PrintMessage("%s", humanMsg)

	return nil
}

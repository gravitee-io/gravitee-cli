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

package cmd

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	amauth "gravitee.io/gctl/cmd/am/auth"
	"gravitee.io/gctl/internal/authstate"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
)

const loginLongFmt = `Configure credentials for a Gravitee %s instance.

Three modes:
  Interactive (for humans): run without arguments and paste the curl from
      Gravitee's UI. URL, token, org, env are parsed automatically.
  Flags (for agents/scripts): --url, --token, --context, --org, --env.
  Env vars (for CI): GCTL_%s_URL, GCTL_%s_TOKEN, GCTL_ORG, GCTL_ENV. These
      bypass the config file entirely, no 'gctl login' needed.

A path prefix in front of /management is kept, in --url and in GCTL_%s_URL:
behind a reverse proxy that serves %s at https://host/%s, use https://host/%s
(a pasted https://host/%s/management/... URL gives the same). The /management
path itself, a query and a fragment are dropped with a warning on stderr that
shows the URL gctl uses (never the query or fragment values). A console or UI
URL (a /console or /ui segment, such as https://host/console/) is not a prefix:
its path is dropped with a warning. Any other path without /management is
kept as the prefix, with a note on stderr naming it.

The Token: prompt and --token-stdin on a terminal do not echo the token. A curl
command pasted at the URL prompt is echoed as typed, token included: to keep the
token off the screen, enter the URL, then the token at the Token: prompt.

--token-stdin reads the token from a redirect or a pipe (see the examples), so it
never appears in argv or the shell history. A login replaces the token of an
existing context of the same name. A context that already exists may hold an
expired or rejected token: when a command fails with exit 3 (HTTP 401), it names
the context and its URL, and 'gctl context list' marks it (Auth: failed); log in
again with --token-stdin and the same --context.

Login makes the context current. The current context is shared by every
terminal and agent that uses this config file, so a login that switches away
from another current context says so on stderr. --no-use saves the context
without making it current: select it per command with --context.

--org and --env default to DEFAULT; a new context stores the value it uses, so
'gctl context list' shows it.`

type loginProductOptions struct {
	factory       *factory.Factory
	product       string
	url           string
	token         string
	tokenStdin    bool
	contextName   string
	org           string
	envID         string
	user          string
	password      string
	passwordStdin bool
	tokenName     string
	noUse         bool
}

func newLoginCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "login [apim|am]",
		Short: "Configure credentials for a Gravitee product",
		Long: `Configure credentials for a Gravitee product (APIM or AM).

Three modes:
  Interactive (for humans): 'gctl login apim' or 'gctl login am' without args.
      Paste the curl from Gravitee's UI, URL/token/org/env are parsed automatically.
  Flags (for agents/scripts): --url, --token, --context, --org, --env.
  Env vars (for CI): GCTL_APIM_URL, GCTL_APIM_TOKEN, GCTL_AM_URL, GCTL_AM_TOKEN,
      GCTL_ORG, GCTL_ENV. These bypass the config file entirely.`,
		Example: `  gctl login apim    # interactive for APIM
  gctl login am      # interactive for AM`,
		Args: cobra.NoArgs,
	}

	cmd.AddCommand(newLoginProductCmd(f, "apim"))
	cmd.AddCommand(newLoginProductCmd(f, "am"))

	return cmd
}

func newLoginProductCmd(f *factory.Factory, product string) *cobra.Command {
	opts := &loginProductOptions{factory: f, product: product}
	productUpper := strings.ToUpper(product)

	cmd := &cobra.Command{
		Use:   product,
		Short: fmt.Sprintf("Configure credentials for a Gravitee %s instance", productUpper),
		Long:  fmt.Sprintf(loginLongFmt, productUpper, productUpper, productUpper, productUpper, productUpper, product, product, product),
		Example: fmt.Sprintf(`  gctl login %s
      Interactive: paste the curl command from Gravitee's UI.

  gctl login %s --url https://%s.example.com --token-stdin --context prod < token.txt
      Non-interactive: the token from a file (redirect), never in argv.

  printf '%%s' "$GRAVITEE_TOKEN" | gctl login %s --url https://%s.example.com --token-stdin --context prod
      Non-interactive: the token from a pipe.

  gctl login %s --url https://%s.example.com --token gioat_abc123 --context prod
      Non-interactive with flags (CI only: a flag value is visible in the process list).`,
			product, product, product, product, product, product, product),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return opts.run(cmd)
		},
	}

	cmd.Flags().StringVar(&opts.url, "url", "", "URL of the Gravitee control plane")
	cmd.Flags().StringVar(&opts.token, "token", "", "Personal Access Token (prefer --token-stdin: a flag value is visible in the process list)")
	cmd.Flags().BoolVar(&opts.tokenStdin, "token-stdin", false, "Read the Personal Access Token from stdin")
	cmd.Flags().StringVar(&opts.contextName, "context", "default", "Context name")
	cmd.Flags().StringVar(&opts.org, "org", config.DefaultOrg, "Organization ID")
	cmd.Flags().StringVar(&opts.envID, "env", config.DefaultEnv, "Environment ID")

	if f.ReadOnly {
		// gctl-ro login only adds a context: it never mints a token (a
		// server-side write, so --user is not registered), never overwrites
		// an existing context and never changes the current one (SEC-13 (a),
		// 04 §2.3 P4/P5). Its usage errors are exit 2.
		cmd.Long += roLoginNote
		cmd.Example = fmt.Sprintf(`  gctl-ro login %s --url https://%s.example.com --token-stdin --context agent < token.txt
      Add a new context for a read-only token. Existing contexts are never changed.`, product, product)
		cmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
			return clierr.Usage("%s", clierr.Sanitize(err.Error())).
				WithHint("gctl-ro login only adds a new context from --url and --token or --token-stdin; use gctl (not gctl-ro) to mint a token with --user")
		})

		return cmd
	}

	cmd.Flags().BoolVar(&opts.noUse, "no-use", false, "Save the context without making it the current one")

	if product == "am" {
		cmd.Example += `

  gctl login am --url http://localhost:8093 --user admin --password-stdin --context local < password.txt
      Log in with a username and password, mint a token, and save it (for local stacks).
      The token is saved to the context and never printed.`
		cmd.Flags().StringVar(&opts.user, "user", "", "Username: log in and mint a Personal Access Token instead of passing --token")
		cmd.Flags().StringVar(&opts.password, "password", "", "Password for --user (use --password-stdin to avoid leaks)")
		cmd.Flags().BoolVar(&opts.passwordStdin, "password-stdin", false, "Read the --user password from stdin")
		cmd.Flags().StringVar(&opts.tokenName, "token-name", "gctl", "Name of the token minted for --user")
	}

	return cmd
}

// roLoginNote is appended to the login help in gctl-ro.
const roLoginNote = `

gctl-ro: login adds a NEW context only. It refuses a context name that already
exists and cannot mint a token (--user is gctl only). It does not change the
current context: the new context becomes current only when it is the first
context in the config file; otherwise select it with --context.`

func (o *loginProductOptions) run(cmd *cobra.Command) error {
	o.contextName = config.NormalizeContextName(o.contextName)

	if o.tokenStdin {
		if o.token != "" {
			return o.usage("--token and --token-stdin cannot be used together")
		}

		token, err := readTokenFromStdin(o.factory.IOStreams.In)
		if err != nil {
			return o.usage("%s", err.Error())
		}

		o.token = token
	}

	if o.user != "" {
		if err := o.mintToken(cmd); err != nil {
			return err
		}
	}

	if o.url == "" && o.token == "" {
		return runInteractiveLogin(o.factory, o.product)
	}

	if o.url == "" {
		return o.usage("--url is required\nHint: run 'gctl login %s' without flags for interactive mode", o.product)
	}

	if o.token == "" {
		return o.usage("--token is required\nHint: run 'gctl login %s' without flags for interactive mode", o.product)
	}

	parsed, err := cmdutil.ParseLoginURLDetail(o.url)
	if err != nil {
		return err
	}

	warnDropped(o.factory.IOStreams.Err, "--url", parsed)

	o.url = parsed.Base
	org, env := parsed.Org, parsed.Env

	orgFromURL := org != ""
	envFromURL := env != ""

	if orgFromURL && !cmd.Flags().Changed("org") {
		o.org = org
	}

	if envFromURL && !cmd.Flags().Changed("env") {
		o.envID = env
	}

	return o.save(
		orgFromURL || cmd.Flags().Changed("org"),
		envFromURL || cmd.Flags().Changed("env"),
	)
}

// warnDropped names, on stderr, the part of a URL that is not stored, and a
// path prefix kept from a URL without /management (it may be a page path).
func warnDropped(w io.Writer, source string, parsed cmdutil.LoginURL) {
	if w == nil {
		return
	}

	fmt.Fprint(w, cmdutil.DroppedURLWarning(source, parsed)+cmdutil.PrefixNotice(source, parsed))
}

func (o *loginProductOptions) mintToken(cmd *cobra.Command) error {
	if o.token != "" {
		return fmt.Errorf("--user and --token cannot be used together")
	}

	if o.url == "" {
		return fmt.Errorf("--url is required with --user")
	}

	baseURL, org, _, err := cmdutil.ParseLoginURL(o.url)
	if err != nil {
		return err
	}

	if org == "" || cmd.Flags().Changed("org") {
		org = o.org
	}

	password, err := cmdutil.ResolvePassword(o.password, o.passwordStdin, fmt.Sprintf("Password for %s: ", o.user), o.factory.IOStreams.In, o.factory.IOStreams.Err)
	if err != nil {
		return err
	}

	token, err := amauth.MintPAT(cmd.Context(), baseURL, org, o.user, password, o.tokenName)
	if err != nil {
		return err
	}

	o.token = token

	return nil
}

func (o *loginProductOptions) save(setOrg, setEnv bool) error {
	if err := cmdutil.SetupConfig(o.factory); err != nil {
		return err
	}

	cfg := o.factory.Config

	if err := refuseExistingContextRO(o.factory, o.contextName); err != nil {
		return err
	}

	ctx := cfg.EnsureContext(o.contextName)

	// A context stores the org and env it uses (FB-08): the defaults too,
	// when it has none yet; an existing value is replaced only on request.
	if setOrg || ctx.Org == "" {
		ctx.Org = o.org
	}

	if setEnv || ctx.Env == "" {
		ctx.Env = o.envID
	}

	ctx.SetProductConfig(o.product, &config.ProductConfig{
		URL:   o.url,
		Token: o.token,
	})

	previous := cfg.Current
	current := !o.noUse && setCurrent(o.factory, o.contextName)

	if !current && o.noUse && previous == o.contextName {
		current = true // already current: --no-use leaves it so
	}

	if err := cfg.SaveTo(o.factory.ConfigPath); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	// A new token: forget the context's last 401 (F-C1).
	_ = authstate.Clear(o.factory.ConfigPath, o.contextName)

	printSaved(o.factory.IOStreams.Out, o.contextName, o.product, current)
	noteSwitch(o.factory.IOStreams.Err, previous, o.contextName, current)

	return nil
}

// noteSwitch tells on stderr that a login moved the shared current context
// away from another one (FB-07).
func noteSwitch(w io.Writer, previous, name string, current bool) {
	if !current || previous == "" || previous == name {
		return
	}

	fmt.Fprintf(w, "Note: the current context changed from '%s' to '%s'; every terminal using this config now targets '%s'. "+
		"Run 'gctl context use %s' to switch back, or log in with --no-use next time.\n", previous, name, name, previous)
}

// usage is a usage error: in gctl-ro it goes through the agent contract
// (exit 2); in gctl it keeps the house behaviour (exit 1).
func (o *loginProductOptions) usage(format string, args ...any) error {
	if o.factory.ReadOnly {
		msg, hint, _ := strings.Cut(fmt.Sprintf(format, args...), "\nHint: ")

		return clierr.Usage("%s", msg).WithHint(strings.Replace(hint, "'gctl login", "'gctl-ro login", 1))
	}

	return fmt.Errorf(format, args...)
}

// refuseExistingContextRO is the gctl-ro rule that login never overwrites an
// existing context: an agent could otherwise repoint a human's context at a
// host it controls (04 §2.3 P5). gctl is unchanged.
func refuseExistingContextRO(f *factory.Factory, name string) error {
	if !f.ReadOnly || f.Config == nil {
		return nil
	}

	if name == "" {
		return clierr.Usage("a new context name is required")
	}

	if _, exists := f.Config.Contexts[name]; !exists {
		return nil
	}

	return clierr.Usage("gctl-ro does not overwrite the existing context %q", name).
		WithHint("pass a new --context name, or change this context with gctl (not gctl-ro)")
}

// setCurrent makes name the current context. gctl-ro does so only when name
// is the only context in the config, so an agent's context never becomes the
// target of a human's next gctl command, even when the human works with
// --context and has no current context (review F6). It reports whether name
// is now current.
func setCurrent(f *factory.Factory, name string) bool {
	if f.ReadOnly && f.Config.Current != name {
		if _, only := f.Config.Contexts[name]; !only || len(f.Config.Contexts) != 1 {
			return false
		}
	}

	f.Config.Current = name

	return true
}

func printSaved(out io.Writer, name, product string, current bool) {
	if current {
		fmt.Fprintf(out, "Context '%s' saved and set as current (%s configured).\n", name, strings.ToUpper(product))

		return
	}

	fmt.Fprintf(out, "Context '%s' saved (%s configured). The current context is unchanged; use --context %s.\n", name, strings.ToUpper(product), name)
}

// readTokenFromStdin reads one line (the token) from stdin. When stdin is a
// terminal it is read without echo, so a typed or pasted token never shows
// on screen (review F8).
func readTokenFromStdin(in io.Reader) (string, error) {
	if in == nil {
		return "", errors.New("--token-stdin: no stdin")
	}

	var line string

	if fd, ok := terminalFD(in); ok {
		raw, err := readNoEcho(fd)
		if err != nil {
			return "", fmt.Errorf("--token-stdin: failed to read the terminal: %w", err)
		}

		line = string(raw)
	} else {
		read, err := bufio.NewReader(in).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", fmt.Errorf("--token-stdin: failed to read stdin: %w", err)
		}

		line = read
	}

	token := strings.TrimSpace(line)
	if token == "" {
		return "", errors.New("--token-stdin: empty token on stdin")
	}

	return token, nil
}

// runInteractiveLogin drives the interactive flow for a given product:
// context name (default = current) -> URL/curl -> token -> org -> env.
// Prompts show the existing context's org/env as defaults so Enter preserves them.
// When a curl is pasted, token/org/env are extracted and the remaining prompts skipped.
func runInteractiveLogin(f *factory.Factory, product string) error {
	if err := cmdutil.SetupConfig(f); err != nil {
		return err
	}

	p := newPrompter(f.IOStreams.In, f.IOStreams.Out)
	p.readOnly = f.ReadOnly
	cfg := f.Config

	contextName := p.promptContext(cfg)

	if err := refuseExistingContextRO(f, contextName); err != nil {
		return err
	}

	ctx := cfg.EnsureContext(contextName)

	baseURL, token, org, env, err := p.promptURLOrCurl(f.IOStreams.Err)
	if err != nil {
		return err
	}

	if token == "" {
		token, err = p.promptToken()
		if err != nil {
			return err
		}
	}

	if org == "" {
		org = p.promptOrg(defaultOr(ctx.Org, config.DefaultOrg))
	}

	if env == "" {
		env = p.promptEnv(defaultOr(ctx.Env, config.DefaultEnv))
	}

	ctx.Org = org
	ctx.Env = env
	ctx.SetProductConfig(product, &config.ProductConfig{URL: baseURL, Token: token})
	previous := cfg.Current
	current := setCurrent(f, contextName)

	if err := cfg.SaveTo(f.ConfigPath); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	printSaved(p.out, contextName, product, current)
	noteSwitch(f.IOStreams.Err, previous, contextName, current)

	return nil
}

func defaultOr(value, fallback string) string {
	if value != "" {
		return value
	}

	return fallback
}

// prompter wraps stdin in a single bufio.Reader so all prompts read through
// the same buffer. Multiple readers on the same underlying stream would cause
// the second reader to miss bytes already buffered by the first.
type prompter struct {
	in     io.Reader
	out    io.Writer
	reader *bufio.Reader
	// readOnly is gctl-ro: only a new context name is accepted.
	readOnly bool
}

func newPrompter(in io.Reader, out io.Writer) *prompter {
	return &prompter{in: in, out: out, reader: bufio.NewReader(in)}
}

// readLine reads one line from stdin, trimmed. Returns "" on blank input,
// EOF, or read error.
func (p *prompter) readLine() string {
	line, _ := p.reader.ReadString('\n')

	return strings.TrimSpace(line)
}

// promptURLOrCurl asks for either a bare URL or a full "curl ..." command.
// When a curl is detected, token / org / env are extracted from it; otherwise
// the returned token is empty and the caller falls back to promptToken.
//
// The path prefix in front of /management is kept; what is dropped is named
// on warn (stderr), with the URL that is stored.
func (p *prompter) promptURLOrCurl(warn io.Writer) (baseURL, token, org, env string, err error) {
	fmt.Fprint(p.out, "URL (or paste full curl command): ")

	input := p.readLine()

	rawURL, source := input, "URL"

	if strings.HasPrefix(input, "curl ") || strings.HasPrefix(input, "curl\t") {
		u, tok, perr := cmdutil.ParseCurl(input)
		if perr != nil {
			return "", "", "", "", perr
		}

		rawURL, token, source = u, tok, "curl URL"
	}

	parsed, perr := cmdutil.ParseLoginURLDetail(rawURL)
	if perr != nil {
		return "", "", "", "", perr
	}

	warnDropped(warn, source, parsed)

	return parsed.Base, token, parsed.Org, parsed.Env, nil
}

// promptToken reads the token. On a terminal it is read without echo, so the
// PAT never shows on screen or in a recorded session; otherwise (a pipe, a
// test) one line is read from the shared buffer.
func (p *prompter) promptToken() (string, error) {
	fmt.Fprint(p.out, "Token: ")

	var token string

	if fd, ok := terminalFD(p.in); ok && p.reader.Buffered() == 0 {
		raw, err := readNoEcho(fd)
		fmt.Fprintln(p.out)

		if err != nil {
			return "", fmt.Errorf("failed to read the token: %w", err)
		}

		token = strings.TrimSpace(string(raw))
	} else {
		token = p.readLine()
	}

	if token == "" {
		return "", fmt.Errorf("token is required")
	}

	return token, nil
}

// promptOrg asks for the organization ID, showing the given default. Enter
// returns the default (which is the existing context's value when reusing it,
// or DefaultOrg for a new context) so the prompt is honest about what applies.
func (p *prompter) promptOrg(defaultValue string) string {
	fmt.Fprintf(p.out, "Organization ID (%s): ", defaultValue)

	if s := p.readLine(); s != "" {
		return s
	}

	return defaultValue
}

// promptEnv asks for the environment ID, showing the given default. Enter
// returns the default (existing context's value when reusing, or DefaultEnv
// for a new context).
func (p *prompter) promptEnv(defaultValue string) string {
	fmt.Fprintf(p.out, "Environment ID (%s): ", defaultValue)

	if s := p.readLine(); s != "" {
		return s
	}

	return defaultValue
}

func (p *prompter) promptContext(cfg *config.Config) string {
	names := cfg.ContextNames()

	defaultName := cfg.Current
	if defaultName == "" {
		defaultName = "default"
	}

	if p.readOnly && len(names) > 0 {
		// gctl-ro never changes an existing context, so no existing name
		// is offered as the default (refuseExistingContextRO).
		fmt.Fprintln(p.out, "Existing contexts (gctl-ro cannot change them; type a new name):")

		for _, name := range names {
			fmt.Fprintf(p.out, "    %s\n", name)
		}

		fmt.Fprint(p.out, "New context name: ")

		return config.NormalizeContextName(p.readLine())
	}

	if len(names) > 0 {
		fmt.Fprintln(p.out, "Existing contexts (reuse a name to update, or type a new name to create):")

		for _, name := range names {
			marker := "  "
			if name == cfg.Current {
				marker = "* "
			}

			fmt.Fprintf(p.out, "  %s%s\n", marker, name)
		}
	}

	fmt.Fprintf(p.out, "Context name (%s): ", defaultName)

	if name := p.readLine(); name != "" {
		return config.NormalizeContextName(name)
	}

	return defaultName
}

// readNoEcho reads a line from a terminal without echoing it; tests swap it.
var readNoEcho = term.ReadPassword

// isTerminal reports whether fd is a terminal; tests swap it.
var isTerminal = term.IsTerminal

// terminalFD returns the file descriptor of in when in is a terminal.
func terminalFD(in io.Reader) (int, bool) {
	f, ok := in.(*os.File)
	if !ok {
		return 0, false
	}

	fd := int(f.Fd()) //nolint:gosec // a file descriptor fits in an int

	return fd, isTerminal(fd)
}

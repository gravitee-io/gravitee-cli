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

package context

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/spf13/cobra"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
)

type setOptions struct {
	factory *factory.Factory
	org     string
	envID   string
	apimURL string
	amURL   string
}

func newSetCmd(f *factory.Factory) *cobra.Command {
	opts := &setOptions{factory: f}

	cmd := &cobra.Command{
		Use:   "set <name>",
		Short: "Create or update shared fields of a context",
		Long: `Create or update shared fields (org, env) of a context, or the URL of one of its
products (--apim-url, --am-url), for example to add the path prefix of a
reverse-proxied control plane (https://gravitee.example.com/am). A URL is parsed like 'gctl
login' does: a /management... path, a console or UI path, a query and a fragment
are dropped with a warning. The stored token is kept only when the scheme, host
and port stay the same (a token is never sent to a new host): otherwise it is
removed and 'gctl login <product>' sets a new one. Use 'gctl login' to set
tokens.`,
		Example: `  gctl context set prod --org ACME --env production
  gctl context set dev --org DEV --env development
  gctl context set local --am-url http://localhost:8093/am`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return opts.run(cmd, args[0])
		},
	}

	cmd.Flags().StringVar(&opts.org, "org", "", "Organization ID")
	cmd.Flags().StringVar(&opts.envID, "env", "", "Environment ID")
	cmd.Flags().StringVar(&opts.apimURL, "apim-url", "", "APIM management URL of the context (keeps a path prefix)")
	cmd.Flags().StringVar(&opts.amURL, "am-url", "", "AM management URL of the context (keeps a path prefix)")

	return cmd
}

func (o *setOptions) run(cmd *cobra.Command, name string) error {
	name = config.NormalizeContextName(name)

	if err := cmdutil.SetupConfig(o.factory); err != nil {
		return err
	}

	cfg := o.factory.Config
	ctx := cfg.EnsureContext(name)

	if cmd.Flags().Changed("org") {
		ctx.Org = o.org
	}

	if cmd.Flags().Changed("env") {
		ctx.Env = o.envID
	}

	for _, p := range []struct {
		flag, product, value string
		target               **config.ProductConfig
	}{
		{"apim-url", "apim", o.apimURL, &ctx.APIM},
		{"am-url", "am", o.amURL, &ctx.AM},
	} {
		if !cmd.Flags().Changed(p.flag) {
			continue
		}

		if err := o.setURL(p.flag, p.product, p.value, p.target); err != nil {
			return err
		}
	}

	if err := cfg.SaveTo(o.factory.ConfigPath); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	fmt.Fprintf(o.factory.IOStreams.Out, "Context '%s' updated.\n", name)

	return nil
}

// setURL stores a product URL, parsed like login, and drops the stored
// token when the origin (scheme, host, port) changes.
func (o *setOptions) setURL(flag, product, raw string, target **config.ProductConfig) error {
	parsed, err := cmdutil.ParseLoginURLDetail(raw)
	if err != nil {
		return fmt.Errorf("--%s: %w", flag, err)
	}

	errOut := o.factory.IOStreams.Err
	fmt.Fprint(errOut, cmdutil.DroppedURLWarning("--"+flag, parsed)+cmdutil.PrefixNotice("--"+flag, parsed))

	if *target == nil {
		*target = &config.ProductConfig{}
	}

	pc := *target
	if pc.Token != "" && !sameOrigin(pc.URL, parsed.Base) {
		pc.Token = ""
		fmt.Fprintf(errOut, "The %s token of this context was removed: the new URL is on another host. "+
			"Run 'gctl login %s' to set a token for it.\n", strings.ToUpper(product), product)
	}

	pc.URL = parsed.Base

	return nil
}

func sameOrigin(a, b string) bool {
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)

	if errA != nil || errB != nil {
		return false
	}

	return strings.EqualFold(ua.Scheme, ub.Scheme) && strings.EqualFold(ua.Host, ub.Host)
}

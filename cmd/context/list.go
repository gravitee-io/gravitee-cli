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

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/authstate"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

func newListCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List all contexts",
		Example: `  gctl context list`,
		Args:    cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			return runList(f)
		},
	}

	cmdutil.AddOutputFlags(cmd, f)

	return cmd
}

func runList(f *factory.Factory) error {
	if err := cmdutil.SetupConfig(f); err != nil {
		return err
	}

	cfg := f.Config
	names := cfg.ContextNames()

	if len(names) == 0 {
		fmt.Fprintln(f.IOStreams.Out, "No contexts configured.")

		return nil
	}

	failed := authstate.Load(f.ConfigPath)

	items := make([]map[string]any, 0, len(names))
	for _, name := range names {
		ctx := cfg.Contexts[name]

		current := ""
		if name == cfg.Current {
			current = "*"
		}

		hasAPIM := "no"
		if ctx.APIM != nil {
			hasAPIM = "yes"
		}

		hasAM := "no"
		if ctx.AM != nil {
			hasAM = "yes"
		}

		items = append(items, map[string]any{
			"current": current,
			"name":    name,
			// The values commands use (FB-08): an unset org/env is DEFAULT.
			"org":  orDefault(ctx.Org, config.DefaultOrg),
			"env":  orDefault(ctx.Env, config.DefaultEnv),
			"apim": hasAPIM,
			"am":   hasAM,
			// "failed" when the last call of this context got HTTP 401 (F-C1).
			"auth": authOf(failed, name),
		})
	}

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	return p.PrintList(items, contextColumns())
}

func contextColumns() []printer.Column {
	return []printer.Column{
		{Name: "Current", Value: func(i any) string { return cmdutil.StringField(i, "current") }, Width: 1},
		{Name: "Name", Value: func(i any) string { return cmdutil.StringField(i, "name") }},
		{Name: "Org", Value: func(i any) string { return cmdutil.StringField(i, "org") }},
		{Name: "Env", Value: func(i any) string { return cmdutil.StringField(i, "env") }},
		{Name: "APIM", Value: func(i any) string { return cmdutil.StringField(i, "apim") }},
		{Name: "AM", Value: func(i any) string { return cmdutil.StringField(i, "am") }},
		{Name: "Auth", Value: func(i any) string { return cmdutil.StringField(i, "auth") }},
	}
}

// authOf is "failed (<product>, <time>)" when the last call of the context
// was refused with HTTP 401, else "".
func authOf(failed map[string]authstate.Failure, name string) string {
	fl, ok := failed[name]
	if !ok {
		return ""
	}

	return "failed (" + fl.Product + ", " + fl.At + ")"
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}

	return v
}

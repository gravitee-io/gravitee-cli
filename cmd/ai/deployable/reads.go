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

package deployable

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/printer"
)

func listOpts(p aicmd.PageOpts) gamma.ListOpts {
	return gamma.ListOpts{Page: p.Page, PerPage: p.PerPage, All: p.All}
}

func printPage(f *factory.Factory, p gamma.Page, cols []aicmd.Column) error {
	return aicmd.PrintList(f, aicmd.NewListEnvelope(p.Items, p.Page, p.PerPage, p.TotalCount, p.Truncated), cols)
}

// printPageBy is printPage where -o id prints idKey (metadata entries have
// no id: the key is what metadata set|delete take).
func printPageBy(f *factory.Factory, p gamma.Page, idKey string, cols []aicmd.Column) error {
	if aicmd.NewPrinter(f).Format() == printer.FormatID {
		items := make([]json.RawMessage, 0, len(p.Items))

		for _, raw := range p.Items {
			m, err := aiop.Decode(raw)
			if err != nil {
				return err
			}

			id, _ := json.Marshal(map[string]string{"id": aiop.Str(m, idKey)})
			items = append(items, id)
		}

		p.Items = items
	}

	return printPage(f, p, cols)
}

// printArrayField prints the array under field of a redacted object (or the
// whole body when field is "") as a list envelope.
func printArrayField(f *factory.Factory, data []byte, field string, cols []aicmd.Column) error {
	raw := data

	if field != "" {
		var env map[string]json.RawMessage
		if err := json.Unmarshal(data, &env); err != nil {
			return clierr.Invalid("failed to parse the server response")
		}

		raw = env[field]
		if raw == nil {
			raw = []byte("[]")
		}
	}

	items, err := aiop.RawArray(raw)
	if err != nil {
		return err
	}

	return aiop.PrintList(f, items, len(items), false, cols)
}

func newAuditCmd(f *factory.Factory) *cobra.Command {
	var (
		events   bool
		from, to string
		page     aicmd.PageOpts
	)

	cmd := &cobra.Command{
		Use:   "audit <apiId>",
		Short: "Show the audit log of an API",
		Long: "Show the audit log of an API (who changed what, newest first), optionally bounded with --from/--to " +
			"(RFC 3339 or epoch milliseconds). It works on any V4 API of the environment, not only the AI ones (MCP, " +
			"LLM and A2A proxies). Each entry's patch is redacted like a document. --events lists the event types.",
		Example: "  gctl ai deployable audit " + exampleAPI + "\n  gctl ai deployable audit " + exampleAPI + " --events",
		Args:    aicmd.ExactArgs("apiId"),
		RunE: func(_ *cobra.Command, args []string) error {
			if events {
				data, err := f.AI().DeployableAuditEvents(args[0])
				if err != nil {
					return err
				}

				return aiop.PrintObject(f, data)
			}

			if err := page.Validate(); err != nil {
				return err
			}

			lo, hi, err := bounds(from, to)
			if err != nil {
				return err
			}

			p, err := f.AI().DeployableAudit(args[0], listOpts(page), lo, hi)
			if err != nil {
				return err
			}

			return printPage(f, p, []aicmd.Column{
				aiop.Col("ID", "id"), aiop.Col("EVENT", "event"), aiop.Col("ACTOR", "actor.displayName"),
				aiop.Col("TARGET", "target.name"), aiop.Col("AT", "createdAt"),
			})
		},
	}

	cmd.Flags().BoolVar(&events, "events", false, "List the audit event types instead")
	cmd.Flags().StringVar(&from, "from", "", "Oldest entry: RFC 3339 or epoch milliseconds")
	cmd.Flags().StringVar(&to, "to", "", "Newest entry: RFC 3339 or epoch milliseconds")
	aicmd.AddPageFlags(cmd, &page)
	cmdmeta.UntrustedOutputFields(cmd, "actor.displayName", "target.name", "patch")

	return readLeaf(cmd)
}

// bounds parses optional --from/--to into epoch millis (0 = unbounded).
func bounds(from, to string) (int64, int64, error) {
	var out [2]int64

	for i, v := range []string{from, to} {
		if v == "" {
			continue
		}

		ms, ok := parseMillis(v)
		if !ok {
			return 0, 0, clierr.Usage("invalid --%s %q: use RFC 3339 or epoch milliseconds", []string{"from", "to"}[i], clierr.Sanitize(v))
		}

		out[i] = ms
	}

	if out[0] > 0 && out[1] > 0 && out[0] > out[1] {
		return 0, 0, clierr.Usage("--from must be before --to")
	}

	return out[0], out[1], nil
}

// parseMillis reads RFC 3339 or epoch milliseconds.
func parseMillis(v string) (int64, bool) {
	if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
		return t.UnixMilli(), true
	}

	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		return 0, false
	}

	return n, true
}

func newLineageCmd(f *factory.Factory) *cobra.Command {
	var w aicmd.Window

	cmd := &cobra.Command{
		Use:   "lineage <apiId>",
		Short: "Show the lineage of an AI API",
		Long: "Show who called an AI API in a window and what each caller reached through it (models, tools, prompts, " +
			"resources), as the gateway analytics recorded it. Default window: the last 24h.",
		Example: "  gctl ai deployable lineage " + exampleAPI + " --since 7d -o json",
		Args:    aicmd.ExactArgs("apiId"),
		RunE: func(_ *cobra.Command, args []string) error {
			from, to, err := w.Resolve(time.Now())
			if err != nil {
				return err
			}

			data, err := f.AI().DeployableLineage(args[0], from, to)
			if err != nil {
				return err
			}

			return aiop.PrintObject(f, data)
		},
	}

	aicmd.AddWindowFlags(cmd, &w)
	cmdmeta.UntrustedOutputFields(cmd, "nodes.label")

	return readLeaf(cmd)
}

func newRolesCmd(f *factory.Factory) *cobra.Command {
	return readLeaf(&cobra.Command{
		Use:     "roles",
		Short:   "List the member roles of AI APIs",
		Long:    "List the API roles a member can hold (for 'deployable member add --role').",
		Example: "  gctl ai deployable roles",
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			data, err := f.AI().DeployableRoles()
			if err != nil {
				return err
			}

			var roles []string
			if err := json.Unmarshal(data, &roles); err != nil {
				return clierr.Invalid("failed to parse the server response")
			}

			items := make([]json.RawMessage, 0, len(roles))
			for _, r := range roles {
				b, _ := json.Marshal(map[string]string{"id": r, "name": r})
				items = append(items, b)
			}

			return aiop.PrintList(f, items, len(items), false, []aicmd.Column{aiop.Col("ROLE", "name")})
		},
	})
}

func newGroupsCmd(f *factory.Factory) *cobra.Command {
	return readLeaf(&cobra.Command{
		Use:     "groups",
		Short:   "List the groups an AI API can belong to",
		Long:    "List the groups of the environment an AI API can be assigned to (for 'deployable group set').",
		Example: "  gctl ai deployable groups",
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			data, err := f.AI().DeployableGroups()
			if err != nil {
				return err
			}

			return printArrayField(f, data, "", []aicmd.Column{aiop.Col("ID", "id"), aiop.Col("NAME", "name")})
		},
	})
}

func newGroupMembersCmd(f *factory.Factory) *cobra.Command {
	var group string

	cmd := &cobra.Command{
		Use:     "members <apiId>",
		Short:   "List the members an AI API inherits from its groups",
		Long:    "List the members an AI API inherits from its groups, or the members of one group with --group.",
		Example: "  gctl ai deployable group members " + exampleAPI,
		Args:    aicmd.ExactArgs("apiId"),
		RunE: func(_ *cobra.Command, args []string) error {
			data, err := f.AI().DeployableGroupMembers(args[0], group)
			if err != nil {
				return err
			}

			if strings.HasPrefix(strings.TrimSpace(string(data)), "[") {
				// One entry per group (the table printed nothing without
				// columns).
				return printArrayField(f, data, "", []aicmd.Column{aiop.Col("GROUP ID", "groupId"), aiop.Col("GROUP", "groupName")})
			}

			return aiop.PrintObject(f, data)
		},
	}

	cmd.Flags().StringVar(&group, "group", "", "Only the members of this group")
	cmdmeta.UntrustedOutputFields(cmd, "displayName", "groupName")

	return readLeaf(cmd)
}

var memberColumns = []aicmd.Column{
	aiop.Col("ID", "id"), aiop.Col("NAME", "displayName"), aiop.Col("ROLE", "roleName"), aiop.Col("PRIMARY OWNER", "primaryOwner"),
}

func newMemberListCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "list <apiId>",
		Short:   "List the members of an AI API",
		Long:    "List the direct members of an AI API with their role.",
		Example: "  gctl ai deployable member list " + exampleAPI,
		Args:    aicmd.ExactArgs("apiId"),
		RunE: func(_ *cobra.Command, args []string) error {
			data, err := f.AI().DeployableMembers(args[0])
			if err != nil {
				return err
			}

			return printArrayField(f, data, "members", memberColumns)
		},
	}

	cmdmeta.UntrustedOutputFields(cmd, "displayName")

	return readLeaf(cmd)
}

var metadataColumns = []aicmd.Column{
	aiop.Col("KEY", "key"), aiop.Col("NAME", "name"), aiop.Col("FORMAT", "format"), aiop.Col("VALUE", "value"),
}

func newMetadataListCmd(f *factory.Factory) *cobra.Command {
	var page aicmd.PageOpts

	cmd := &cobra.Command{
		Use:     "list <apiId>",
		Short:   "List the metadata of an AI API",
		Long:    "List the metadata entries of an AI API, including the environment defaults it inherits.",
		Example: "  gctl ai deployable metadata list " + exampleAPI,
		Args:    aicmd.ExactArgs("apiId"),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := page.Validate(); err != nil {
				return err
			}

			p, err := f.AI().DeployableMetadata(args[0], listOpts(page))
			if err != nil {
				return err
			}

			return printPageBy(f, p, "key", metadataColumns)
		},
	}

	aicmd.AddPageFlags(cmd, &page)
	cmdmeta.UntrustedOutputFields(cmd, "name", "value")

	return readLeaf(cmd)
}

var alertColumns = []aicmd.Column{
	aiop.Col("ID", "id"), aiop.Col("NAME", "name"), aiop.Col("SEVERITY", "severity"), aiop.Col("ENABLED", "enabled"),
	aiop.Col("SOURCE", "source"), aiop.Col("TYPE", "type"),
}

func newAlertListCmd(f *factory.Factory) *cobra.Command {
	return readLeaf(&cobra.Command{
		Use:     "list <apiId>",
		Short:   "List the alerts of an AI API",
		Long:    "List the alerts defined on an AI API.",
		Example: "  gctl ai deployable alert list " + exampleAPI,
		Args:    aicmd.ExactArgs("apiId"),
		RunE: func(_ *cobra.Command, args []string) error {
			data, err := f.AI().DeployableAlerts(args[0])
			if err != nil {
				return alertErr(f, args[0], err)
			}

			return printArrayField(f, data, "", alertColumns)
		},
	})
}

func newAlertGetCmd(f *factory.Factory) *cobra.Command {
	return readLeaf(&cobra.Command{
		Use:     "get <apiId> <alertId>",
		Short:   "Show an alert of an AI API",
		Long:    "Show one alert of an AI API with its conditions, filters and notifications.",
		Example: "  gctl ai deployable alert get " + exampleAPI + " " + exampleAlert + " -o json",
		Args:    aicmd.ExactArgs("apiId", "alertId"),
		RunE: func(_ *cobra.Command, args []string) error {
			data, err := f.AI().DeployableAlert(args[0], args[1])
			if err != nil {
				return err
			}

			return aiop.PrintObject(f, data)
		},
	})
}

func newAlertEventsCmd(f *factory.Factory) *cobra.Command {
	var page aicmd.PageOpts

	cmd := &cobra.Command{
		Use:     "events <apiId> <alertId>",
		Short:   "List the events of an alert of an AI API",
		Long:    "List the times an alert of an AI API fired.",
		Example: "  gctl ai deployable alert events " + exampleAPI + " " + exampleAlert,
		Args:    aicmd.ExactArgs("apiId", "alertId"),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := page.Validate(); err != nil {
				return err
			}

			p, err := f.AI().DeployableAlertEvents(args[0], args[1], listOpts(page))
			if err != nil {
				return err
			}

			return printPage(f, p, []aicmd.Column{aiop.Col("AT", "createdAt"), aiop.Col("MESSAGE", "message")})
		},
	}

	aicmd.AddPageFlags(cmd, &page)

	return readLeaf(cmd)
}

func newAlertInfoCmd(f *factory.Factory) *cobra.Command {
	var (
		status, catalog, notifiers bool
		schema, values             string
	)

	cmd := &cobra.Command{
		Use:   "info <apiId>",
		Short: "Show the alert engine status, rule catalog, notifiers or values",
		Long: "Show one piece of alert reference data for an AI API: --status (licence and engine), --catalog (rules " +
			"and metrics), --notifiers [--schema <notifierId>], or --values plans|subscribers|tenants.",
		Example: "  gctl ai deployable alert info " + exampleAPI + " --status -o json",
		Args:    aicmd.ExactArgs("apiId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			info, arg, err := alertInfoChoice(cmd, status, catalog, notifiers, schema, values)
			if err != nil {
				return err
			}

			data, err := f.AI().DeployableAlertInfo(args[0], info, arg)
			if err != nil {
				return alertErr(f, args[0], err)
			}

			if strings.HasPrefix(strings.TrimSpace(string(data)), "[") {
				return printArrayField(f, data, "", []aicmd.Column{aiop.Col("ID", "id"), aiop.Col("VALUE", "value"), aiop.Col("NAME", "name")})
			}

			return aiop.PrintObject(f, data)
		},
	}

	cmd.Flags().BoolVar(&status, "status", false, "Alert engine status and licence")
	cmd.Flags().BoolVar(&catalog, "catalog", false, "Alert rule and metric catalog")
	cmd.Flags().BoolVar(&notifiers, "notifiers", false, "Available notifiers")
	cmd.Flags().StringVar(&schema, "schema", "", "With --notifiers: the configuration schema of this notifier")
	cmd.Flags().StringVar(&values, "values", "", "Values for alert filters: "+strings.Join(gamma.AlertValues, ", "))
	cmdmeta.FlagEnum(cmd, "values", gamma.AlertValues...)

	return readLeaf(cmd)
}

func alertInfoChoice(cmd *cobra.Command, status, catalog, notifiers bool, schema, values string) (string, string, error) {
	n := 0
	for _, b := range []bool{status, catalog, notifiers, values != ""} {
		if b {
			n++
		}
	}

	if n != 1 {
		return "", "", clierr.Usage("pass exactly one of --status, --catalog, --notifiers or --values")
	}

	switch {
	case cmd.Flags().Changed("schema") && !notifiers:
		return "", "", clierr.Usage("--schema needs --notifiers")
	case status:
		return "status", "", nil
	case catalog:
		return "catalog", "", nil
	case notifiers && schema != "":
		return "schema", schema, nil
	case notifiers:
		return "notifiers", "", nil
	}

	if err := aiop.OneOf("values", values, gamma.AlertValues...); err != nil {
		return "", "", err
	}

	return "values", values, nil
}

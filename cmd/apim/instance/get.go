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

package instance

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/redact"
)

func newGetCmd(f *factory.Factory) *cobra.Command {
	var systemProperties bool

	cmd := &cobra.Command{
		Use:   "get <eventId|gatewayId>",
		Short: "Get a gateway instance",
		Long: `Get a gateway instance by the id of its start event (the EVENT column of
'gctl apim instance list') or by its gateway id (the ID column).

The JVM system properties of the gateway are left out unless
--system-properties is given: they can carry configuration values. With it,
values that look secret (a password, secret, token or key property, a
credential in a connection URI) are masked with the redaction rules of the
'gctl ai' commands; other values are printed as the server sends them.`,
		Example: `  gctl apim instance get 070583ed-de41-4ec4-8583-edde41aec4ff
  gctl apim instance get 035b9cfc-586b-4c98-9b9c-fc586b3c98db -o json`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			return runGet(f, args[0], systemProperties)
		},
	}

	cmd.Flags().BoolVar(&systemProperties, "system-properties", false, "Include the JVM system properties of the gateway (secret-looking values masked)")

	return readLeaf(cmd)
}

func runGet(f *factory.Factory, id string, systemProperties bool) error {
	data, err := getInstance(f, id)
	if err != nil {
		return err
	}

	var m map[string]any
	if err = json.Unmarshal(data, &m); err != nil {
		return fmt.Errorf("failed to parse response: %w", err)
	}

	if systemProperties {
		// -D options can carry passwords (review SEC-WP15-03): mask them in
		// full gctl too, not only through the gctl-ro writer.
		if sp, ok := m["systemProperties"]; ok {
			m["systemProperties"] = redact.Value(sp)
		}
	} else {
		delete(m, "systemProperties")
	}

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if f.OutputFormat != printer.FormatTable {
		return p.PrintDetail(m)
	}

	printDetail(p, m)

	return nil
}

// getInstance GETs by event id; on a 404 it looks the id up as a gateway id
// in the instance list (stopped ones included) and GETs its event.
func getInstance(f *factory.Factory, id string) ([]byte, error) {
	data, err := f.APIM().GetInstance(id)
	if err == nil || clierr.Classify(err).Code != clierr.CodeNotFound {
		return data, err
	}

	all, lerr := apim.FetchAllPages(func(page int) (*apim.PaginatedResponse, error) {
		return f.APIM().ListInstances(apim.ListInstancesParams{IncludeStopped: true, Page: page, PerPage: 100})
	})
	if lerr != nil {
		return nil, lerr
	}

	for _, raw := range all {
		var item struct {
			ID    string `json:"id"`
			Event string `json:"event"`
		}

		if json.Unmarshal(raw, &item) == nil && item.ID == id && item.Event != "" {
			return f.APIM().GetInstance(item.Event)
		}
	}

	return nil, clierr.NotFound("gateway instance %q not found", id).
		WithHint("list the instances with 'gctl apim instance list --include-stopped'")
}

func printDetail(p *printer.Printer, m map[string]any) {
	rows := []struct{ label, value string }{
		{"ID", cmdutil.StringField(m, "id")},
		{"Event", cmdutil.StringField(m, "event")},
		{"Hostname", cmdutil.StringField(m, "hostname")},
		{"Address", address(m)},
		{"State", cmdutil.StringField(m, "state")},
		{"Version", cmdutil.StringField(m, "version")},
		{"Tags", listField(m, "tags")},
		{"Tenant", cmdutil.StringField(m, "tenant")},
		{"Environments", listField(m, "environments")},
		{"Cluster", cmdutil.StringField(m, "clusterId")},
		{"Started", cmdutil.TimestampField(m, "started_at")},
		{"Last Heartbeat", cmdutil.TimestampField(m, "last_heartbeat_at")},
		{"Stopped", cmdutil.TimestampField(m, "stopped_at")},
	}

	for _, r := range rows {
		if r.value != "" {
			p.PrintMessage("%-16s%s", r.label+":", r.value)
		}
	}

	if plugins, ok := m["plugins"].([]any); ok {
		p.PrintMessage("%-16s%d (use -o json to list them)", "Plugins:", len(plugins))
	}
}

func address(m map[string]any) string {
	ip, port := cmdutil.StringField(m, "ip"), cmdutil.StringField(m, "port")
	if ip == "" || port == "" {
		return ip
	}

	return ip + ":" + port
}

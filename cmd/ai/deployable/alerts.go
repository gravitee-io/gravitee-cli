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
	"net/http"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

var alertKeys = []string{
	"name", "description", "severity", "enabled", "source", "type", "conditions", "filters", "dampening",
	"notifications", "notificationPeriods",
}

func readAlert(cmd *cobra.Command, file string) (map[string]any, error) {
	if err := aiop.RequireFlag("file", file); err != nil {
		return nil, err
	}

	body, err := aiop.ReadObject(file, cmd.InOrStdin())
	if err != nil {
		return nil, err
	}

	for k := range body {
		if !contains(alertKeys, k) {
			return nil, clierr.Usage("field %q is not accepted (allowed: %s)", clierr.Sanitize(k), strings.Join(alertKeys, ", "))
		}
	}

	for _, k := range []string{"name", "severity", "source", "type"} {
		if s, _ := body[k].(string); s == "" {
			return nil, clierr.Usage("the alert needs %s", k)
		}
	}

	severity := strings.ToUpper(aiop.Str(body, "severity"))
	if err := aiop.OneOf("severity", severity, "INFO", "WARNING", "CRITICAL"); err != nil {
		return nil, err
	}

	// Sent in the server's spelling, so the read-back can compare it.
	body["severity"] = severity

	if body["conditions"] == nil {
		return nil, clierr.Usage("the alert needs conditions (see 'gctl ai deployable alert info <apiId> --catalog')")
	}

	if aiop.HasMask(body) {
		return nil, aiop.MaskRefusal("the alert")
	}

	return body, nil
}

// requireAlertEngine exits 8 when the alert engine is not licensed.
func requireAlertEngine(f *factory.Factory, id string) error {
	st, err := read(f.AI().DeployableAlertInfo(id, "status", ""))
	if err != nil {
		return alertErr(f, id, err)
	}

	if aiop.Str(st.m, "alertEngineLicensed") != "true" {
		return clierr.Unsupported("the alert engine is not licensed on this installation").
			WithHint("check with 'gctl ai deployable alert info " + id + " --status'")
	}

	return nil
}

func alerts(f *factory.Factory, id string) ([]map[string]any, []byte, error) {
	data, err := f.AI().DeployableAlerts(id)
	if err != nil {
		return nil, nil, alertErr(f, id, err)
	}

	list, err := aiop.DecodeArray(data)

	return list, data, err
}

func newAlertCreateCmd(f *factory.Factory) *cobra.Command {
	var (
		file    string
		confirm aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "create <apiId>",
		Short: "Create an alert on an AI API",
		Long: "Create an alert from a JSON document ({name, severity, enabled, source, type, conditions, filters, " +
			"dampening, notifications}); rule sources and types come from 'gctl ai deployable alert info <apiId> " +
			"--catalog'. Needs a licensed alert engine (else exit 8); alerts exist on MCP proxies only (an LLM or " +
			"A2A proxy exits 8). An alert with the same name: nothing is sent. Every field sent is read back; a " +
			"notifier configuration (a JSON string) is compared as a document, so key order and spacing do not count.",
		Example: "  gctl ai deployable alert create " + exampleAPI + " -f alert.json",
		Args:    aicmd.ExactArgs("apiId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			body, err := readAlert(cmd, file)
			if err != nil {
				return err
			}

			return runAlertCreate(f, cmd, args[0], body, confirm)
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "JSON alert (required); - reads stdin")

	return writeLeaf(cmd, &confirm, cmdmeta.TierWrite, cmdmeta.TierWrite, true)
}

func runAlertCreate(f *factory.Factory, cmd *cobra.Command, id string, body map[string]any, confirm aicmd.ConfirmOpts) error {
	if err := requireAlertEngine(f, id); err != nil {
		return err
	}

	list, raw, err := alerts(f, id)
	if err != nil {
		return err
	}

	name := aiop.Str(body, "name")
	w := &aiop.Write{F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierWrite}

	if cur := findBy(list, "name", name); cur != nil {
		w.Unchanged = aicmd.Action{ID: aiop.Str(cur, "id"), Status: "exists", Fields: map[string]any{"name": name}}

		return w.Run(nil)
	}

	w.Items = []aicmd.PlanItem{{
		Action: "create", Method: http.MethodPost, Path: dpath(id, "alerts"), Kind: "Alert", Description: name,
		BeforeDigest: aicmd.BeforeDigest(raw), BodyDigest: aicmd.BodyDigest(body),
	}}

	return w.Run(func() (aicmd.Action, error) {
		created, err := read(f.AI().CreateDeployableAlert(id, body))
		if err != nil {
			return aicmd.Action{}, err
		}

		aid := aiop.Str(created.m, "id")

		got, err := read(f.AI().DeployableAlert(id, aid))
		if err != nil {
			return aicmd.Action{}, err
		}

		// Every field sent is read back, not only the name. Notifier
		// configurations are JSON strings the server (and the redaction)
		// re-serialises: they are compared as documents.
		if dropped, changed := aiop.SubsetDiff(embeddedDocs(body), embeddedDocs(got.m)); len(dropped)+len(changed) > 0 {
			return aicmd.Action{}, aiop.CreatedDiffers(aiop.ReadbackDiff("alert "+aid, dropped, changed,
				"compare with 'gctl ai deployable alert get "+id+" "+aid+" -o json'"), "alert", aid)
		}

		return aicmd.Action{ID: aid, Status: "created", Fields: alertFields(got.m)}, nil
	})
}

// alertErr maps the 404 of an API-level alert route (list, info, the
// create's engine check) on an LLM or A2A proxy to exit 8:
// AIM serves alerts on MCP proxies only and answers the others with "MCP
// proxy [...] not found", which reads as a missing API.
func alertErr(f *factory.Factory, id string, err error) error {
	if !isNotFound(err) {
		return err
	}

	t, terr := f.AI().ResolveProxyType(id)
	if terr != nil || t == gamma.MCPProxy {
		return err
	}

	return clierr.Unsupported("alerts are served on MCP proxies only; %q is an %s", clierr.Sanitize(id), t.APIType()).
		WithHint("an LLM or A2A proxy has no alert routes on this installation")
}

func isNotFound(err error) bool {
	return err != nil && clierr.Classify(err).Code == clierr.CodeNotFound
}

// embeddedDocs returns a copy of v with every string that holds a JSON
// object or array decoded, so two notifier configurations that differ only
// in key order or spacing compare equal.
func embeddedDocs(v any) any {
	switch n := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(n))
		for k, c := range n {
			out[k] = embeddedDocs(c)
		}

		return out
	case []any:
		out := make([]any, len(n))
		for i, c := range n {
			out[i] = embeddedDocs(c)
		}

		return out
	case string:
		t := strings.TrimSpace(n)
		if !strings.HasPrefix(t, "{") && !strings.HasPrefix(t, "[") {
			return n
		}

		var inner any
		if json.Unmarshal([]byte(t), &inner) == nil {
			return embeddedDocs(inner)
		}
	}

	return v
}

func alertFields(m map[string]any) map[string]any {
	return map[string]any{"name": aiop.Str(m, "name"), "severity": aiop.Str(m, "severity"), "type": aiop.Str(m, "type")}
}

func newAlertUpdateCmd(f *factory.Factory) *cobra.Command {
	var (
		file    string
		confirm aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:     "update <apiId> <alertId>",
		Short:   "Replace an alert of an AI API",
		Long:    "Replace an alert of an AI API with a JSON document (the create shape). The same content: nothing is sent.",
		Example: "  gctl ai deployable alert update " + exampleAPI + " " + exampleAlert + " -f alert.json",
		Args:    aicmd.ExactArgs("apiId", "alertId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			body, err := readAlert(cmd, file)
			if err != nil {
				return err
			}

			id, aid := args[0], args[1]

			cur, err := read(f.AI().DeployableAlert(id, aid))
			if err != nil {
				return err
			}

			w := &aiop.Write{
				F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierWrite,
				Unchanged: aicmd.Action{ID: aid, Status: "unchanged", Fields: alertFields(cur.m)},
			}

			if aiop.Subset(embeddedDocs(body), embeddedDocs(cur.m)) {
				return w.Run(nil)
			}

			w.Items = []aicmd.PlanItem{{
				Action: "update", Method: http.MethodPut, Path: dpath(id, "alerts", aid), Kind: "Alert", ID: aid,
				BeforeDigest: aicmd.BeforeDigest(cur.raw), BodyDigest: aicmd.BodyDigest(body),
			}}

			return w.Run(func() (aicmd.Action, error) {
				if _, err := f.AI().UpdateDeployableAlert(id, aid, body); err != nil {
					return aicmd.Action{}, err
				}

				after, err := read(f.AI().DeployableAlert(id, aid))
				if err != nil {
					return aicmd.Action{}, err
				}

				if dropped, changed := aiop.SubsetDiff(embeddedDocs(body), embeddedDocs(after.m)); len(dropped)+len(changed) > 0 {
					return aicmd.Action{}, aiop.ReadbackDiff("alert "+aid, dropped, changed,
						"compare with 'gctl ai deployable alert get "+id+" "+aid+" -o json'")
				}

				return aicmd.Action{ID: aid, Status: "updated", Fields: alertFields(after.m)}, nil
			})
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "JSON alert (required); - reads stdin")

	return writeLeaf(cmd, &confirm, cmdmeta.TierWrite, cmdmeta.TierWrite, true)
}

func newAlertDeleteCmd(f *factory.Factory) *cobra.Command {
	var confirm aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:     "delete <apiId> <alertId>",
		Short:   "Delete an alert of an AI API",
		Long:    "Delete an alert of an AI API. It cannot be undone.",
		Example: "  gctl ai deployable alert delete " + exampleAPI + " " + exampleAlert + " --dry-run -o json",
		Args:    aicmd.ExactArgs("apiId", "alertId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, aid := args[0], args[1]

			cur, err := read(f.AI().DeployableAlert(id, aid))
			if err != nil {
				return err
			}

			w := &aiop.Write{F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierDangerous}
			w.Items = []aicmd.PlanItem{{
				Action: "delete", Method: http.MethodDelete, Path: dpath(id, "alerts", aid), Kind: "Alert", ID: aid,
				Description: aiop.Str(cur.m, "name"), BeforeDigest: aicmd.BeforeDigest(cur.raw),
			}}

			return w.Run(func() (aicmd.Action, error) {
				if err := f.AI().DeleteDeployableAlert(id, aid); err != nil {
					return aicmd.Action{}, err
				}

				if _, err := f.AI().DeployableAlert(id, aid); err == nil {
					return aicmd.Action{}, aiop.Mismatch("alert "+aid, "deleted", "still present")
				} else if clierr.Classify(err).Code != clierr.CodeNotFound {
					return aicmd.Action{}, err
				}

				return aicmd.Action{ID: aid, Status: "deleted", Fields: map[string]any{"apiId": id}}, nil
			})
		},
	}

	return writeLeaf(cmd, &confirm, cmdmeta.TierDangerous, cmdmeta.TierDangerous, false)
}

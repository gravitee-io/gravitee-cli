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
	"fmt"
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

var metadataFormats = []string{"STRING", "NUMERIC", "BOOLEAN", "DATE", "MAIL", "URL"}

func allMetadata(f *factory.Factory, id string) ([]map[string]any, []byte, error) {
	p, err := f.AI().DeployableMetadata(id, gamma.ListOpts{All: true})
	if err != nil {
		return nil, nil, err
	}

	out := make([]map[string]any, 0, len(p.Items))
	raw := []byte("[")

	for i, it := range p.Items {
		m, err := aiop.Decode(it)
		if err != nil {
			return nil, nil, err
		}

		out = append(out, m)

		if i > 0 {
			raw = append(raw, ',')
		}

		raw = append(raw, it...)
	}

	return out, append(raw, ']'), nil
}

func findMetadata(list []map[string]any, key string) map[string]any {
	for _, m := range list {
		if aiop.Str(m, "key") == key || aiop.Str(m, "name") == key {
			return m
		}
	}

	return nil
}

func newMetadataSetCmd(f *factory.Factory) *cobra.Command {
	var (
		value, format string
		confirm       aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "set <apiId> <key>",
		Short: "Create or update a metadata entry of an AI API",
		Long: "Set a metadata entry of an AI API: created when the key is new, updated otherwise. Already that value " +
			"and format: nothing is sent.",
		Example: "  gctl ai deployable metadata set " + exampleAPI + " team --value platform",
		Args:    aicmd.ExactArgs("apiId", "key"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkIDs([]string{"apiId", "key"}, args); err != nil {
				return err
			}

			format = strings.ToUpper(format)
			if err := aiop.OneOf("format", format, metadataFormats...); err != nil {
				return err
			}

			if err := aiop.RequireFlag("value", value); err != nil {
				return err
			}

			return runMetadataSet(f, cmd, args[0], args[1], value, format, confirm)
		},
	}

	cmd.Flags().StringVar(&value, "value", "", "Value (required)")
	cmd.Flags().StringVar(&format, "format", "STRING", "Format: "+strings.Join(metadataFormats, ", "))
	cmdmeta.FlagEnum(cmd, "format", metadataFormats...)

	return writeLeaf(cmd, &confirm, cmdmeta.TierWrite, cmdmeta.TierWrite, true)
}

func runMetadataSet(f *factory.Factory, cmd *cobra.Command, id, key, value, format string, confirm aicmd.ConfirmOpts) error {
	list, raw, err := allMetadata(f, id)
	if err != nil {
		return err
	}

	cur := findMetadata(list, key)
	body := map[string]string{"name": key, "format": format, "value": value}
	fields := map[string]any{"apiId": id, "format": format, "value": value}

	w := &aiop.Write{
		F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierWrite,
		Unchanged: aicmd.Action{ID: key, Status: "unchanged", Fields: fields},
	}

	if cur != nil && aiop.Str(cur, "value") == value && aiop.Str(cur, "format") == format {
		return w.Run(nil)
	}

	item := aicmd.PlanItem{
		Action: "create", Method: http.MethodPost, Path: dpath(id, "metadata"), Kind: "Metadata", ID: key,
		BeforeDigest: aicmd.BeforeDigest(raw), BodyDigest: aicmd.BodyDigest(body),
	}

	realKey := key
	if cur != nil {
		realKey = aiop.Str(cur, "key")
		item.Action, item.Method, item.Path = "update", http.MethodPut, dpath(id, "metadata", realKey)
	}

	w.Items = []aicmd.PlanItem{item}

	return w.Run(func() (aicmd.Action, error) {
		var werr error
		if cur == nil {
			_, werr = f.AI().CreateDeployableMetadata(id, body)
		} else {
			_, werr = f.AI().UpdateDeployableMetadata(id, realKey, body)
		}

		if werr != nil {
			return aicmd.Action{}, werr
		}

		after, _, err := allMetadata(f, id)
		if err != nil {
			return aicmd.Action{}, err
		}

		m := findMetadata(after, key)
		if m == nil || aiop.Str(m, "value") != value {
			return aicmd.Action{}, aiop.Mismatch("metadata "+key, value, aiop.Str(m, "value"))
		}

		return aicmd.Action{ID: aiop.Str(m, "key"), Status: map[bool]string{true: "created", false: "updated"}[cur == nil], Fields: fields}, nil
	})
}

func newMetadataDeleteCmd(f *factory.Factory) *cobra.Command {
	var confirm aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "delete <apiId> <key>",
		Short: "Delete a metadata entry of an AI API",
		Long: "Delete a metadata entry of an AI API. Already absent: exit 5. A key defined for the whole environment " +
			"(listed with a defaultValue) is not removed from the environment: only the API's own value goes, and the " +
			"key stays listed with the environment default.",
		Example: "  gctl ai deployable metadata delete " + exampleAPI + " team --dry-run -o json",
		Args:    aicmd.ExactArgs("apiId", "key"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkIDs([]string{"apiId", "key"}, args); err != nil {
				return err
			}

			id, key := args[0], args[1]

			list, raw, err := allMetadata(f, id)
			if err != nil {
				return err
			}

			cur := findMetadata(list, key)
			if cur == nil {
				return clierr.NotFound("metadata %q not found on API %q", clierr.Sanitize(key), clierr.Sanitize(id))
			}

			realKey := aiop.Str(cur, "key")
			envDefault := aiop.Str(cur, "defaultValue") != ""
			w := &aiop.Write{F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierDangerous}
			w.Items = []aicmd.PlanItem{{
				Action: "delete", Method: http.MethodDelete, Path: dpath(id, "metadata", realKey), Kind: "Metadata",
				ID: realKey, BeforeDigest: aicmd.BeforeDigest(raw),
			}}

			if envDefault {
				w.Notes = []string{"'" + clierr.Sanitize(realKey) + "' is an environment metadata key (it has a defaultValue): " +
					"this removes only the API's own value, the key stays listed with the environment default"}
			}

			return w.Run(func() (aicmd.Action, error) {
				if err := f.AI().DeleteDeployableMetadata(id, realKey); err != nil {
					return aicmd.Action{}, err
				}

				after, _, err := allMetadata(f, id)
				if err != nil {
					return aicmd.Action{}, err
				}

				if m := findMetadata(after, realKey); m != nil && aiop.Str(m, "defaultValue") == "" {
					return aicmd.Action{}, aiop.Mismatch("metadata "+realKey, "deleted", "still present")
				}

				return aicmd.Action{ID: realKey, Status: "deleted", Fields: map[string]any{"apiId": id, "environmentDefault": envDefault}}, nil
			})
		},
	}

	return writeLeaf(cmd, &confirm, cmdmeta.TierDangerous, cmdmeta.TierDangerous, false)
}

// notifications reads the generic notifications of an API.
func notifications(f *factory.Factory, id string) ([]map[string]any, []byte, error) {
	list, o, err := notificationSection(f, id)
	if err != nil {
		return nil, nil, err
	}

	return list, o.raw, nil
}

// notificationSection reads the notifications section: the generic
// notifications and the whole section (notifiers, hooks).
func notificationSection(f *factory.Factory, id string) ([]map[string]any, *object, error) {
	o, err := read(f.AI().DeployableSection(id, "notifications", ""))
	if err != nil {
		return nil, nil, err
	}

	var out []map[string]any

	for _, it := range asList(o.m["generic"]) {
		if m, ok := it.(map[string]any); ok {
			out = append(out, m)
		}
	}

	return out, o, nil
}

// sectionIDs lists the ids of the objects under key of a section.
func sectionIDs(sec map[string]any, key string) []string {
	var out []string

	for _, it := range asList(sec[key]) {
		if m, ok := it.(map[string]any); ok && aiop.Str(m, "id") != "" {
			out = append(out, aiop.Str(m, "id"))
		}
	}

	return out
}

// checkNotificationRefs refuses a notifier or hook the API does not offer
// (exit 2, after the section read only). The server stores any string
// (spikes.md WP11 r1s2: unknown notifier and unknown hook → 200), and such
// a notification never fires. A section that lists no notifiers or no
// hooks is not checked for that key.
func checkNotificationRefs(sec map[string]any, body map[string]any) error {
	hint := "list them with 'gctl ai deployable get <apiId> --section notifications'"

	if ids := sectionIDs(sec, "notifiers"); len(ids) > 0 {
		if n, _ := body["notifier"].(string); !contains(ids, n) {
			// The offered ids are server data: they stay out of the
			// gctl-authored message (SEC-03); the hint names the read.
			return clierr.Usage("notifier %q is not offered by this API", clierr.Sanitize(n)).WithHint(hint)
		}
	}

	ids := sectionIDs(sec, "hooks")
	if len(ids) == 0 {
		return nil
	}

	for _, h := range asList(body["hooks"]) {
		if s, ok := h.(string); !ok || !contains(ids, s) {
			return clierr.Usage("hook %q is not offered by this API", clierr.Sanitize(fmt.Sprint(h))).WithHint(hint)
		}
	}

	return nil
}

func asList(v any) []any {
	l, _ := v.([]any)

	return l
}

func findBy(list []map[string]any, key, value string) map[string]any {
	for _, m := range list {
		if aiop.Str(m, key) == value {
			return m
		}
	}

	return nil
}

var notificationKeys = []string{"name", "notifier", "config", "hooks", "groups", "useSystemProxy"}

func readNotification(cmd *cobra.Command, file string) (map[string]any, error) {
	if err := aiop.RequireFlag("file", file); err != nil {
		return nil, err
	}

	body, err := aiop.ReadObject(file, cmd.InOrStdin())
	if err != nil {
		return nil, err
	}

	for k := range body {
		if !contains(notificationKeys, k) {
			return nil, clierr.Usage("field %q is not accepted (allowed: %s)", clierr.Sanitize(k), strings.Join(notificationKeys, ", "))
		}
	}

	for _, k := range []string{"name", "notifier"} {
		if s, _ := body[k].(string); s == "" {
			return nil, clierr.Usage("the notification needs %s", k)
		}
	}

	for _, k := range []string{"hooks", "groups"} {
		if body[k] == nil {
			body[k] = []any{}
		}
	}

	if aiop.HasMask(body) {
		return nil, aiop.MaskRefusal("the notification")
	}

	return body, nil
}

func newNotificationAddCmd(f *factory.Factory) *cobra.Command {
	var (
		file    string
		confirm aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "add <apiId>",
		Short: "Add a notification to an AI API",
		Long: "Add a generic notification ({name, notifier, config, hooks, groups}) to an AI API. Notifier ids and " +
			"hooks come from 'gctl ai deployable get <apiId> --section notifications'; one the API does not offer is " +
			"refused before any write (the server would store it, and it would never fire). A notification with the " +
			"same name already exists: nothing is sent.",
		Example: "  gctl ai deployable notification add " + exampleAPI + " -f notification.json",
		Args:    aicmd.ExactArgs("apiId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			body, err := readNotification(cmd, file)
			if err != nil {
				return err
			}

			return runNotificationAdd(f, cmd, args[0], body, confirm)
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "JSON notification (required); - reads stdin")

	return writeLeaf(cmd, &confirm, cmdmeta.TierWrite, cmdmeta.TierWrite, true)
}

func runNotificationAdd(f *factory.Factory, cmd *cobra.Command, id string, body map[string]any, confirm aicmd.ConfirmOpts) error {
	list, sec, err := notificationSection(f, id)
	if err != nil {
		return err
	}

	raw := sec.raw

	name, _ := body["name"].(string)
	w := &aiop.Write{F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierWrite}

	if cur := findBy(list, "name", name); cur != nil {
		w.Unchanged = aicmd.Action{ID: aiop.Str(cur, "id"), Status: "exists", Fields: map[string]any{"name": name}}

		return w.Run(nil)
	}

	if err := checkNotificationRefs(sec.m, body); err != nil {
		return err
	}

	w.Items = []aicmd.PlanItem{{
		Action: "add", Method: http.MethodPost, Path: dpath(id, "notifications", "generic"), Kind: "Notification",
		Description: name, BeforeDigest: aicmd.BeforeDigest(raw), BodyDigest: aicmd.BodyDigest(body),
	}}

	return w.Run(func() (aicmd.Action, error) {
		created, err := read(f.AI().AddDeployableNotification(id, body))
		if err != nil {
			return aicmd.Action{}, err
		}

		after, _, err := notifications(f, id)
		if err != nil {
			return aicmd.Action{}, err
		}

		nid := aiop.Str(created.m, "id")
		if findBy(after, "id", nid) == nil {
			return aicmd.Action{}, aiop.Mismatch("notification "+nid, "listed", "absent")
		}

		return aicmd.Action{ID: nid, Status: "added", Fields: map[string]any{"name": name, "apiId": id}}, nil
	})
}

func newNotificationUpdateCmd(f *factory.Factory) *cobra.Command {
	var (
		file    string
		confirm aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "update <apiId> <notificationId>",
		Short: "Replace a notification of an AI API",
		Long: "Replace a generic notification of an AI API with a JSON document. A notifier or hook the API does not " +
			"offer is refused before any write. The same content: nothing is sent.",
		Example: "  gctl ai deployable notification update " + exampleAPI + " 7639fe41-24e0-519e-a6a0-f1e4b332b706 -f notification.json",
		Args:    aicmd.ExactArgs("apiId", "notificationId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkIDs([]string{"apiId", "notificationId"}, args); err != nil {
				return err
			}

			body, err := readNotification(cmd, file)
			if err != nil {
				return err
			}

			return runNotificationUpdate(f, cmd, args[0], args[1], body, confirm)
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "JSON notification (required); - reads stdin")

	return writeLeaf(cmd, &confirm, cmdmeta.TierWrite, cmdmeta.TierWrite, true)
}

func runNotificationUpdate(f *factory.Factory, cmd *cobra.Command, id, nid string, body map[string]any, confirm aicmd.ConfirmOpts) error {
	list, sec, err := notificationSection(f, id)
	if err != nil {
		return err
	}

	raw := sec.raw

	cur := findBy(list, "id", nid)
	if cur == nil {
		return clierr.NotFound("notification %q not found on API %q", clierr.Sanitize(nid), clierr.Sanitize(id))
	}

	if err := checkNotificationRefs(sec.m, body); err != nil {
		return err
	}

	w := &aiop.Write{
		F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierWrite,
		Unchanged: aicmd.Action{ID: nid, Status: "unchanged", Fields: map[string]any{"name": aiop.Str(cur, "name")}},
	}

	if aiop.Subset(body, cur) {
		return w.Run(nil)
	}

	w.Items = []aicmd.PlanItem{{
		Action: "update", Method: http.MethodPut, Path: dpath(id, "notifications", "generic", nid), Kind: "Notification",
		ID: nid, BeforeDigest: aicmd.BeforeDigest(raw), BodyDigest: aicmd.BodyDigest(body),
	}}

	return w.Run(func() (aicmd.Action, error) {
		if _, err := f.AI().UpdateDeployableNotification(id, nid, body); err != nil {
			return aicmd.Action{}, err
		}

		after, _, err := notifications(f, id)
		if err != nil {
			return aicmd.Action{}, err
		}

		if m := findBy(after, "id", nid); m == nil || !aiop.Subset(body, m) {
			return aicmd.Action{}, aiop.Mismatch("notification "+nid, "updated", "different")
		}

		return aicmd.Action{ID: nid, Status: "updated", Fields: map[string]any{"name": body["name"], "apiId": id}}, nil
	})
}

func newNotificationRemoveCmd(f *factory.Factory) *cobra.Command {
	var confirm aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:     "remove <apiId> <notificationId>",
		Short:   "Remove a notification of an AI API",
		Long:    "Remove a generic notification of an AI API. Already absent: exit 5.",
		Example: "  gctl ai deployable notification remove " + exampleAPI + " 7639fe41-24e0-519e-a6a0-f1e4b332b706 --dry-run -o json",
		Args:    aicmd.ExactArgs("apiId", "notificationId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkIDs([]string{"apiId", "notificationId"}, args); err != nil {
				return err
			}

			id, nid := args[0], args[1]

			list, raw, err := notifications(f, id)
			if err != nil {
				return err
			}

			cur := findBy(list, "id", nid)
			if cur == nil {
				return clierr.NotFound("notification %q not found on API %q", clierr.Sanitize(nid), clierr.Sanitize(id))
			}

			w := &aiop.Write{F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierDangerous}
			w.Items = []aicmd.PlanItem{{
				Action: "remove", Method: http.MethodDelete, Path: dpath(id, "notifications", "generic", nid),
				Kind: "Notification", ID: nid, Description: aiop.Str(cur, "name"), BeforeDigest: aicmd.BeforeDigest(raw),
			}}

			return w.Run(func() (aicmd.Action, error) {
				if err := f.AI().RemoveDeployableNotification(id, nid); err != nil {
					return aicmd.Action{}, err
				}

				after, _, err := notifications(f, id)
				if err != nil {
					return aicmd.Action{}, err
				}

				if findBy(after, "id", nid) != nil {
					return aicmd.Action{}, aiop.Mismatch("notification "+nid, "removed", "still present")
				}

				return aicmd.Action{ID: nid, Status: "removed", Fields: map[string]any{"apiId": id}}, nil
			})
		},
	}

	return writeLeaf(cmd, &confirm, cmdmeta.TierDangerous, cmdmeta.TierDangerous, false)
}

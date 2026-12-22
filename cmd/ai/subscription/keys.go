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

package subscription

import (
	"fmt"
	"net/http"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

const exampleKey = "83d5c945-20cc-417f-95c9-4520cca17f3c"

// apiKeys is the masked v2 key list of a subscription.
type apiKeys struct {
	items []map[string]any
	raw   []byte
}

func loadKeys(f *factory.Factory, apiID, subID string) (*apiKeys, error) {
	data, err := f.AI().SubscriptionAPIKeys(apiID, subID)
	if err != nil {
		return nil, err
	}

	m, err := aiop.Decode(data)
	if err != nil {
		return nil, err
	}

	out := &apiKeys{raw: data}

	list, _ := m["data"].([]any)
	for _, it := range list {
		if o, ok := it.(map[string]any); ok {
			out.items = append(out.items, o)
		}
	}

	return out, nil
}

func (k *apiKeys) find(id string) map[string]any {
	for _, it := range k.items {
		if aiop.Str(it, "id") == id {
			return it
		}
	}

	return nil
}

func keyFields(apiID, subID string, k map[string]any) map[string]any {
	return map[string]any{
		"apiId": apiID, "subscriptionId": subID, "revoked": aiop.Str(k, "revoked") == "true",
		"expired": aiop.Str(k, "expired") == "true", "expireAt": aiop.Str(k, "expireAt"),
	}
}

func keyPath(t gamma.ProxyType, apiID, subID string, segs ...string) string {
	return aiop.P(aiop.AIM, append([]string{t.Collection(), apiID, "subscriptions", subID, "api-keys"}, segs...)...)
}

func newRenewCmd(f *factory.Factory) *cobra.Command {
	var confirm aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "renew <subId>",
		Short: "Issue a new API key for a subscription",
		Long: "Issue a new API key for an ACCEPTED or PAUSED subscription; the server sets the previous keys to expire " +
			"soon (APIM 4.14: in about 2 hours, also when a later expiry was set). The new key is never printed: write " +
			"it to a file with 'gctl ai subscription key reveal'. Each run issues another key.",
		Example: "  gctl ai subscription key renew --api " + exampleAPI + " " + exampleSub,
		Args:    aicmd.ExactArgs("subId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runRenew(f, cmd, args[0], confirm)
		},
	}

	writeLeaf(cmd, &confirm, cmdmeta.TierWrite, false)

	return cmd
}

func runRenew(f *factory.Factory, cmd *cobra.Command, subID string, confirm aicmd.ConfirmOpts) error {
	apiID := apiFlag(cmd)

	s, err := loadSub(f, apiID, subID)
	if err != nil {
		return err
	}

	// 4.14.3: 400 "should be paused or accepted" otherwise.
	if st := aiop.Str(s.m, "status"); st != statusAccepted && st != statusPaused {
		return clierr.Conflict("subscription %q is %s: only an ACCEPTED or PAUSED subscription gets a new key",
			clierr.Sanitize(subID), clierr.Sanitize(st))
	}

	w := &aiop.Write{F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierWrite}
	w.Items = []aicmd.PlanItem{{
		Action: "renew", Method: http.MethodPost, Path: keyPath(s.t, apiID, subID, "_renew"), Kind: "ApiKey",
		BeforeDigest: aicmd.BeforeDigest(s.raw),
	}}
	w.Notes = []string{
		"the new key is not printed; use 'gctl ai subscription key reveal' to write it to a file",
		"the server sets the previous keys to expire soon (APIM 4.14: about 2 hours), also when a later expiry was set",
	}

	return w.Run(func() (aicmd.Action, error) {
		data, err := f.AI().RenewProxySubscriptionKey(s.t, apiID, subID)
		if err != nil {
			return aicmd.Action{}, err
		}

		m, err := aiop.Decode(data)
		if err != nil {
			return aicmd.Action{}, err
		}

		id := aiop.Str(m, "id")

		keys, err := loadKeys(f, apiID, subID)
		if err != nil {
			return aicmd.Action{}, err
		}

		k := keys.find(id)
		if k == nil {
			return aicmd.Action{}, aiop.Mismatch("api key "+id, "listed", "absent")
		}

		return aicmd.Action{ID: id, Status: "renewed", Fields: keyFields(apiID, subID, k)}, nil
	})
}

func newRevokeCmd(f *factory.Factory) *cobra.Command {
	var confirm aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "revoke <subId> <keyId>",
		Short: "Revoke an API key of a subscription",
		Long: "Revoke one API key at once (calls with it are refused). It cannot be undone. Already revoked or expired " +
			"(an expired key cannot be used or extended again): nothing is sent. The key id is apiKeys[].id in " +
			"'gctl ai subscription get <subId> -o json' (the key itself is masked there, its id is not).",
		Example: "  gctl ai subscription key revoke --api " + exampleAPI + " " + exampleSub + " " + exampleKey + " --dry-run -o json",
		Args:    aicmd.ExactArgs("subId", "keyId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runKeyChange(f, cmd, args[0], args[1], confirm, keyChange{
				use: "revoke", action: gamma.KeyRevoke, tier: cmdmeta.TierDangerous, verb: "revoked",
				note: "revocation cannot be undone",
				// 4.14.3 answers 204 to revoking an expired key and keeps it
				// revoked=false: an expired key is already unusable for good.
				done: func(k map[string]any) bool {
					return aiop.Str(k, "revoked") == "true" || aiop.Str(k, "expired") == "true"
				},
			})
		},
	}

	writeLeaf(cmd, &confirm, cmdmeta.TierDangerous, true)

	return cmd
}

func newSetExpiryCmd(f *factory.Factory) *cobra.Command {
	var (
		at      string
		confirm aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "set-expiry <subId> <keyId>",
		Short: "Set when an API key of a subscription expires",
		Long: "Set the expiry of one API key (RFC 3339, in the future; to stop a key now use 'key revoke'). Moving an " +
			"expiry later extends a key that was set to expire, so it is dangerous and needs --confirm. A revoked or " +
			"expired key cannot change. Already that date: nothing is sent.",
		Example: "  gctl ai subscription key set-expiry --api " + exampleAPI + " " + exampleSub + " " + exampleKey + " --at 2030-01-31T00:00:00Z",
		Args:    aicmd.ExactArgs("subId", "keyId"),
		RunE: func(cmd *cobra.Command, args []string) error {
			ts, err := parseFutureAt(at, "to stop a key now use 'gctl ai subscription key revoke'")
			if err != nil {
				return err
			}

			return runKeyChange(f, cmd, args[0], args[1], confirm, keyChange{
				use: "set-expiry", action: gamma.KeySetExpiry, tier: cmdmeta.TierWrite, verb: "updated",
				body: map[string]any{"expireAt": ts}, expiry: ts, needsLive: true,
				done: func(k map[string]any) bool { return sameInstant(aiop.Str(k, "expireAt"), ts) },
			})
		},
	}

	cmd.Flags().StringVar(&at, "at", "", "Expiry, RFC 3339 (required)")
	writeLeaf(cmd, &confirm, cmdmeta.TierWrite, true)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)

	return cmd
}

type keyChange struct {
	body              map[string]any
	done              func(k map[string]any) bool
	use, action, tier string
	verb, note        string
	// expiry is the new expireAt of set-expiry: moving it later is dangerous.
	expiry string
	// needsLive refuses a revoked or expired key (4.14.3: 400 apiKey.expired).
	needsLive bool
}

// plan refuses a change the key's state forbids and adds the notes and the
// escalation of the change to w.
func (c keyChange) plan(w *aiop.Write, keyID string, k map[string]any) error {
	if c.needsLive && (aiop.Str(k, "revoked") == "true" || aiop.Str(k, "expired") == "true") {
		return clierr.Conflict("API key %q is revoked or expired: its expiry cannot change", clierr.Sanitize(keyID)).
			WithHint("issue a new key with 'gctl ai subscription key renew'")
	}

	if c.note != "" {
		w.Notes = append(w.Notes, c.note)
	}

	if c.expiry != "" && movesLater(aiop.Str(k, "expireAt"), c.expiry) {
		w.Tier = cmdmeta.TierDangerous
		w.Notes = append(w.Notes, "expireAt moves later, from "+aiop.Str(k, "expireAt")+" to "+c.expiry+
			": a key that was set to expire keeps working longer")
	}

	return nil
}

func runKeyChange(f *factory.Factory, cmd *cobra.Command, subID, keyID string, confirm aicmd.ConfirmOpts, c keyChange) error {
	apiID := apiFlag(cmd)

	if err := checkIDs([2]string{"subId", subID}, [2]string{"keyId", keyID}); err != nil {
		return err
	}

	t, err := resolve(f, apiID)
	if err != nil {
		return err
	}

	keys, err := loadKeys(f, apiID, subID)
	if err != nil {
		return err
	}

	k := keys.find(keyID)
	if k == nil {
		return clierr.NotFound("API key %q not found on subscription %q", clierr.Sanitize(keyID), clierr.Sanitize(subID))
	}

	w := &aiop.Write{
		F: f, Cmd: cmd, Opts: confirm, Tier: c.tier,
		Unchanged: aicmd.Action{ID: keyID, Status: "unchanged", Fields: keyFields(apiID, subID, k)},
	}

	if c.done(k) {
		return w.Run(nil)
	}

	if err := c.plan(w, keyID, k); err != nil {
		return err
	}

	item := aicmd.PlanItem{
		Action: c.use, Method: http.MethodPost, Path: keyPath(t, apiID, subID, keyID, c.action), Kind: "ApiKey", ID: keyID,
		BeforeDigest: aicmd.BeforeDigest(keys.raw),
	}
	if c.body != nil {
		item.BodyDigest = aicmd.BodyDigest(c.body)
	}

	w.Items = []aicmd.PlanItem{item}

	return w.Run(func() (aicmd.Action, error) {
		var body any
		if c.body != nil {
			body = c.body
		}

		if _, err := f.AI().ProxySubscriptionKeyAction(t, apiID, subID, keyID, c.action, body); err != nil {
			return aicmd.Action{}, err
		}

		after, err := loadKeys(f, apiID, subID)
		if err != nil {
			return aicmd.Action{}, err
		}

		ak := after.find(keyID)
		if ak == nil || !c.done(ak) {
			return aicmd.Action{}, aiop.Mismatch("api key "+keyID, c.verb, "unchanged")
		}

		return aicmd.Action{ID: keyID, Status: c.verb, Fields: keyFields(apiID, subID, ak)}, nil
	})
}

func newRevealCmd(f *factory.Factory) *cobra.Command {
	var (
		file, keyID string
		force       bool
		confirm     aicmd.ConfirmOpts
	)

	cmd := &cobra.Command{
		Use:   "reveal <subId> -f <file>",
		Short: "Write an API key of a subscription to a new file",
		Long: "Write the newest usable API key of a subscription (or --key <keyId>) to a new file with mode 0600. The " +
			"key is never printed: stdout carries only the path and the byte count. An existing file needs --force; a " +
			"symbolic link is always refused. Revealing a secret is dangerous and needs --confirm. Works for every v4 " +
			"API, not only AI proxies: a plain PROXY or MESSAGE API (such as the one 'ai bundle init --template proxy' " +
			"creates) too. This is the way to get a key: 'gctl apim api-key list' masks them. The file is -f <file> " +
			"or a second argument, not both.",
		Example: "  gctl ai subscription key reveal --api " + exampleAPI + " " + exampleSub + " -f ./key.txt --dry-run -o json\n" +
			"  gctl ai subscription key reveal --api " + exampleAPI + " " + exampleSub + " ./key.txt --dry-run -o json",
		Args: revealArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := revealFile(file, args)
			if err != nil {
				return err
			}

			return runReveal(f, cmd, args[0], path, keyID, force, confirm)
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "New file to write the key to (required, or give it as the second argument)")
	cmd.Flags().StringVar(&keyID, "key", "", "Reveal this key id instead of the newest usable one")
	cmd.Flags().BoolVar(&force, "force", false, "Replace an existing regular file")
	writeLeaf(cmd, &confirm, cmdmeta.TierDangerous, true)
	cmd.Flags().Lookup("api").Usage = "The API id of any v4 API: an LLM, MCP or A2A proxy, or a PROXY or MESSAGE API (required)"
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement)

	return cmd
}

// revealArgs takes the subscription id and, optionally, the file to write.
func revealArgs(cmd *cobra.Command, args []string) error {
	if len(args) == 1 || len(args) == 2 {
		return nil
	}

	return clierr.Usage("%q requires the subId and a file (-f <file> or a second argument), got %d argument(s)",
		cmd.CommandPath(), len(args)).
		WithHint(fmt.Sprintf("run '%s --help' for usage", cmd.CommandPath()))
}

// revealFile returns the file to write: -f, or the second argument. Both
// at once is refused, even when they name the same file.
func revealFile(flag string, args []string) (string, error) {
	if len(args) < 2 {
		return flag, nil
	}

	if flag != "" {
		return "", clierr.Usage("give the file once: -f %q and the argument %q both name one",
			clierr.Sanitize(flag), clierr.Sanitize(args[1]))
	}

	return args[1], nil
}

func runReveal(f *factory.Factory, cmd *cobra.Command, subID, file, keyID string, force bool, confirm aicmd.ConfirmOpts) error {
	if err := aiop.RequireFlag("file", file); err != nil {
		return err
	}

	ids := [][2]string{{"subId", subID}}
	if keyID != "" {
		ids = append(ids, [2]string{"key", keyID})
	}

	if err := checkIDs(ids...); err != nil {
		return err
	}

	apiID := apiFlag(cmd)
	if err := resolveV4(f, apiID); err != nil {
		return err
	}

	keys, err := loadKeys(f, apiID, subID)
	if err != nil {
		return err
	}

	w := &aiop.Write{F: f, Cmd: cmd, Opts: confirm, Tier: cmdmeta.TierDangerous}
	w.Items = []aicmd.PlanItem{{
		Action: "reveal", Method: http.MethodGet, Path: aiop.P(aiop.V2, "apis", apiID, "subscriptions", subID, "api-keys"),
		Kind: "ApiKey", ID: keyID, Description: "write the key to " + file, BeforeDigest: aicmd.BeforeDigest(keys.raw),
	}}
	w.Notes = []string{"the key is written to a new 0600 file and never printed"}

	return w.Run(func() (aicmd.Action, error) {
		secret, id, err := f.AI().RevealSubscriptionAPIKey(apiID, subID, keyID)
		if err != nil {
			return aicmd.Action{}, err
		}

		n, err := secret.WriteFile(file, force)
		if err != nil {
			return aicmd.Action{}, err
		}

		return aicmd.Action{ID: id, Status: "written", Fields: map[string]any{"path": file, "bytes": n}}, nil
	})
}

func newExportCmd(f *factory.Factory) *cobra.Command {
	var (
		apiID, file, status string
		force               bool
	)

	cmd := &cobra.Command{
		Use:   "export",
		Short: "Export the subscriptions of an AI proxy to a CSV file",
		Long: "Write the subscriptions of an LLM, MCP or A2A proxy as CSV to a new file with mode 0600 (it lists " +
			"applications and dates; no API keys). With no --status the server exports only the PENDING, ACCEPTED " +
			"and PAUSED subscriptions; name CLOSED or REJECTED to export the ended ones. stdout carries only the " +
			"path and the byte count. Not available in gctl-ro.",
		Example: "  gctl ai subscription export --api " + exampleAPI + " -f ./subscriptions.csv\n" +
			"  gctl ai subscription export --api " + exampleAPI + " --status CLOSED -f ./closed.csv",
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := aiop.RequireFlag("file", file); err != nil {
				return err
			}

			want, err := statusFlag(status)
			if err != nil {
				return err
			}

			t, err := resolve(f, apiID)
			if err != nil {
				return err
			}

			data, err := f.AI().ExportProxySubscriptions(t, apiID, want)
			if err != nil {
				return err
			}

			n, err := aiop.WriteNewFile(file, data, force)
			if err != nil {
				return err
			}

			return aicmd.PrintAction(f, aicmd.Action{ID: apiID, Status: "exported", Fields: map[string]any{"path": file, "bytes": n}})
		},
	}

	cmd.Flags().StringVar(&apiID, "api", "", "The API id of the LLM, MCP or A2A proxy (required)")
	cmd.Flags().StringVarP(&file, "file", "f", "", "New file to write the CSV to (required)")
	cmd.Flags().BoolVar(&force, "force", false, "Replace an existing regular file")
	addStatusFlag(cmd, &status, "Export only the subscriptions in this status")
	cmdmeta.MarkRead(cmd)
	cmdmeta.ExcludeFromRO(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceManagement, cmdmeta.SurfaceGamma)

	return cmd
}

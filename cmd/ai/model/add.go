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

package model

import (
	"encoding/json"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit"
	"gravitee.io/gctl/cmd/ai/provider"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

var taskTypes = []string{"CHAT", "EMBEDDING", "RERANK", "IMAGE", "SPEECH_TO_TEXT", "TEXT_TO_SPEECH", "OTHER"}

type price struct {
	input, output json.Number
	currency      string
}

func (p price) body() map[string]any {
	return map[string]any{"inputPer1M": p.input, "outputPer1M": p.output, "currency": p.currency}
}

// parsePrice validates the price flags before any call (exit 2).
func parsePrice(in, out, currency string, required bool) (*price, error) {
	if in == "" && out == "" {
		if required {
			return nil, clierr.Usage("--input-per-1m and --output-per-1m are required (or --clear)")
		}

		return nil, nil //nolint:nilnil // no price asked
	}

	if in == "" || out == "" {
		return nil, clierr.Usage("--input-per-1m and --output-per-1m go together")
	}

	i, err := kit.Decimal("input-per-1m", in)
	if err != nil {
		return nil, err
	}

	o, err := kit.Decimal("output-per-1m", out)
	if err != nil {
		return nil, err
	}

	if len(currency) != 3 || strings.ToUpper(currency) != currency {
		return nil, clierr.Usage("--currency must be a three-letter upper-case code such as USD, got %q", clierr.Sanitize(currency))
	}

	return &price{input: i, output: o, currency: currency}, nil
}

type addFlags struct {
	name, source, task, summary, registry, in, out, currency string
	confirm                                                  aicmd.ConfirmOpts
}

func newAddCmd(f *factory.Factory) *cobra.Command {
	var fl addFlags

	cmd := &cobra.Command{
		Use:   "add <providerId>",
		Short: "Add a model to a provider (a model already there is left as it is)",
		Long: "Add a declared model to a provider: the provider is read, the model appended and the full provider " +
			"written back without headers (stored header values are kept). A name the provider already has makes no PUT.",
		Example: `  gctl ai model add 3f6c1d2e-0b9a-4c8d-9e7f-1a2b3c4d5e6f --name m2 --task-type CHAT
  gctl ai model add 3f6c… --name m3 --input-per-1m 0.5 --output-per-1m 1.5 --currency USD`,
		Args: kit.UUIDArgs("provider id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAdd(f, cmd, args[0], &fl)
		},
	}

	cmd.Flags().StringVar(&fl.name, "name", "", "Model name (callers address it as <slug>:<name>)")
	cmd.Flags().StringVar(&fl.source, "source-model-id", "", "Provider-side identifier when it differs from the name")
	cmd.Flags().StringVar(&fl.task, "task-type", "CHAT", "What the model is for")
	cmd.Flags().StringVar(&fl.summary, "summary", "", "Short description")
	cmd.Flags().StringVar(&fl.registry, "registry", "", "Registry entry <templateId>:<modelId> the server prices the model from")
	cmd.Flags().StringVar(&fl.in, "input-per-1m", "", "Negotiated input price per 1M tokens (decimal)")
	cmd.Flags().StringVar(&fl.out, "output-per-1m", "", "Negotiated output price per 1M tokens (decimal)")
	cmd.Flags().StringVar(&fl.currency, "currency", "USD", "Currency of the negotiated price")
	cmdmeta.FlagEnum(cmd, "task-type", taskTypes...)
	kit.AddWriteFlags(cmd, &fl.confirm)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func runAdd(f *factory.Factory, cmd *cobra.Command, pid string, fl *addFlags) error {
	if fl.name == "" {
		return clierr.Usage("--name is required")
	}

	pr, err := parsePrice(fl.in, fl.out, fl.currency, false)
	if err != nil {
		return err
	}

	m := map[string]any{"name": fl.name, "taskType": fl.task}
	setIf(m, "sourceModelId", fl.source)
	setIf(m, "summary", fl.summary)

	if pr != nil {
		m["pricingOverride"] = pr.body()
	}

	if fl.registry != "" {
		tpl, mid, ok := strings.Cut(fl.registry, ":")
		if !ok || tpl == "" || mid == "" {
			return clierr.Usage("--registry must be <templateId>:<modelId>")
		}

		m["registryRef"] = map[string]any{"templateId": tpl, "modelId": mid}
	}

	p, before, err := provider.GetObject(f, pid)
	if err != nil {
		return err
	}

	plan := kit.NewPlan(f, cmd, cmdmeta.TierWrite)

	if existing := provider.FindModelByName(p, fl.name); existing != nil {
		return kit.Unchanged(f, fl.confirm, plan, kit.Str(existing, "id"), map[string]any{"providerId": pid, "name": fl.name})
	}

	body, err := provider.WriteBody(p)
	if err != nil {
		return err
	}

	models, _ := body["models"].([]any)
	body["models"] = append(models, m)

	plan.Add(kit.Before(kit.Mutation("add", "PUT", provider.Path(pid), "Provider", pid, "add model "+fl.name+" (headers kept)", body), before))

	return kit.Exec(f, fl.confirm, plan, func() (kit.Outcome, error) {
		if _, err := f.AI().UpdateProvider(pid, body); err != nil {
			return kit.Outcome{}, err
		}

		after, _, err := provider.GetObject(f, pid)
		if err != nil {
			return kit.Outcome{}, err
		}

		added := provider.FindModelByName(after, fl.name)
		if added == nil {
			return kit.Outcome{}, kit.ReadBackMismatch("the model is not on the provider")
		}

		return kit.Outcome{ID: kit.Str(added, "id"), Status: "added", Fields: map[string]any{
			"providerId": pid, "name": fl.name, "taskType": added["taskType"], "pricingOverride": priceOf(added),
		}}, nil
	})
}

// keptModels is the request form of every model but mid.
func keptModels(p map[string]any, mid string) []any {
	kept := []any{}

	models, _ := p["models"].([]any)
	for _, raw := range models {
		if mm, _ := raw.(map[string]any); mm != nil && kit.Str(mm, "id") != mid {
			kept = append(kept, provider.ModelRequest(mm))
		}
	}

	return kept
}

func setIf(m map[string]any, k, v string) {
	if v != "" {
		m[k] = v
	}
}

// priceOf is the comparable part of a stored price override, or nil.
func priceOf(m map[string]any) map[string]any {
	po, _ := m["pricingOverride"].(map[string]any)
	if po == nil {
		return nil
	}

	return map[string]any{"inputPer1M": po["inputPer1M"], "outputPer1M": po["outputPer1M"], "currency": po["currency"]}
}

func newRemoveCmd(f *factory.Factory) *cobra.Command {
	var confirm aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:     "remove <providerId> <modelId>",
		Short:   "Remove a model from a provider (a provider keeps at least one model)",
		Example: `  gctl ai model remove 3f6c1d2e-0b9a-4c8d-9e7f-1a2b3c4d5e6f 11111111-aaaa-4bbb-8ccc-000000000002 --confirm <token>`,
		Args:    kit.UUIDArgs("provider id", "model id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runRemove(f, cmd, args, confirm)
		},
	}

	kit.AddWriteFlags(cmd, &confirm)
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func runRemove(f *factory.Factory, cmd *cobra.Command, args []string, confirm aicmd.ConfirmOpts) error {
	pid, mid := args[0], args[1]

	p, before, err := provider.GetObject(f, pid)
	if err != nil {
		return err
	}

	target := provider.FindModel(p, mid)
	if target == nil {
		return clierr.NotFound("the provider has no model %s", mid)
	}

	body, err := provider.WriteBody(p)
	if err != nil {
		return err
	}

	kept := keptModels(p, mid)
	if len(kept) == 0 {
		return clierr.Usage("a provider keeps at least one model: %s is its last", clierr.Sanitize(kit.Str(target, "name"))).
			WithHint("delete the provider instead")
	}

	body["models"] = kept
	plan := kit.NewPlan(f, cmd, cmdmeta.TierDangerous)
	plan.Add(kit.Before(kit.Mutation("remove", "PUT", provider.Path(pid), "Model", mid, "drop model "+kit.Str(target, "name"), body), before))

	return kit.Exec(f, confirm, plan, func() (kit.Outcome, error) {
		if _, err := f.AI().UpdateProvider(pid, body); err != nil {
			return kit.Outcome{}, err
		}

		after, _, err := provider.GetObject(f, pid)
		if err != nil {
			return kit.Outcome{}, err
		}

		if provider.FindModel(after, mid) != nil {
			return kit.Outcome{}, kit.ReadBackMismatch("the model is still on the provider")
		}

		return kit.Outcome{ID: mid, Status: "removed", Fields: map[string]any{"providerId": pid, "name": target["name"]}}, nil
	})
}

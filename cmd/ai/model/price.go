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
	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit"
	"gravitee.io/gctl/cmd/ai/provider"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

func modelPath(pid, mid string) string {
	return provider.Path(pid) + "/models/" + mid
}

type updateFlags struct {
	task, summary string
	confirm       aicmd.ConfirmOpts
}

func newUpdateCmd(f *factory.Factory) *cobra.Command {
	var fl updateFlags

	cmd := &cobra.Command{
		Use:     "update <providerId> <modelId>",
		Short:   "Change the task type or summary of a provider model",
		Example: `  gctl ai model update 3f6c1d2e-0b9a-4c8d-9e7f-1a2b3c4d5e6f 11111111-aaaa-4bbb-8ccc-000000000002 --task-type EMBEDDING`,
		Args:    kit.UUIDArgs("provider id", "model id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			pid, mid := args[0], args[1]

			body := map[string]any{}
			setIf(body, "taskType", fl.task)
			setIf(body, "summary", fl.summary)

			if len(body) == 0 {
				return clierr.Usage("give --task-type and/or --summary")
			}

			raw, err := f.AI().GetModel(pid, mid)
			if err != nil {
				return err
			}

			m, err := kit.Object(raw)
			if err != nil {
				return err
			}

			plan := kit.NewPlan(f, cmd, cmdmeta.TierWrite)
			if same(m, body) {
				return kit.Unchanged(f, fl.confirm, plan, mid, map[string]any{"providerId": pid, "taskType": m["taskType"], "summary": m["summary"]})
			}

			plan.Add(kit.Before(kit.Mutation("update", "PUT", modelPath(pid, mid), "Model", mid, "update the model", body), raw))

			return kit.Exec(f, fl.confirm, plan, func() (kit.Outcome, error) {
				if _, err := f.AI().UpdateModel(pid, mid, body); err != nil {
					return kit.Outcome{}, err
				}

				after, err := getModel(f, pid, mid)
				if err != nil {
					return kit.Outcome{}, err
				}

				if !same(after, body) {
					return kit.Outcome{}, kit.ReadBackMismatch("task type or summary")
				}

				return kit.Outcome{ID: mid, Status: "updated", Fields: map[string]any{
					"providerId": pid, "taskType": after["taskType"], "summary": after["summary"],
				}}, nil
			})
		},
	}

	cmd.Flags().StringVar(&fl.task, "task-type", "", "What the model is for")
	cmd.Flags().StringVar(&fl.summary, "summary", "", "Short description")
	cmdmeta.FlagEnum(cmd, "task-type", taskTypes...)
	kit.AddWriteFlags(cmd, &fl.confirm)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func getModel(f *factory.Factory, pid, mid string) (map[string]any, error) {
	raw, err := f.AI().GetModel(pid, mid)
	if err != nil {
		return nil, err
	}

	return kit.Object(raw)
}

func same(m, body map[string]any) bool {
	for k, v := range body {
		if kit.Str(m, k) != v {
			return false
		}
	}

	return true
}

type priceFlags struct {
	in, out, currency string
	clear             bool
	confirm           aicmd.ConfirmOpts
}

func newPriceCmd(f *factory.Factory) *cobra.Command {
	var fl priceFlags

	cmd := &cobra.Command{
		Use:   "price <providerId> <modelId>",
		Short: "Set or clear the negotiated price of a provider model (per 1M tokens)",
		Long: "Set the negotiated price (pricingOverride) of a provider model, or --clear it so the published price " +
			"applies again. The before and after states are read from the provider (models[].pricingOverride, spike " +
			"SB-LLM-3); a read-back that differs from the request exits 6. Clearing a price or setting a 0 price makes " +
			"traffic look free to budgets and cost reports, so both are dangerous (confirm token).",
		Example: `  gctl ai model price 3f6c1d2e-0b9a-4c8d-9e7f-1a2b3c4d5e6f 11111111-aaaa-4bbb-8ccc-000000000002 --input-per-1m 0.5 --output-per-1m 1.5
  gctl ai model price 3f6c… 8d18… --clear --confirm <token>`,
		Args: kit.UUIDArgs("provider id", "model id"),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runPrice(f, cmd, args[0], args[1], &fl)
		},
	}

	cmd.Flags().StringVar(&fl.in, "input-per-1m", "", "Input price per 1M tokens (non-negative decimal)")
	cmd.Flags().StringVar(&fl.out, "output-per-1m", "", "Output price per 1M tokens (non-negative decimal)")
	cmd.Flags().StringVar(&fl.currency, "currency", "USD", "Currency code")
	cmd.Flags().BoolVar(&fl.clear, "clear", false, "Drop the negotiated price (dangerous)")
	kit.AddWriteFlags(cmd, &fl.confirm)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.SecurityRelevant(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func runPrice(f *factory.Factory, cmd *cobra.Command, pid, mid string, fl *priceFlags) error {
	want, err := priceRequest(fl)
	if err != nil {
		return err
	}

	p, before, err := provider.GetObject(f, pid)
	if err != nil {
		return err
	}

	m := provider.FindModel(p, mid)
	if m == nil {
		return clierr.NotFound("the provider has no model %s", mid)
	}

	tier := priceTier(want)
	plan := kit.NewPlan(f, cmd, tier)
	beforePrice := priceOf(m)

	if matches(beforePrice, want) {
		return kit.Unchanged(f, fl.confirm, plan, mid, map[string]any{"providerId": pid, "before": beforePrice, "after": beforePrice})
	}

	body := map[string]any{"clearPricingOverride": true}
	if want != nil {
		body = map[string]any{"pricingOverride": want.body()}
	}

	plan.Add(kit.Before(kit.Mutation("price", "PUT", modelPath(pid, mid), "Model", mid, "set the negotiated price", body), before))

	if tier == cmdmeta.TierDangerous {
		plan.Note("a cleared or zero price makes this model's traffic count as free in budgets and cost reports")
	}

	return kit.Exec(f, fl.confirm, plan, func() (kit.Outcome, error) {
		if _, err := f.AI().UpdateModel(pid, mid, body); err != nil {
			return kit.Outcome{}, err
		}

		after, _, err := provider.GetObject(f, pid)
		if err != nil {
			return kit.Outcome{}, err
		}

		am := provider.FindModel(after, mid)
		if am == nil {
			return kit.Outcome{}, kit.ReadBackMismatch("the model is no longer on the provider")
		}

		afterPrice := priceOf(am)
		if !matches(afterPrice, want) {
			return kit.Outcome{}, kit.ReadBackMismatch("pricingOverride")
		}

		status := "priced"
		if want == nil {
			status = "cleared"
		}

		return kit.Outcome{ID: mid, Status: status, Fields: map[string]any{"providerId": pid, "before": beforePrice, "after": afterPrice}}, nil
	})
}

// priceRequest validates the flags before any call: a price, or nil for
// --clear.
func priceRequest(fl *priceFlags) (*price, error) {
	if !fl.clear {
		return parsePrice(fl.in, fl.out, fl.currency, true)
	}

	if fl.in != "" || fl.out != "" {
		return nil, clierr.Usage("--clear cannot be combined with a price")
	}

	return nil, nil //nolint:nilnil // nil asks for no price
}

// priceTier is dangerous for --clear (nil) or a zero price (T7).
func priceTier(want *price) string {
	if want == nil || kit.IsZero(want.input) || kit.IsZero(want.output) {
		return cmdmeta.TierDangerous
	}

	return cmdmeta.TierWrite
}

// matches compares a stored override with the wanted one (nil = none).
func matches(stored map[string]any, want *price) bool {
	if want == nil || stored == nil {
		return want == nil && stored == nil
	}

	return numEq(stored["inputPer1M"], want.input) && numEq(stored["outputPer1M"], want.output) && stored["currency"] == want.currency
}

func numEq(a any, b interface{ Float64() (float64, error) }) bool {
	bf, err := b.Float64()
	if err != nil {
		return false
	}

	switch n := a.(type) {
	case interface{ Float64() (float64, error) }:
		af, err := n.Float64()

		return err == nil && af == bf
	case float64:
		return n == bf
	}

	return false
}

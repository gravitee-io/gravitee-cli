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

package agent

import (
	"fmt"
	"net/http"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/agent/leafkit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

// The kill switch (SEC-06): stop and start are both dangerous. Starting
// reverses a containment, so it needs the same confirmation as stopping.
// Both report the switch state READ BACK after the call, never the intended
// one (06 §7.5, mutant "report the intended state").

// switchView is the switch summary an action reports.
func switchView(sw map[string]any) map[string]any {
	view := map[string]any{"state": leafkit.Str(sw, "state"), "stored": leafkit.Str(sw, "stored")}

	var levers []map[string]any

	if ls, ok := sw["levers"].([]any); ok {
		for _, l := range ls {
			lm, _ := l.(map[string]any)
			levers = append(levers, leafkit.Pick(lm, "lever", "stopApplies", "pulled", "holds", "releasable", "reason"))
		}
	}

	if levers == nil {
		levers = []map[string]any{}
	}

	view["levers"] = levers

	return view
}

func leverNotes(sw map[string]any, key string) []string {
	var notes []string

	if ls, ok := sw["levers"].([]any); ok {
		for _, l := range ls {
			lm, _ := l.(map[string]any)
			if b, _ := lm[key].(bool); b {
				notes = append(notes, fmt.Sprintf("lever %s applies", leafkit.Str(lm, "lever")))
			}
		}
	}

	return notes
}

func readSwitch(svc gamma.Service, id string) (map[string]any, []byte, error) {
	raw, err := svc.AgentSwitch(id)
	if err != nil {
		return nil, nil, err
	}

	return leafkit.Decode(raw), raw, nil
}

func newStopCmd(f *factory.Factory) *cobra.Command {
	s := spec("stop", "Stop an agent (kill switch)", []string{"id"}, cmdmeta.TierDangerous)
	s.Idempotent = leafkit.True
	s.Long = "Pull every kill-switch lever that applies: pause the subscriptions of the agent's gateway application, " +
		"stop the A2A proxy fronting it, and disable it at its provider. An agent whose canStop is false exits 8 " +
		"without any change. The output reports the switch state read back after the stop."
	s.Example = "gctl ai agent stop <id> --dry-run -o json\ngctl ai agent stop <id> --confirm <token>"

	return leafkit.Mutate(f, s, nil, func(svc gamma.Service, args []string) (*leafkit.Planned, error) {
		id := args[0]

		agent, _, err := readAgent(svc, id)
		if err != nil {
			return nil, err
		}

		if canStop, _ := agent["canStop"].(bool); !canStop {
			return nil, clierr.Unsupported("the kill switch cannot reach this agent (canStop is false)").
				WithHint("run 'gctl ai agent switch " + id + "' to see why each lever does not apply; front the agent with an A2A proxy or give it an identity")
		}

		sw, raw, err := readSwitch(svc, id)
		if err != nil {
			return nil, err
		}

		if leafkit.Str(sw, "state") == "STOPPED" {
			return &leafkit.Planned{Unchanged: &aicmd.Action{ID: id, Status: "stopped", Fields: map[string]any{"switch": switchView(sw), "changed": false}}}, nil
		}

		if leafkit.Str(sw, "state") == "NO_LEVER" {
			return nil, clierr.Unsupported("no kill-switch lever reaches this agent now (switch state NO_LEVER)").
				WithHint("run 'gctl ai agent switch " + id + "' to read each lever's reason")
		}

		return &leafkit.Planned{
			Notes: leverNotes(sw, "stopApplies"),
			Steps: []leafkit.Step{{
				Item: leafkit.WithBefore(leafkit.Item("stop", http.MethodPost, pathAgent+"/_stop", kindAgent, id, "pull the kill-switch levers"), raw),
				Run:  func() ([]byte, error) { return svc.StopAgent(id) },
			}},
			Result: func(resp [][]byte) (aicmd.Action, error) {
				return switchResult(svc, id, resp[0], "STOPPED", "stopped")
			},
		}, nil
	})
}

func newStartCmd(f *factory.Factory) *cobra.Command {
	s := spec("start", "Restart a stopped agent (reverses the kill switch)", []string{"id"}, cmdmeta.TierDangerous)
	s.Example = "gctl ai agent start <id> --dry-run\n" +
		"gctl ai agent start <id> --confirm <token>"
	s.Idempotent = leafkit.True
	s.Long = "Release the levers the last stop pulled, in reverse order. Starting reverses a containment, so it is " +
		"dangerous and needs confirmation like stop. The output reports the switch state read back after the start."

	return leafkit.Mutate(f, s, nil, func(svc gamma.Service, args []string) (*leafkit.Planned, error) {
		id := args[0]

		sw, raw, err := readSwitch(svc, id)
		if err != nil {
			return nil, err
		}

		if leafkit.Str(sw, "stored") == "RUNNING" {
			return &leafkit.Planned{Unchanged: &aicmd.Action{ID: id, Status: "running", Fields: map[string]any{"switch": switchView(sw), "changed": false}}}, nil
		}

		return &leafkit.Planned{
			Notes: leverNotes(sw, "pulled"),
			Steps: []leafkit.Step{{
				Item: leafkit.WithBefore(leafkit.Item("start", http.MethodPost, pathAgent+"/_start", kindAgent, id, "release the pulled levers"), raw),
				Run:  func() ([]byte, error) { return svc.StartAgent(id) },
			}},
			Result: func(resp [][]byte) (aicmd.Action, error) {
				return switchResult(svc, id, resp[0], "RUNNING", "started")
			},
		}, nil
	})
}

// switchResult reads the switch back and checks the STORED state against
// the intended one (exit 6 when it differs). The live state and every lever
// are reported as observed.
func switchResult(svc gamma.Service, id string, change []byte, intended, status string) (aicmd.Action, error) {
	sw, _, err := readSwitch(svc, id)
	if err != nil {
		return aicmd.Action{}, err
	}

	fields := map[string]any{"switch": switchView(sw), "outcome": leafkit.Str(leafkit.Decode(change), "outcome")}

	if err := leafkit.Expect("switch.stored", leafkit.Str(sw, "stored"), intended); err != nil {
		return aicmd.Action{}, err
	}

	return aicmd.Action{ID: id, Status: status, Fields: fields}, nil
}

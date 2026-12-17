<!--
Copyright (C) 2015 The Gravitee team (http://gravitee.io)

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

        http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
-->

# Two creation paths

An AI object can be created in two ways, and the way decides who manages it afterwards. **Pick one path per object
and keep it.**

| | Imperative: `gctl ai <group> create` (and the console) | Declarative: `gctl ai apply -f` |
|---|---|---|
| Goes through | the module APIs (AIM, authz, guardrails, …), like the console | the Automation API, upserted by `hrid` |
| In the console | editable | **read-only**: managed by Automation (origin `KUBERNETES`) |
| Changed later by | `gctl ai … set/update`, the console | editing the manifest and applying it again |
| Fits | exploration, one-off fixes, operations | Git, review, promotion between environments, drift checks |

Two rules follow:

1. **Objects created by `apply` are read-only in the console.** Change them by changing the manifest. This is what
   makes `gctl ai diff` a reliable drift check.
2. **`apply` never adopts an object made in the console or by an imperative `create`.** A manifest with the same name
   creates a second object (or fails on a taken context path); `apply` warns when a manifest's name collides with a
   console object. `gctl ai export --from-console` translates a console object into a manifest, best effort, but
   applying it still creates a new object: to move an object to the declarative path, apply the manifest under a new
   name or context path, switch consumers over, then delete the console object.

To copy a whole environment to another one, `gctl ai export --all -d <dir>` (also in `gctl-ro`) writes one manifest
per object it can list, in one folder per kind named by apply order, and a `README.md` that lists the objects, every
`SECRET_` placeholder to set, and everything it skipped with the reason (agent applications, entities synced from the
AI catalog or AM, closed subscriptions, kinds with no declarative shape). API keys are never exported. Apply the
directory to the target environment with `gctl ai apply -f <dir>`.

The example below creates an LLM proxy imperatively, exports it, and shows that `apply` would create a new object
rather than take the existing one over.

<!-- verify mode=write -->
```bash
gctl ai llm-proxy create --name demo-paths --context-path /demo-paths \
  --target https://llm.example.com/v1 --model demo-model -o json > paths.json
PATHS_ID=$(jq -r .id paths.json)

# export warns on stderr: applying this manifest creates a second, Automation-managed object
gctl ai export --from-console llm-proxy "$PATHS_ID" --hrid demo-paths-gitops -f paths.yaml
gctl ai diff -f paths.yaml -o json > paths-diff.json || test $? = 10
jq -r '.items[] | "\(.action) \(.kind) \(.hrid)"' paths-diff.json      # create: a new object, not the console one
```

## Clean up

<!-- verify mode=write cleanup -->
```bash
gctl ai llm-proxy delete "$PATHS_ID" --dry-run -o json > plan.json
gctl ai llm-proxy delete "$PATHS_ID" --confirm "$(jq -r .confirmToken plan.json)" -o json | jq -r .status
```

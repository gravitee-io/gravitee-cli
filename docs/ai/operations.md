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

# Day-2 operations

Once AI APIs run, the daily questions are: is everything deployed and healthy, what happened to a call, how do I
stop something now, and does the environment still match what we keep in Git. This page answers each with gctl.

The examples create one LLM proxy and one small bundle (names start with `demo-`) and delete them at the end. The
`confirmed` helper is the one from the [walkthrough](standup.md#before-you-start).

**Lab walkthrough only.** The `confirmed` helper below skips the human approval step: it confirms every plan without
anyone reading it. Agents must not use or copy it; an agent shows the `--dry-run` plan to a person and runs
`--confirm <token>` only after approval (see [AGENTS.md](../../AGENTS.md)).

<!-- verify mode=write -->
```bash
confirmed() {
  "$@" --dry-run -o json > plan.json
  jq -r '"plan (\(.tier)): " + ([.items[] | "\(.action) \(.kind // "")"] | join(", "))' plan.json >&2
  "$@" --confirm "$(jq -r .confirmToken plan.json)" -o json
}
GATEWAY=http://localhost:8082
gctl ai llm-proxy create --name demo-ops --context-path /demo-ops \
  --target https://llm.example.com/v1 --model demo-model -o json > ops.json
OPS_ID=$(jq -r .id ops.json)
gctl ai llm-proxy deploy "$OPS_ID"
confirmed gctl ai deployable start "$OPS_ID" | jq -r .status
```

## Status and health

`ai status` lists every LLM, MCP and A2A proxy with its state and deployment state. `--not-deployed --exit-code`
turns it into a check for a monitor or a CI job: exit `10` when an API has changes that were never deployed.

<!-- verify -->
```bash
gctl ai status -o json | jq -r '.data[] | select(.name == "demo-ops") | "\(.name)  \(.state)  \(.deploymentState)"'
gctl ai status --type llm --not-deployed -o json | jq '.data | length'
```

`ai doctor` runs read-only checks over the whole stack: connectivity and versions, APIs not deployed, gateways that
have not reported since a deployment, FGA studios not deployed, authorization that fails open, PDP health and
principal sync, payload logging, keyless plans in front of user-based authorization, edge routes, and more. Each
failed check carries a remediation that is itself a gctl command. It exits `10` when an error-severity check fails
(`--strict`: a warning too), so it fits a scheduled job.

<!-- verify -->
```bash
gctl ai doctor --check AI-DEPLOY-001,AI-DEPLOY-003 --api "$OPS_ID"
gctl ai doctor -o json > doctor.json || test $? = 10
jq -r '.summary | "\(.pass) pass, \(.fail) fail, \(.skip) skip"' doctor.json
jq -r '.checks[] | select(.status == "fail") | "\(.id) \(.severity): \(.message)\n  fix: \(.remediation // "-")"' doctor.json
```

A check whose module is absent, or that the token may not read, is skipped, never failed.

## What happened to a call

Every call through the gateway is in the request logs, refused ones included. Logs are searched by API and time
window; headers and payloads are never in the list.

<!-- verify mode=write -->
```bash
curl -s -o /dev/null -w 'call without a key: %{http_code}\n' -X POST "$GATEWAY/demo-ops/chat/completions" \
  -H 'Content-Type: application/json' -d '{"model": "demo-model", "messages": [{"role": "user", "content": "hi"}]}'

# Logs are indexed within seconds; wait for the call to show up.
for i in $(seq 1 30); do
  gctl ai observe logs --api "$OPS_ID" --since 15m -o json > logs.json
  [ "$(jq '.data | length' logs.json)" -gt 0 ] && break; sleep 2
done
gctl ai observe logs --api "$OPS_ID" --since 15m
REQUEST_ID=$(jq -r '.data[0].requestId' logs.json)
gctl ai observe log get "$REQUEST_ID" --api "$OPS_ID" -o json | jq '{status, method, uri, errorKey}'
```

To explain one call, give `ai explain` the transaction id the gateway returned in the `X-Gravitee-Transaction-Id`
response header (or the `X-Gravitee-Request-Id`). It finds the request log (it polls for up to `--wait`, 15 s by
default, because logs are indexed a few seconds after the call), joins the GAPL authorization decisions of that
request, and prints the API, plan, application, status, error key, the decisions with their matched rules, a likely
cause and read-only next commands. Headers, bodies and the caller's identity are never part of it.

<!-- verify mode=write -->
```bash
TX=$(curl -s -o /dev/null -D - -X POST "$GATEWAY/demo-ops/chat/completions" \
  -H 'Content-Type: application/json' -d '{"model": "demo-model", "messages": [{"role": "user", "content": "hi"}]}' \
  | tr -d '\r' | awk -F': ' 'tolower($1) == "x-gravitee-transaction-id" {print $2}')
gctl ai explain "$TX" --wait 30s -o json > explain.json
jq -r '"\(.log.status) \(.log.errorKey // "-"): \(.likelyCause.text)"' explain.json
jq -r '.next[]' explain.json
```

The likely cause comes from a fixed table keyed on the error key and the decision (for example
`GATEWAY_PLAN_UNRESOLVABLE`: no plan accepted the credential; `FORBID`: an explicit forbid rule matched, named in
`authz.decisions[].matchedRules`; `NOT_APPLICABLE`: no policy applied). Its limits:

- verified on a self-hosted 4.14.3 stack; not yet verified on Gravitee Cloud;
- the environment log search covers HTTP, LLM and MCP proxies: A2A proxy requests are not in it on 4.14.3, so
  `ai explain` explains them from their authorization decision records (`"source": "decisions"`: no status, plan or
  application) and exits `5` only when there are none either;
- a transaction id shared by several requests explains the newest; `matches` and `otherRequestIds` name the others,
  each of which `ai explain <requestId>` explains;
- an id with no log after `--wait` exits `5` ("no log found within 15s"): the log may not be indexed yet, logging
  may be off on the API, or the call is older than the 30 days searched. It does not mean the call never happened;
- human-approval state is not joined (the approval record does not carry the request id);
- EL condition and plan-selection failures are not recorded in the log's warnings on 4.14, so a policy whose
  condition never matched (fail open) shows as a success with no error; the likely cause says so.

Other views of the same traffic:

- `gctl ai observe tokens --api <id> --since 7d --by model`: tokens and cost of an LLM proxy;
- `gctl ai observe decisions --api <id> --since 1h`: the authorization decisions of an FGA-enabled MCP proxy
  (subject, action, resource, outcome and the deciding policy);
- `gctl ai observe trace search --api <id> --since 1h`: traces, when tracing is on;
- `gctl ai observe analytics query`: the analytics behind the console's dashboards.

## Kill switches

Two levers stop traffic at once:

- **An API**: `gctl ai deployable stop <apiId>` makes the gateway stop serving it; `deployable start` serves it again.
- **An agent**: `gctl ai agent stop <agentId>` pulls every lever that applies to a catalog agent (pauses its gateway
  application's subscriptions, stops the A2A proxy in front of it, disables it at its provider);
  `gctl ai agent start` reverses it. See the [A2A walkthrough](standup.md#3-a2a-proxy-and-the-agent-kill-switch).

Both are dangerous and need a confirm token. A second stop sends nothing.

<!-- verify mode=write -->
```bash
confirmed gctl ai deployable stop "$OPS_ID" | jq -r .status
for i in $(seq 1 30); do
  code=$(curl -s -o /dev/null -w '%{http_code}' -X POST "$GATEWAY/demo-ops/chat/completions" -H 'Content-Type: application/json' -d '{}')
  [ "$code" = 404 ] && break; sleep 2
done
echo "after stop: $code"      # 404: the gateway no longer serves the API
test "$code" = 404
confirmed gctl ai deployable start "$OPS_ID" | jq -r .status
```

To cut off one consumer instead of everyone, pause its subscription: `gctl ai subscription pause <subId> --api <apiId>`
(`resume` to undo), or revoke its key with `gctl ai subscription key revoke`.

## Drift: does the environment match Git?

Keep the declarative bundle in Git and let a scheduled job compare it with the environment. `ai diff --exit-code`
exits `0` when they match and `10` when they differ; `-o json` lists every differing field as a JSON pointer, with
its value on each side (secrets masked).

<!-- verify mode=write -->
```bash
gctl ai bundle init --template llm-proxy --name demo-gitops > stack.yaml
gctl ai apply -f stack.yaml --dry-run -o json > stack-plan.json
gctl ai apply -f stack.yaml --confirm "$(jq -r .plan.confirmToken stack-plan.json)" > /dev/null
gctl ai diff -f stack.yaml --exit-code && echo "in sync"
```

Now someone edits the bundle (or the environment changes): the diff names the fields.

<!-- verify mode=write -->
```bash
sed 's/^\([[:space:]]*description:\).*/\1 Changed in review/' stack.yaml > stack-changed.yaml
gctl ai diff -f stack-changed.yaml --exit-code -o json > drift.json || echo "diff: exit $?"
jq -r '.items[] | select(.action != "noop") | .kind as $k | .hrid as $h | .diff[] | "\($k) \($h) \(.path): \(.from) -> \(.to)"' drift.json
```

The GitOps flow is: in review, `ai diff` (read only, safe on untrusted changes); after merge,
`ai apply --dry-run -o json` then `ai apply --confirm <token>`. A drift job runs `ai diff --exit-code` on a schedule
and alerts on `10`. Objects made by `apply` are read-only in the console, which keeps people from creating drift by
hand; see [Two creation paths](creation-paths.md).

## Clean up

<!-- verify mode=write cleanup -->
```bash
gctl ai delete -f stack.yaml --dry-run -o json > plan.json
gctl ai delete -f stack.yaml --confirm "$(jq -r .plan.confirmToken plan.json)" > /dev/null
```

<!-- verify mode=write cleanup -->
```bash
confirmed gctl ai llm-proxy delete "$OPS_ID" | jq -r .status
```

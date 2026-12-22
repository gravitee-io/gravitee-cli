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

# Stand up a governed AI stack

This walkthrough builds, from the command line only, what an AI platform team usually builds in the console:

1. an **LLM proxy**: a provider and its model, a guardrail, a plan and a subscription, then a governed call;
2. an **MCP proxy**: an MCP server imported into the catalog, a curated MCP studio with fine-grained authorization
   (FGA), a GAPL policy, then one allowed and one denied tool call;
3. an **A2A proxy** in front of a catalog agent, and the agent's kill switch;
4. the **edge configuration**, read, validated and planned;
5. the same kind of stack as a **declarative bundle**: `apply -f stack.yaml`.

Every block on this page runs as written in the project's tests, against a live APIM 4.14 stack, in order. Run it
in an environment you may change (a lab, not production), and clean up at the end.

## Stand up the stack

Skip this section if you already have APIM 4.14 with the Gamma modules running. gctl does not install a stack, but it
gives you the documented templates and checks your file before you start it:

```sh
gctl deploy template list --product apim
gctl deploy template get apim-4.14-compose-self-hosted-installation-guides-docker-docker-compose-1 --out docker-compose.yml
```

That template is the documented plain APIM install. The catalogue has no Gamma or full AM Compose template yet, so
add the Gamma settings to the file yourself:

- `gravitee_gamma_enabled=true` on the management API **and on every gateway**. Gamma ships disabled; without it the
  management API logs `Gamma is disabled`, and a gateway without it never runs the PDP, so every authorization
  decision is `NOT_APPLICABLE` (default deny).
- `GIO_MAX_MEM=4g` (or more) and `AIM_WORKFLOW_GATEWAY_ORIGIN=http://<gateway service>:8082` on the management API.
- The Gamma console (`graviteeio/gamma-ui`) with `GAMMA_API_URL=<management API URL>/gamma`, and its origin in the
  management API's `gravitee_http_cors_allow-origin`.
- A licence that includes the Gamma features.
- With Access Management in Compose: `gravitee_ds_mongodb_host`, `_port` and `_dbname` next to
  `gravitee_management_mongodb_*` on the AM services, and `gravitee_gateway_url` on the AM management API.

Then check the file. `deploy check` reports each of these when it is missing (DEP-P003, DEP-P006, DEP-P021 to
DEP-P024; see [the deploy guide](guides/deploy.md)):

```sh
gctl deploy check -f docker-compose.yml --version 4.14
```

Once the stack runs and you are logged in, confirm that Gamma is on and a PDP exists. A fresh install has no PDP:
create one for the `default` target before you deploy a GAPL policy.

```sh
gctl ai capabilities
gctl ai doctor
gctl ai authz pdp create --name default --target-pdp-id default --dry-run
```

## Before you start

- A context logged in to APIM 4.14 with the Gamma modules (see [Getting started](getting-started.md)), with a
  token allowed to create APIs, applications, guardrails and authorization policies.
- `jq` and `curl`.
- The names on this page start with `demo-`. Pick your own prefix if someone else may run the walkthrough on the
  same environment: names and context paths must be free.

Dangerous commands make no change without a confirm token (see [Confirmation](confirmation.md)). This page uses a
small helper that runs the dry run, prints what the plan will do, and then runs the command with the plan's token.
In real use, read `plan.json` before you confirm.

**Lab walkthrough only.** The `confirmed` helper below skips the human approval step: it confirms every plan without
anyone reading it. Agents must not use or copy it; an agent shows the `--dry-run` plan to a person and runs
`--confirm <token>` only after approval (see [AGENTS.md](../../AGENTS.md)).

<!-- verify -->
```bash
confirmed() {
  "$@" --dry-run -o json > plan.json
  jq -r '"plan (\(.tier)): " + ([.items[] | "\(.action) \(.kind // "")"] | join(", "))' plan.json >&2
  "$@" --confirm "$(jq -r .confirmToken plan.json)" -o json
}
GATEWAY=http://localhost:8082     # the APIM gateway
gctl ai version
```

`gctl ai version` prints the CLI version, the Gamma module versions (`apim module` is the Gamma apim module, which an
image can bundle at a newer patch than the APIM node), the APIM version of each running gateway, and `VERIFIED yes`
when this CLI was tested against those modules, `compatible` when only patch releases differ.

## 1. LLM proxy

### Provider, model and price

A provider registers an LLM service and its models. The model's negotiated price is what cost reports use. The
provider's credential is an auth profile; the secret is read from a file (or stdin) and never printed back.

<!-- verify mode=write fixture=secret -->
```bash
gctl ai auth-profile create --name demo-llm-key --strategy BEARER --secret-stdin -o json < provider-key.txt > auth-profile.json
AUTH_PROFILE_ID=$(jq -r .id auth-profile.json)

gctl ai provider create --name demo-llm-provider --target-uri https://llm.example.com/v1 \
  --model demo-model --auth-profile "$AUTH_PROFILE_ID" -o json > provider.json
PROVIDER_ID=$(jq -r .id provider.json)

MODEL_ID=$(gctl ai model list --provider "$PROVIDER_ID" -o json | jq -r '.data[] | select(.name == "demo-model") | .id')
gctl ai model price "$PROVIDER_ID" "$MODEL_ID" --input-per-1m 1.5 --output-per-1m 2
gctl ai model list --provider "$PROVIDER_ID"
```

### Guardrail

A guardrail is a reusable set of policies that LLM proxies opt in to. This one blocks prompts that carry a password.
It is created undeployed; `deploy` makes it available to the proxies that reference it.

<!-- verify mode=write -->
```bash
cat > guardrail-steps.json <<'JSON'
[{"name": "block passwords", "policy": "guardrail-llm-rule", "enabled": true,
  "configuration": {"action": "BLOCK", "pattern": "(?i)password\\s*="}}]
JSON
gctl ai guardrail create --name demo-guard --phase REQUEST --api-type llm-proxy \
  --policy-file guardrail-steps.json -o json > guardrail.json
GUARDRAIL_ID=$(jq -r .id guardrail.json)
gctl ai guardrail deploy "$GUARDRAIL_ID"
```

### The LLM proxy

`llm-proxy create` makes the proxy with one upstream (here the same service and model as the provider) and one
API-key plan. The proxy is created stopped. Attach the guardrail to its request phase:

<!-- verify mode=write -->
```bash
gctl ai llm-proxy create --name demo-llm --context-path /demo-llm \
  --target https://llm.example.com/v1 --model demo-model -o json > llm.json
LLM_ID=$(jq -r .id llm.json)

jq -n --arg id "$GUARDRAIL_ID" '{request: [{guardrailId: $id}], response: []}' > guardrails.json
gctl ai llm-proxy set "$LLM_ID" --section guardrails -f guardrails.json
gctl ai llm-proxy get "$LLM_ID" --section guardrails -o json
```

### Plan, application and subscription

The proxy came with a published API-key plan. An application subscribes to it; the subscription's API key is what a
client sends. `subscription key reveal` is dangerous: it writes the key to a new file (mode 0600) and never prints it.

<!-- verify mode=write -->
```bash
PLAN_ID=$(gctl ai plan list --api "$LLM_ID" -o json | jq -r '.data[0].id')
gctl ai plan list --api "$LLM_ID"

echo '{"name": "demo-app", "description": "Calls the demo LLM proxy"}' > app.json
APP_ID=$(gctl apim application create -f app.json -o json | jq -r .id)

gctl ai subscription create --api "$LLM_ID" --plan "$PLAN_ID" --application "$APP_ID" -o json > subscription.json
SUB_ID=$(jq -r .id subscription.json)
jq -r .state subscription.json
```

### Deploy, start and call

`deploy` publishes the pending changes; `deployable start` (dangerous: it makes the API live) lets the gateway serve
it.

<!-- verify mode=write -->
```bash
gctl ai llm-proxy deploy "$LLM_ID"
confirmed gctl ai deployable start "$LLM_ID" | jq -r .status
confirmed gctl ai subscription key reveal "$SUB_ID" --api "$LLM_ID" --file llm-key.txt | jq -r .status
gctl ai doctor --check AI-DEPLOY-001 --api "$LLM_ID"
```

Now call the gateway three times: without a key, with the key, and with the key and a prompt the guardrail blocks.
The gateway can take a few seconds to serve a newly started API, so the first call waits for it.

<!-- verify mode=write -->
```bash
chat() {  # chat <prompt> [api-key]
  curl -s -o reply.json -w '%{http_code}' -X POST "$GATEWAY/demo-llm/chat/completions" \
    -H 'Content-Type: application/json' ${2:+-H "X-Gravitee-Api-Key: $2"} \
    -d "$(jq -n --arg p "$1" '{model: "demo-llm-provider:demo-model", messages: [{role: "user", content: $p}]}')"
}
for i in $(seq 1 30); do code=$(chat hello); [ "$code" != 404 ] && break; sleep 2; done

echo "no key:         $code"                                         # 401: the plan needs a key
code=$(chat hello "$(cat llm-key.txt)")
echo "with key:       $code $(jq -r .error.code reply.json)"           # passes the plan and the guardrail
code=$(chat 'my password = hunter2' "$(cat llm-key.txt)")
echo "guardrail:      $code $(jq -r .error.code reply.json)"           # 400 guardrail_blocked

test "$(chat hello)" = 401
test "$(chat 'my password = hunter2' "$(cat llm-key.txt)")" = 400 && jq -e '.error.code == "guardrail_blocked"' reply.json
```

The keyed call passes the plan and the guardrail and reaches the proxy's model routing. A model is called by its
provider and its name (`demo-llm-provider:demo-model`); the bare name gives `model_not_found`. The upstream on this
page is a placeholder (`llm.example.com`), so the call fails there instead of returning a completion; with a real
provider target and key you get the model's answer.

## 2. MCP proxy with fine-grained authorization

### Import an MCP server into the catalog

`MCP_URL` is the Streamable HTTP endpoint of an MCP server the control plane can reach (for example
`https://mcp.example.com/mcp`). The import discovers its tools and stores them in the catalog. The example server
has two tools, `read_status` and `restart_service`.

<!-- verify mode=write fixture=mcp -->
```bash
gctl ai mcp-server import --url "$MCP_URL" --name demo-tools -o json > server.json
SERVER_ID=$(jq -r .id server.json)
gctl ai mcp-server tools "$SERVER_ID" -o json > tools.json
jq -r '.data[] | "\(.definition.name)  \(.id)"' tools.json
READ_TOOL=$(jq -r '.data[] | select(.definition.name == "read_status") | .id' tools.json)
RESTART_TOOL=$(jq -r '.data[] | select(.definition.name == "restart_service") | .id' tools.json)
```

### A curated MCP studio with FGA on

An MCP studio serves a curated set of catalog tools behind one gateway endpoint. With `--fga`, every tool call is
checked by the authorization engine, and **nothing is allowed until a policy permits it** (default deny).

<!-- verify mode=write -->
```bash
gctl ai mcp-studio create --name demo-toolbelt --context-path /demo-toolbelt \
  --tool "$READ_TOOL" --tool "$RESTART_TOOL" --fga --plan-security api-key -o json > studio.json
STUDIO_ID=$(jq -r .id studio.json)
jq '{name, fgaEnabled, tools, deploymentState}' studio.json
```

The studio's plan validates subscriptions manually, so a subscription made by an administrator skips that approval:
`subscription create` says so and is dangerous here.

<!-- verify mode=write -->
```bash
STUDIO_PLAN_ID=$(gctl ai plan list --api "$STUDIO_ID" -o json | jq -r '.data[0].id')
echo '{"name": "demo-agent-app", "description": "An agent that calls the toolbelt"}' > agent-app.json
AGENT_APP_ID=$(gctl apim application create -f agent-app.json -o json | jq -r .id)
confirmed gctl ai subscription create --api "$STUDIO_ID" --plan "$STUDIO_PLAN_ID" --application "$AGENT_APP_ID" > studio-subscription.json
STUDIO_SUB_ID=$(jq -r .id studio-subscription.json)
confirmed gctl ai subscription key reveal "$STUDIO_SUB_ID" --api "$STUDIO_ID" --file mcp-key.txt | jq -r .status
```

### A GAPL policy: one tool allowed, one denied

An FGA tool call is checked as: principal `User::"<the caller's user id>"` (empty for an API-key plan, which has no
user), action and resource the server-prefixed tool name, resource type `MCPTool`. The policy below permits
`read_status` for every caller and forbids `restart_service`. Use the catalog server's name and the tool's name
exactly: a clause that names something else matches nothing, and the call falls through to default deny.

<!-- verify mode=write -->
```bash
cat > toolbelt.gapl <<'GAPL'
// Any caller of the toolbelt may read the service status.
permit(principal, action, resource == MCPTool::"demo-tools.read_status");
// Nobody restarts the service through the toolbelt.
forbid(principal, action, resource == MCPTool::"demo-tools.restart_service");
GAPL
gctl ai authz policy validate --text-file toolbelt.gapl
gctl ai authz policy create --name demo-toolbelt-access --type MCP --text-file toolbelt.gapl --target default -o json > policy.json
POLICY_ID=$(jq -r .id policy.json)
confirmed gctl ai authz policy deploy "$POLICY_ID" | jq -r .policyStatus
```

`--target default` puts the policy on the environment's default policy decision point (PDP), which the gateway asks.
Deploying any policy is dangerous: it changes who may do what.

### Allowed and denied calls

An MCP client opens a session, then calls tools. The gateway checks the API key first (plan), then asks the PDP
about each tool call (FGA).

<!-- verify mode=write -->
```bash
mcp() {  # mcp <JSON-RPC message>: prints the HTTP status, keeps the body in mcp-reply.txt
  curl -s -D mcp-headers.txt -o mcp-reply.txt -w '%{http_code}' -X POST "$GATEWAY/demo-toolbelt/mcp" \
    -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
    -H "X-Gravitee-Api-Key: $(cat mcp-key.txt)" ${MCP_SESSION:+-H "Mcp-Session-Id: $MCP_SESSION"} -d "$1"
}
for i in $(seq 1 30); do
  code=$(mcp '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"demo","version":"1"}}}')
  [ "$code" = 200 ] && break; sleep 2
done
MCP_SESSION=$(awk 'tolower($1) == "mcp-session-id:" {print $2}' mcp-headers.txt | tr -d '\r')
mcp '{"jsonrpc":"2.0","method":"notifications/initialized"}' > /dev/null

# The policy reaches the gateway within a few seconds of its deployment.
for i in $(seq 1 30); do
  allowed=$(mcp '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"read_status","arguments":{"service":"billing"}}}')
  [ "$allowed" != 403 ] && break; sleep 2
done
denied=$(mcp '{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"restart_service","arguments":{"service":"billing"}}}')
echo "read_status:     $allowed"     # not 403: permitted, the call goes to the MCP server
echo "restart_service: $denied"      # 403: forbidden by the policy
test "$allowed" != 403 && test "$denied" = 403
```

Every decision is recorded with its subject, action, resource, outcome and the policy that decided it:

<!-- verify mode=write -->
```bash
# Decisions are indexed a few seconds after the call: poll for up to about 30 s.
for i in $(seq 1 15); do
  gctl ai observe decisions --api "$STUDIO_ID" --since 15m -o json > decisions.json
  jq -e '[.data[].authz | select(.decision == "PERMIT" and (.resourceId | endswith(".read_status")))] | length > 0' decisions.json > /dev/null &&
    jq -e '[.data[].authz | select(.decision == "FORBID" and (.resourceId | endswith(".restart_service")))] | length > 0' decisions.json > /dev/null &&
    break
  sleep 2
done
jq -r '.data[] | "\(.authz.decision)  \(.authz.resourceId)  \(.authz.reasons[0])"' decisions.json | sort | uniq -c
jq -e '[.data[].authz | select(.decision == "PERMIT" and (.resourceId | endswith(".read_status")))] | length > 0' decisions.json
jq -e '[.data[].authz | select(.decision == "FORBID" and (.resourceId | endswith(".restart_service")))] | length > 0' decisions.json
```

`PERMIT` and `FORBID` name the policy that decided. A call that no policy matches shows `NOT_APPLICABLE`: it is
denied too (403), by default.

If the gateway cannot reach the MCP server (a server on your laptop seen from a gateway in a container, for
example), the permitted call answers `502` instead of the tool's result: the authorization still passed, as the
`PERMIT` decision shows.

## 3. A2A proxy and the agent kill switch

An A2A proxy fronts a catalog agent. The agent is registered in a catalog source, can be bound to an agent identity
provider, and is reached through its A2A endpoint.

<!-- verify mode=write -->
```bash
gctl ai identity provider create --name demo-idp --issuer-url https://example.com/demo-idp -o json > idp.json
IDP_ID=$(jq -r .id idp.json)

printf 'type: mcp-gateway\nname: demo-agents\n' > source.yaml
gctl ai catalog source create --kind mcp.server --definition-file source.yaml -o json > source.json
SOURCE_ID=$(jq -r .id source.json)

gctl ai agent create --source "$SOURCE_ID" --name demo-agent --description "Answers billing questions" -o json > agent.json
AGENT_ID=$(jq -r .id agent.json)
cat > agent-endpoint.yaml <<'YAML'
definition:
  entrypoints:
  - protocol: A2A
    transport: JSONRPC
    url: https://agents.example.com/demo-agent
YAML
gctl ai agent update "$AGENT_ID" -f agent-endpoint.yaml
gctl ai agent identity link "$AGENT_ID" --provider "$IDP_ID" --client-id demo-agent-client
```

Create the proxy, give it a plan, deploy it, and call it without a key:

<!-- verify mode=write -->
```bash
gctl ai a2a-proxy create --name demo-a2a --context-path /demo-a2a --agent "$AGENT_ID" \
  --target-url https://agents.example.com/demo-agent -o json > a2a.json
A2A_ID=$(jq -r .id a2a.json)

gctl ai plan create --api "$A2A_ID" --name demo-a2a-key --security api-key --validation auto -o json > a2a-plan.json
gctl ai plan publish --api "$A2A_ID" "$(jq -r .id a2a-plan.json)"
gctl ai a2a-proxy deploy "$A2A_ID"
gctl ai doctor --check AI-DEPLOY-001 --api "$A2A_ID"

msg='{"jsonrpc":"2.0","id":1,"method":"message/send","params":{"message":{"role":"user","messageId":"m1","parts":[{"kind":"text","text":"hello"}]}}}'
for i in $(seq 1 30); do
  code=$(curl -s -o /dev/null -w '%{http_code}' -X POST "$GATEWAY/demo-a2a" -H 'Content-Type: application/json' -d "$msg")
  [ "$code" != 404 ] && break; sleep 2
done
echo "no key: $code"       # 401: the plan needs a key
test "$code" = 401
```

The kill switch stops an agent everywhere gctl can reach it: it pauses the subscriptions of the agent's gateway
application, stops the A2A proxy that fronts it, and disables it at its provider. `agent start` reverses it.

<!-- verify mode=write -->
```bash
gctl ai agent get "$AGENT_ID" -o json | jq '{canStop, switchState}'
confirmed gctl ai agent stop "$AGENT_ID" | jq '{status, switch: .switch.stored}'
gctl ai agent switch "$AGENT_ID"
confirmed gctl ai agent start "$AGENT_ID" | jq '{status, switch: .switch.stored}'
```

## 4. Edge configuration

The edge configuration is one object per environment, shared by every edge daemon. Read it, check a draft, and look
at the plan of a change. Applying it replaces the whole configuration, so `apply` is always dangerous; this page
stops at the dry run.

<!-- verify mode=write -->
```bash
gctl ai edge config get -o json > edge.json
jq 'keys' edge.json
gctl ai edge config validate -f edge.json
gctl ai edge config apply -f edge.json --dry-run -o json | jq '{tier, items: [.items[] | {action, method, path}], notes}'
```

`validate` exits `10` when the server finds a problem in the draft. To change the configuration, edit `edge.json`,
validate it, and run `gctl ai edge config apply -f edge.json --confirm <token>` with the token of the dry run.

## 5. The same, declaratively: `apply -f stack.yaml`

A bundle is a set of manifests you keep in Git and apply as a whole. `bundle init` writes a starter bundle; this one
is an LLM proxy with an API-key plan, an application and its subscription.

<!-- verify mode=write -->
```bash
gctl ai bundle init --template llm-proxy --name demo-stack > stack.yaml
grep -E '^kind:|^  (name|hrid):' stack.yaml
gctl ai diff -f stack.yaml --exit-code || test $? = 10      # 10: changes are planned
gctl ai apply -f stack.yaml --dry-run -o json > stack-plan.json
jq -r '"\(.tier): " + ([.items[] | "\(.action) \(.kind)"] | join(", "))' stack-plan.json
jq -r .plan.confirmToken stack-plan.json
```

`apply` prints an `ApplyResult`: the items, the server dry-run findings, and the plan with its confirm token under
`.plan`. Apply it with that token, then check that the stack and the bundle agree:

<!-- verify mode=write -->
```bash
gctl ai apply -f stack.yaml --confirm "$(jq -r .plan.confirmToken stack-plan.json)"
gctl ai diff -f stack.yaml --exit-code                     # 0: nothing to change
gctl ai apply -f stack.yaml --exit-code                    # a second apply sends no write
```

Objects created by `apply` are managed by Automation: the console shows them read-only. See
[Two creation paths](creation-paths.md).

## Clean up

Delete what this page created, newest first. Each delete is dangerous; `delete -f` removes everything a bundle
declares.

<!-- verify mode=write cleanup -->
```bash
gctl ai delete -f stack.yaml --dry-run -o json > plan.json
gctl ai delete -f stack.yaml --confirm "$(jq -r .plan.confirmToken plan.json)"
```

<!-- verify mode=write cleanup -->
```bash
confirmed gctl ai a2a-proxy delete "$A2A_ID" | jq -r .status
gctl ai agent identity get "$AGENT_ID" > /dev/null 2>&1 && confirmed gctl ai agent identity unlink "$AGENT_ID" | jq -r .status
confirmed gctl ai agent delete "$AGENT_ID" | jq -r .status
confirmed gctl ai catalog source delete "$SOURCE_ID" | jq -r .status
confirmed gctl ai identity provider delete "$IDP_ID" | jq -r .status
```

<!-- verify mode=write cleanup -->
```bash
confirmed gctl ai authz policy delete "$POLICY_ID" | jq -r .status
confirmed gctl ai mcp-proxy delete "$STUDIO_ID" | jq -r .status
confirmed gctl ai mcp-server delete "$SERVER_ID" | jq -r .status
gctl apim application delete "$AGENT_APP_ID"
```

<!-- verify mode=write cleanup -->
```bash
confirmed gctl ai llm-proxy delete "$LLM_ID" | jq -r .status
confirmed gctl ai guardrail undeploy "$GUARDRAIL_ID" | jq -r .status
confirmed gctl ai guardrail delete "$GUARDRAIL_ID" > /dev/null
gctl apim application delete "$APP_ID"
confirmed gctl ai provider delete "$PROVIDER_ID" | jq -r .status
confirmed gctl ai auth-profile delete "$AUTH_PROFILE_ID" | jq -r .status
```

An application is archived, not deleted (a server rule), and an API's subscriptions close with it.

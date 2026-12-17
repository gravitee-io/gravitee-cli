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

# Getting started with `gctl ai`

`gctl ai` drives the Gamma modules of APIM 4.14 (AI proxies, catalog, authorization, guardrails, approvals, edge,
observability, ESM, developer portal) with the same login as `gctl apim`. Install gctl as described in the
[main README](../../README.md#install).

## 1. Get a Personal Access Token

gctl authenticates with a Personal Access Token (PAT). Create one in the console (your avatar → **Personal access
tokens**) for a user whose role allows what you intend to do. For automation and AI agents, use a dedicated service
account with the least privilege it needs: see [Least privilege](#least-privilege-for-agents) below.

Keep the token in a file only you can read, or in your secret manager, and pass it on stdin. A token given with
`--token` is visible in the process list.

## 2. Log in and pick a context

A context holds a control plane URL, its token and the organization and environment to use. `gctl login apim`
creates or updates one and makes it current.

<!-- verify fixture=pat -->
```bash
gctl login apim --url http://localhost:8083 --context local --token-stdin < pat.txt
gctl context list
gctl context current
```

With several contexts, switch with `gctl context use <name>`, or name the context on each command with
`--context <name>`. Scripts and agents should always pass `--context`: the current context is shared state that
another terminal can change. `gctl login` makes the context it saves current and says so on stderr when that moves
the current context away from another one; `gctl login apim ... --no-use` saves the context without switching.

`--org` and `--env` override the organization and environment of the context for one command. The environment
variables `GCTL_APIM_URL`, `GCTL_APIM_TOKEN`, `GCTL_ORG` and `GCTL_ENV` bypass the config file entirely, and
`GCTL_ORG`/`GCTL_ENV` win over `--org`/`--env`. They are meant for CI jobs that have no config file; do not leave them
set in an interactive shell or an agent's environment.

## 3. First commands

<!-- verify -->
```bash
gctl ai version
gctl ai capabilities -o json | jq '{verified, licensedFeatures, groups: [.groups[] | select(.available) | .group]}'
gctl ai status --type llm --not-deployed
gctl ai doctor --list-checks -o json | jq -r '.checks[] | "\(.id)  \(.severity)  \(.title)"'
```

- `ai version` prints the CLI, APIM and module versions and whether this CLI was verified against them.
- `ai capabilities` tells you which modules are present, which licensed features are on, and which command groups
  are available on this server.
- `ai status` lists every LLM, MCP and A2A proxy with its deployment state.
- `ai doctor` runs read-only health and governance checks; it exits `10` when an error-severity check fails. See
  [Day-2 operations](operations.md).

Every command can print JSON (`-o json`) or YAML (`-o yaml`). Use JSON in scripts; the table output is for people
and may change. To list every command with its flags, tier and read-only availability:

<!-- verify -->
```bash
gctl commands --json --prefix ai | jq 'length'
gctl commands --json --prefix "ai llm-proxy" | jq -r '.[] | "\(.path)  \(.tier)"'
```

The full list is also in the generated [command reference](reference/README.md).

## 4. Protected contexts

Mark a production context as protected. On a protected context every `gctl ai` write, not only the dangerous ones,
needs a confirm token from a dry run, so nothing changes by accident:

```yaml
# ~/.gctl/config.yaml
contexts:
  prod:
    protected: true
    # url, token, org, env as written by gctl login
```

`GCTL_PROTECTED=1` protects whatever context a process uses, for example in a CI job or an agent's shell. Without a
token, a write exits `2`, sends nothing, and puts the plan and its token in the error envelope:

<!-- verify mode=write exit=2 -->
```bash
echo '[{"name": "block passwords", "policy": "guardrail-llm-rule", "enabled": true, "configuration": {"action": "BLOCK", "pattern": "password"}}]' > steps.json
GCTL_PROTECTED=1 gctl ai guardrail create --name demo-protected --phase REQUEST --api-type llm-proxy \
  --policy-file steps.json -o json 2> refused.json || { code=$?; jq '.error | {code, exitCode, message, reason: .details.reason}' refused.json; exit $code; }
```

To go ahead, review `error.details.plan` and re-run the command with `--confirm <token>`. See
[Confirmation](confirmation.md) for what the token binds.

## Least privilege for agents

The token's server-side role is the real security boundary. gctl's own controls (`gctl-ro`, tiers, confirmations)
prevent mistakes; they cannot stop a process that holds a write-capable token and a shell. For an agent:

1. Create a **service account** in the console (Organization → Users), dedicated to that agent.
2. Give it a role with **read permissions only** (Organization → Roles: create an environment role, for example
   `AI_READONLY`, and tick Read on the permissions the agent needs, nothing else). The built-in environment role
   `USER` is not read-only: it can create, change and delete applications and decide approvals.
3. Create its PAT, log the agent in with it, and give the agent `gctl-ro`, the read-only binary.

What a low-privilege token can and cannot read was measured on APIM 4.14.3 with a user holding only the built-in
default roles (organization `USER`, environment `USER`):

| Result with the default `USER` roles | Commands |
|---|---|
| Allowed | `ai status`, `ai version`, `ai capabilities`, `ai doctor` (checks it may not read are skipped), `ai llm-proxy list`, `ai mcp-proxy list`, `ai a2a-proxy list`, `ai guardrail list`, `ai application list`, `ai approval list`, `ai edge api list`, `ai portal list`, `ai observe capabilities`, `ai observe metric list`, `ai observe filter list` |
| Refused (exit `4`) | the module surfaces that need their own permissions: `ai provider list`, `ai model list`, `ai auth-profile list`, `ai credential list`, `ai mcp-server list`, `ai agent list`, `ai catalog … list`, `ai authz …`, `ai identity …`, `ai edge config get`, `ai platform am get`, `ai observe dashboard list`, `ai esm connection list`, `ai workflow-tool list` |
| Refused writes (exit `4`, nothing created) | `ai guardrail create`, `ai llm-proxy create`, `ai identity provider create` |

`gctl-ro` does not carry the read commands that the API serves as a `POST` its guard does not admit: `ai observe logs`,
`decisions`, `trace search`, `analytics query`, `tokens` and `filter resolve`, the `ai esm` explorer reads (`broker`,
`cluster`, `consumer-group` and `topic` describe and list) and `ai workflow-tool validate`. In `gctl-ro` they are unknown
commands (exit `2`), and `gctl commands --json` shows `availableInReadOnly: false` for them. Run those with `gctl`; the
read-only role still bounds what the token may do.

So an agent that must read providers, the catalog, authorization or observability needs a custom role with Read on
those permissions. Check what your role allows by running the agent's read commands with its token: a refused one
exits `4` and its error envelope says so.

The recipe below creates a token for an existing service account (`AGENT_USER_ID`, from `gctl apim user list`),
logs a second context in with it, and checks it: `gctl-ro` reads work, a refused read exits `4`.

<!-- verify mode=write fixture=user -->
```bash
# Minting a token for another user is dangerous: its holder acts as that user. Review the plan, then confirm.
gctl apim user token create "$AGENT_USER_ID" --name demo-agent --token-file agent.token --dry-run -o json > plan.json
jq -r '.notes[]' plan.json
gctl apim user token create "$AGENT_USER_ID" --name demo-agent --token-file agent.token \
  --confirm "$(jq -r .confirmToken plan.json)" -o json | jq -r .status
gctl login apim --url http://localhost:8083 --context agent-ro --token-stdin < agent.token
rm agent.token
gctl context use local

gctl-ro --context agent-ro ai status --type llm > /dev/null && echo "status: allowed"
gctl-ro --context agent-ro ai provider list -o json 2> refused.json || echo "provider list: exit $? ($(jq -r .error.code refused.json))"
```

The token is written to a new file with mode `0600` and never printed; `login --token-stdin` reads it without
echoing it.

### Revoking an agent's access

Revoke the agent's tokens, then delete the service account. Disabling a user does not revoke access: delete it.
APIM refuses to delete a user who is the primary owner of an API or an application, so transfer that ownership first
(`gctl ai deployable transfer-ownership` for an AI API). Deleting an application closes its subscriptions and revokes
their API keys.

<!-- verify mode=write cleanup -->
```bash
TOKEN_ID=$(gctl --context local apim user token list "$AGENT_USER_ID" -o json | jq -r '.[] | select(.name == "demo-agent") | .id')
gctl --context local apim user token delete "$AGENT_USER_ID" "$TOKEN_ID" --dry-run -o json > plan.json
gctl --context local apim user token delete "$AGENT_USER_ID" "$TOKEN_ID" --confirm "$(jq -r .confirmToken plan.json)" -o json | jq -r .status
gctl context delete agent-ro
```

`gctl apim user delete <userId>` then removes the account.

## Using gctl with Gravitee Cloud

A Gravitee Cloud control plane accepts the same Personal Access Tokens, with the permissions of the user who created
them, and serves the same APIs as a self-hosted one, so `gctl ai` works the same way. Log in with your Cloud
management URL and your real organization and environment ids (Cloud does not use `DEFAULT`; take them from the
console URL):

```bash
gctl login apim --url https://<your-cloud-management-host> --org <orgId> --env <envId> --context cloud --token-stdin < cloud-pat.txt
gctl --context cloud ai version
```

Use a least-privilege service account for agents, as above. Hybrid gateways that you run yourself are placed with
sharding tags (`gctl apim tag create`, `gctl apim api set-tags`) and observed with `gctl apim instance list`.

Cloud compatibility is confirmed by API parity (same tokens, same APIs); this CLI has not yet been run end to end
against a Cloud tenant.

## Next

- [Confirmation](confirmation.md): tiers, dry runs and confirm tokens.
- [Stand up a governed AI stack](standup.md): providers, LLM, MCP and A2A proxies, policies, a bundle.
- [Day-2 operations](operations.md): doctor, status, observe, kill switch, drift.
- [Security notes](security.md) and, for agents, [the agent contract](agent-contract.md).

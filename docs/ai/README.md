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

# `gctl ai` - Gravitee Gamma and AI from the command line

`gctl ai` covers the Gamma modules of APIM 4.14: AI proxies (LLM, MCP, A2A), providers and models, the AI catalog,
agent identity, GAPL authorization, guardrails, human-in-the-loop approvals, the edge module, credentials,
observability, ESM and the developer portal. It is built for humans, scripts and AI agents alike: every command has a
stable exit code, a machine-readable error, and redacted output.

## Guides

| Guide | For |
|---|---|
| [Getting started](getting-started.md) | Install, log in, contexts, protected contexts, a least-privilege token, Gravitee Cloud |
| [Confirmation](confirmation.md) | Tiers, `--dry-run`, confirm tokens and what they bind |
| [Stand up a governed AI stack](standup.md) | Provider → model → LLM proxy → plan → governed call; MCP server → MCP studio → GAPL policy → allowed and denied call; A2A and the kill switch; edge configuration; `apply -f stack.yaml` |
| [Day-2 operations](operations.md) | `doctor`, `status`, `observe`, kill switches, drift with `diff` |
| [Two creation paths](creation-paths.md) | `apply`-managed objects versus console and imperative ones |
| [Security notes](security.md) | Redaction, `gctl-ro`, confirm tokens, GitOps, revoking access |
| [Agent contract](agent-contract.md) | Exit codes, envelopes, discovery, the dry-run/confirm flow, for scripts and agents |
| [Command reference](reference/README.md) | Every `gctl ai` and `gctl deploy` command, generated from `gctl commands --json` |
| [Deployment templates](guides/deploy.md) | `gctl deploy`: the documented Docker Compose and Helm templates, and a linter for your files |

For AI agents: [`AGENTS.md`](../../AGENTS.md) at the repository root and the packaged skill
[`skill/SKILL.md`](skill/SKILL.md).

## Start here

<!-- verify -->
```bash
gctl ai version                    # CLI, APIM and module versions
gctl ai capabilities -o json > /dev/null && echo "capabilities: ok"
gctl ai status --type mcp          # every MCP proxy and its deployment state
gctl commands --tier dangerous --prefix "ai agent"
```

`gctl ai doctor` runs read-only health and governance checks and exits `10` when an error-severity check fails; every
failed check carries a remediation command.

## Output and exit codes

- `-o table` (default), `-o json`, `-o yaml`, `-o id`. `GCTL_OUTPUT` sets the default.
- Secrets are redacted in every format. A redacted value prints as `********`.
- With `-o json` or `-o yaml`, an error is a JSON or YAML envelope on stderr (`code`, `exitCode`, `message`, `hint`,
  `retryable`, `details`). Server text appears only in `serverMessage`.
- Exit codes `0`-`10` are stable: see the [agent contract](agent-contract.md#3-exit-codes).

## Control plane outages and resynchronisation

What "the control plane" means depends on how the gateway gets its configuration:

- **Repository-direct (for example a Docker Compose stack whose gateway reads MongoDB):** the gateway's
  `repositories.management.type` is `mongodb`. The gateway reads APIs, plans, subscriptions and keys straight from MongoDB on a sync loop (every 5
  seconds by default, `services.sync.delay`) and writes its heartbeat there (`services.heartbeat.delay`, also 5
  seconds). The Management API only writes to MongoDB; the gateway never calls it. **Stopping the Management API
  alone is not a control plane outage for the gateway**: traffic and sync carry on, you only lose the ability to
  change things. The control plane the gateway depends on is the MongoDB it reads.
- **Hybrid:** the gateway syncs through a bridge or a Gravitee Cloud connection instead of a database. That
  connection is its control plane.

To test an outage on a lab stack you own, cut the gateway off that source (for repository-direct, stop or isolate the
MongoDB service of your Compose project), send traffic, then restore it. Check first which other features use the same
database: when the rate-limit repository is MongoDB too (`repositories.ratelimit.type`), rate-limit and quota
policies are affected while it is down. While the database is down, the Management API (and so `gctl apim` and `gctl ai`) usually
cannot answer either; observe the data plane with plain requests to the gateway and its logs.

After the source is back:

```bash
gctl apim instance list                       # each gateway's last heartbeat moves again
gctl ai doctor --check AI-GW-001,AI-DEPLOY-001,AI-DEPLOY-003
gctl apim api deployments <apiId>             # deployment history: nothing lost, nothing recorded twice
```

`AI-DEPLOY-003` (warning) reports an AI API whose latest deployment, older than one minute, is newer than the last
heartbeat of a running gateway. APIM does not expose which revision each gateway runs, so the check compares
heartbeat and deployment times: it tells you which gateway has not reported since a deployment, not which revision it
serves. `AI-DEPLOY-001` reports APIs whose latest changes were never deployed. `AI-GW-001` (warning) reports a running
gateway with no heartbeat in the last minute, or in state `UNKNOWN`. While the Management API itself cannot answer,
`AI-CONN-001` fails and `gctl ai doctor` exits `9` (retryable) instead of skipping every check.

## Features that are not released

Commands for Gamma features that are not released yet are hidden: they are not in `--help`, not in `gctl-ro`, and not
part of the supported surface. `gctl commands --json --include-hidden` lists them with `"stub": true`; they exit `8`.

## Edge cases worth knowing

- `identity am-agent set-credential --kind jwks|spiffe` needs an explicit `"enabled"`: the API disables the
  credential when the field is missing, so the CLI refuses such a file.
- AIM has no route to delete a trust domain: `identity trust-domain create` adds a trust anchor that only the AM
  console can remove, so it is dangerous and needs `--confirm <token>` from `--dry-run`.
- `platform am test -f <file>` without `--token-stdin` makes the server use the stored, environment-wide AM
  access token, so the file may only name the stored `baseUrl` (or omit it); any other URL exits `2` before a
  request. To test a new AM URL, pass its token with `--token-stdin`. It exits `10` when AM refuses the connection.
- `edge config apply` refuses a change to `gatewayUrl` or `reactorUrl` (they lock after the first save) and always
  validates the proxy section first; `signInCallbackPort` is saved only with `--section urls`.

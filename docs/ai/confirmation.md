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

# Tiers, dry runs and confirmation

Every `gctl ai` command has a **tier**, shown by `gctl commands --json` as `tier` and `maxTier`:

| Tier | Meaning | Runs without a token |
|---|---|---|
| `read` | Never changes anything | Always |
| `write` | Creates or changes something that can be changed back | Yes, except on a protected context |
| `dangerous` | Deletes, replaces a credential or a singleton setting, widens access, or makes something live | Never |

Some write commands escalate to dangerous at run time, from what the change does: a keyless plan, a subscription
that skips a manual approval, a credential sent to a new host, a new issuer on an identity provider, a GAPL policy
deployment, a security step removed from a flow. `maxTier` is the highest tier a command can reach; the plan of a
run says which tier this run has and why.

<!-- verify -->
```bash
gctl commands --json --prefix ai | jq -r '[.[] | select(.tier == "write" and .maxTier == "dangerous") | .path] | length'
gctl commands --json --prefix "ai subscription create" | jq '.[0] | {tier, maxTier, dryRun, idempotent}'
```

## The confirmation flow

Write and dangerous commands take `--dry-run`: it prints the **plan** (the calls the command would make, digests of
the before-state and of each request body, notes) and a **confirm token**, and changes nothing. Running the same
command with `--confirm <token>` carries it out, provided nothing in the plan changed meanwhile.

The examples below use a guardrail; any write or dangerous command works the same way.

<!-- verify mode=write -->
```bash
echo '[{"name": "block passwords", "policy": "guardrail-llm-rule", "enabled": true, "configuration": {"action": "BLOCK", "pattern": "password"}}]' > steps.json

# A write runs at once on an unprotected context...
gctl ai guardrail create --name demo-confirm --phase REQUEST --api-type llm-proxy --policy-file steps.json -o json > guardrail.json
GUARDRAIL_ID=$(jq -r .id guardrail.json)
jq -r .status guardrail.json                       # created

# ...and an identical second run changes nothing.
gctl ai guardrail create --name demo-confirm --phase REQUEST --api-type llm-proxy --policy-file steps.json -o json | jq -r .status
```

A dangerous command without a token exits `2` and sends nothing. The error envelope carries the plan and a token, so
the caller can review the plan and re-run:

<!-- verify mode=write -->
```bash
gctl ai guardrail delete "$GUARDRAIL_ID" -o json 2> refused.json || echo "exit $?"
jq '.error | {code, reason: .details.reason, plan: (.details.plan | {tier, items: [.items[] | {action, method, path}]})}' refused.json
```

The usual flow is the dry run, a review, then the confirmed run:

<!-- verify mode=write -->
```bash
gctl ai guardrail delete "$GUARDRAIL_ID" --dry-run -o json > plan.json
jq '{command, tier, target, items: [.items[] | {action, method, path}], expiresAt}' plan.json
gctl ai guardrail delete "$GUARDRAIL_ID" --confirm "$(jq -r .confirmToken plan.json)" -o json | jq -r .status
gctl ai guardrail get "$GUARDRAIL_ID" -o json 2> /dev/null || echo "get: exit $?"    # 5: it is gone
```

`--yes` confirms interactively and is accepted only when stdin is a terminal. Agents and CI use `--confirm`.

## Protected contexts

On a protected context every write needs a token, not only the dangerous ones. A context is protected when its
config entry has `protected: true`, or when `GCTL_PROTECTED` is set to anything other than empty, `0`, `false`, `no`
or `off`. The plan's `target.protected` says which applied.

<!-- verify mode=write exit=2 -->
```bash
GCTL_PROTECTED=1 gctl ai guardrail create --name demo-confirm-protected --phase REQUEST --api-type llm-proxy \
  --policy-file steps.json -o json
```

## What a confirm token is, and what it is not

A confirm token (`gct1.<issued-at>.<digest>`) proves that the caller saw this exact plan, for this exact target,
less than 10 minutes ago. It guards against acting on an unread or stale plan. It is **not** an authorization
control:

- **Bound to the target.** A token minted for one context, host, path, organization or environment never confirms a
  run on another.
- **Bound to the plan.** If the object changed after the dry run (its before-state digest differs), or the request
  would differ, the token is refused (exit `6`): run the dry run again.
- **Not bound to secret values.** The plan hashes the redacted before-state and the redacted request body, so a
  token never depends on a secret. Two runs that differ only in a secret value share a token: the token from a dry
  run of `credential rotate` with one secret also confirms the run with another secret, and the same holds for
  `platform am set --token-stdin`. Everything else that decides where a credential goes (the target object, the
  endpoint host, the auth type, the value key names) is bound.
- **Not single-use.** Within its 10 minutes the same token confirms the same plan again. For a plan without a
  before-state (a create) a replay runs it again.
- **Not secret.** The digest is unkeyed and its inputs are public, so anyone who can build the plan can compute a
  valid token. Only the server's own authorization of your token protects your resources.

These are deliberate: tokens are stateless, so gctl keeps no local state between the dry run and the confirmed run,
and a CI job can produce the plan in one step and confirm it in the next.

## Idempotency

Commands are idempotent where the API allows: a second identical run reports `unchanged` (or `exists`) and sends no
write. `gctl commands --json` says which commands are (`idempotent`). `gctl ai apply` of an unchanged bundle makes
zero writes.

<!-- verify mode=write cleanup -->
```bash
gctl ai guardrail get "$GUARDRAIL_ID" > /dev/null 2>&1 || exit 0
gctl ai guardrail delete "$GUARDRAIL_ID" --dry-run -o json > plan.json
gctl ai guardrail delete "$GUARDRAIL_ID" --confirm "$(jq -r .confirmToken plan.json)"
```

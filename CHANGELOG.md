# Changelog

## Unreleased

### Changed (behaviour)

- **`gctl` redacts secrets in everything it prints, like `gctl-ro`.** `gctl apim`, `gctl am` and `gctl ai` mask
  credentials (endpoint and header credentials, client secrets, API keys, passwords, private keys …) as `********`
  in every output format and on stderr, with the same rules as `gctl-ro`. Before, `gctl apim api get`,
  `gctl apim api list -o json` and `gctl apim api export` printed endpoint bearer tokens and resource client
  secrets in clear. The new global flag `--show-secrets` (`gctl` only; `gctl-ro` refuses it with exit 2) prints
  them for one run; `gctl commands --json` marks it `escalatesTo: dangerous`. With `GCTL_AGENT` set,
  `--show-secrets` writes stdout to a new `0600` file under `~/.gctl/secrets` and prints only `{path, bytes}`.
  Files you name keep the values: `gctl apim api export` has a new `-f <file>` (and `--force`), and
  `am domain export -f` is unchanged. `apim` and `am` commands that read a JSON file or stdin refuse input that
  still holds `********` (exit 2) instead of storing the mask. `gctl apim|am auth bootstrap` without `--save` writes
  the minted token to a new `0600` file under `~/.gctl/secrets` (the path is on stderr) instead of printing it;
  `--show-secrets` prints it as before.
- **`gctl-ro` redacts secrets for every product.** `gctl-ro` now masks credentials (API keys, client secrets,
  tokens, passwords, credential and auth headers, encrypted properties, keystore passwords and key material,
  HMAC JWT keys) as `********` for `apim`, `am` and `ai`. Data printed through the output printer is redacted
  structurally in every format (table, json, yaml, id). Every other write to stdout or stderr, including the
  top-level `Error:` line that carries the server's answer, is redacted as text: a whole JSON document
  structurally, compact JSON objects inside a line, secret-named `key: value` lines and YAML block scalars,
  private-key PEM blocks and known token formats. The text rule cannot see a key and its value split across
  two writes, a table column printed without the printer, or an API key's bare `key` field outside its object.
  Before this change, `gctl-ro apim api get` and `gctl-ro apim api export` printed the upstream provider keys
  and client secrets of AI proxies in clear, `gctl-ro apim api-key list` printed subscription API keys, and
  `gctl-ro am token list` masked tokens in its table only. Output without a secret is unchanged byte for byte;
  numeric token counts (`maxTokens: 4096`) stay visible.
- **`gctl-ro am domain export -f <file>` writes the redacted document** (the same as it prints) and refuses to
  replace an existing file. `gctl am domain export` is unchanged.
- **`gctl-ro login` only adds contexts.** It refuses a context name that already exists (exit 2) and does not
  change the current context: the new context becomes current only when it is the first context in the config
  file. It no longer mints a token: `gctl-ro login am --user` is a usage
  error (exit 2) and the `--user`, `--password`, `--password-stdin` and `--token-name` flags exist only in
  `gctl`. Use `gctl login` to change an existing context or to log in with a username.
- **`gctl-ro ai` refuses secret-egress reads** (exit 4, no request sent): member API keys, subscription API
  keys, every AIM `_export` route, `spec-gen/_start` and the ESM message tail. The `ai` export leaves that read
  an AIM `_export` route (`mcp-proxy export`, `mcp-server export`, `llm-proxy export`, `a2a-proxy export`,
  `subscription export`, `approval export`) are not in `gctl-ro`; run them with `gctl`. This refusal applies to
  `gctl-ro ai` only: `gctl-ro apim api-key list` still lists a subscription's API keys (revoked, expired, dates) and
  relies on redaction, so each key value prints as `********`.
- **`gctl-ro ai` sends a `POST` only for four reads that store nothing:** `authz policy validate`,
  `authz schema validate`, `authz schema impact` and `agent card parse`. Each checks a text you send and is now
  available in `gctl-ro` (`availableInReadOnly: true` in `gctl commands --json`). Every other `POST` is still
  refused (exit 4). `authz check` stays out of `gctl-ro` because it answers a decision for any principal and
  resource you name; run it with `gctl`.
- **`gctl apim auth bootstrap --save` and `gctl am auth bootstrap --save` no longer print the minted token.**
  It is written to the config file only; the output names the token id. Without `--save` the token goes to a
  new `0600` file (see above). A failed mint now shows the server's answer masked and cut to 200 characters.
- **The interactive `login` token prompt and `--token-stdin` no longer echo** the token when stdin is a
  terminal. A curl command pasted at the interactive URL prompt is still echoed as typed, token included; enter
  the URL and then the token at the `Token:` prompt to keep it off the screen.

### Added

- `gctl login apim|am --token-stdin` reads the token from stdin, so it never appears in the process list or the
  shell history.

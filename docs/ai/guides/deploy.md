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

# `gctl deploy` - the documented Compose and Helm templates, linted

The Docker Compose files and Helm values files for API Management (APIM) and Access Management (AM) already exist:
the official Gravitee documentation publishes them. `gctl deploy` does not invent its own. It helps with three jobs:

- **Navigate.** A catalogue of every Compose and Helm values snippet in the documentation, pinned to one docs
  commit. Each entry records where it came from: docs page, heading, line and URL.
- **Lint.** `deploy check` finds structural errors, version mismatches and known field pitfalls in a real file.
- **Maintain.** `deploy diff` shows what your file changes relative to the documented baseline. To upgrade, diff the
  same file against the same template id of the next docs version.

Every `deploy` command runs locally. None calls a Gravitee server or opens a network connection, and gctl never runs
`docker compose up` or `helm install`. All four commands are tier `read`, and all four are in `gctl-ro`.

## Commands

```bash
gctl deploy template list [--version 4.14] [--kind compose|helm] [--product apim|am] [--category install|hybrid|configuration]
gctl deploy template get <id> [--out file [--force]]
gctl deploy check (-f <file>|- | --template <id>) [--kind] [--version] [--product] [--fragment] [--strict] [--rules ...]
gctl deploy check --list-rules
gctl deploy diff -f <file> --template <id> [--exit-code]
```

### Find a template

```bash
gctl deploy template list --version 4.14 --kind compose
gctl deploy template list --product am --kind helm -o json
gctl deploy template list --category install -o id
```

A template id is `<product>-<version>-<kind>-<page>[-<n>]`. Here `<page>` is the shortest path suffix of the docs
page that is unique, and `-<n>` numbers the snippets when a page has several. The same page has the same id in every
docs version. For example:

- `apim-4.14-compose-self-hosted-installation-guides-docker-docker-compose-1` is the main APIM Docker Compose install.
- `apim-4.14-helm-getting-started-vanilla-kubernetes` is the values file of the Kubernetes quick install.

Each entry has these fields:

| Field | Meaning |
|---|---|
| `category` | `install` (self-hosted install guides), `hybrid` (hybrid gateway guides) or `configuration` (a setting shown on a feature page) |
| `fragment` | `true` when the snippet is meant to be merged into a larger file, for example a single service, or a values snippet with fewer than four sections |
| `published` | `false` when the docs version is in the repository but not yet on the docs site |
| `knownIssue` | the rule ids a reviewed documentation issue fails (see [Known documentation issues](#known-documentation-issues)) |

### Print a template

```bash
gctl deploy template get apim-4.14-helm-getting-started-vanilla-kubernetes --out values.yaml
gctl deploy template get apim-4.14-compose-self-hosted-installation-guides-docker-docker-compose-1 -o json
```

The text form prints the snippet verbatim, after `#` comment lines with its provenance, so the output is still a
valid YAML file. The `-o json` form returns the same provenance and the verbatim `content` as fields. `--out` refuses
to overwrite an existing file (exit 6) unless you pass `--force`.

### Lint a file

```bash
gctl deploy check -f docker-compose.yml --version 4.14
gctl deploy check -f values.yaml --kind helm -o json
gctl deploy check --template apim-4.14-compose-self-hosted-installation-guides-docker-docker-compose-1
```

`check` infers what you do not give it:

- **Kind.** A file with `services:` is Compose; anything else is Helm values.
- **Product.** From the image names, or from AM-only chart keys.
- **Chart version.** From the image tags. When they name no catalogued version, the newest published docs version
  is used.

`--version` sets the target version. That picks the pinned chart and reports every Gravitee image on another
version. `--fragment` checks an override or partial file and skips the rules that need a complete file.

Each finding carries a rule id, severity, line, message, fix and docs link. The command exits 10 (`FINDINGS`) when
an error remains. With `--strict`, a warning also exits 10. Messages never repeat a secret value.

A Compose file can mount a licence file by a relative or absolute path. `check` reads that file only to tell base64
text from the decoded binary, and never prints its content. Standard input is never followed to local files.

### Diff against the documented baseline

```bash
gctl deploy diff -f docker-compose.yml --template apim-4.14-compose-self-hosted-installation-guides-docker-docker-compose-1
gctl deploy diff -f docker-compose.yml --template apim-4.15-compose-self-hosted-installation-guides-docker-docker-compose-1 -o json
```

The diff is structural. Keys are reported as added, removed or changed. Lists are compared like this:

- environment lists by variable name;
- lists of `{name: ...}` objects (Helm `env`) by name;
- other lists as sets.

Values under secret keys, and passwords inside URIs, are shown as `[masked]`. When the same template exists in
another catalogued version, the hint prints the command to diff against it. That is the upgrade check. Use
`--exit-code` to exit 10 when there is any difference.

## For agents

- Exit codes follow the gctl contract:

  | Exit | Meaning |
  |---|---|
  | 0 | OK |
  | 2 | usage error |
  | 5 | unknown template id |
  | 6 | `--out` file exists |
  | 7 | `diff` cannot parse the file |
  | 10 | findings, or differences with `--exit-code` |

- With `-o json`, errors are a JSON envelope on stderr.
- `gctl commands --json --prefix deploy` lists the four leaves with their flags, as tier `read` and
  `availableInReadOnly: true`.
- `gctl deploy check --list-rules -o json` lists every rule.
- A typical loop is: `template list -o json`, then `template get <id> --out`, then edit the file, then
  `check -f ... -o json`, then `diff -f ... --template <id> -o json`.

## Rules

Severities: `error` fails the check (exit 10). `warning` exits 10 only with `--strict`. `info` is advice.

### Structure

#### DEP-S001
**error.** The file is not valid YAML, is empty, or its top level is not a mapping. The message names the parser's
line.

#### DEP-C001
**error, Compose.** Unknown top-level key: the Compose specification allows `services`, `networks`, `volumes`,
`configs`, `secrets`, `include`, `name`, `version` and `x-*`. A file that lists service entries without the
`services:` key is also reported here, unless it is checked with `--fragment`.

#### DEP-C002
**error, Compose.** No `services` mapping.

#### DEP-C003
**error, Compose.** A service attribute that the Compose specification does not define (for example `enviroment`), or
a service that is not a mapping.

#### DEP-C004
**error, Compose.** A service has neither `image` nor `build`. An override file supplies only part of a service:
check it with `--fragment`.

#### DEP-C005
**error, Compose.** `depends_on` names a service that the file does not define. `docker compose` rejects the file.

#### DEP-C006
**error, Compose.** A service joins a network that is not declared under `networks:`.

#### DEP-C007
**error, Compose.** A service mounts a named volume that is not declared under `volumes:`. Bind mounts (`./path`,
`/path`) need no declaration.

#### DEP-C008
**error, Compose.** A port mapping that is not `CONTAINER`, `HOST:CONTAINER` or `IP:HOST:CONTAINER` (ranges and
`/tcp|/udp|/sctp` allowed).

#### DEP-C009
**info, Compose.** `version:` is obsolete. Compose v2 ignores it and prints a warning.

#### DEP-C010
**error, Compose.** A `${` that is never closed. Write `$$` for a literal dollar.

#### DEP-H001
**warning, Helm.** A top-level key that the pinned chart does not know. Helm ignores unknown keys silently, so a typo
or a key from another chart does nothing.

#### DEP-H002
**warning, Helm.** A nested key that is not in the chart's `values.yaml` and that no chart template reads anywhere.
The chart passes some maps through whole (`annotations`, `labels`, `env`, `resources`, `nodeSelector`, values used
with `toYaml` or `range`). Their content is free-form and is not checked.

#### DEP-H003
**info, Helm.** No chart is pinned for the requested version, so the newest published version's chart was used.

#### DEP-H004
**error, Helm.** A scalar where the chart's `values.yaml` has a mapping, for example `kafkaConsole.jwt.secret: x`
where the chart reads `kafkaConsole.jwt.secret.value`. `helm template` fails.

#### DEP-H005
**error, Helm.** Settings the APIM chart needs together. Without them `helm template` fails with a nil pointer.
This was reproduced on apim 4.14.11 and 4.15.0-alpha.6.

- `gateway.ssl.enabled: true` needs `gateway.ssl.keystore`.
- Every `gateway.servers[]` entry needs `service.externalPort`.

### Versions

#### DEP-V001
**error.** The Gravitee components of one product run different release lines: gateway, management API, console,
portal and Gamma console. Examples are a 4.14 gateway behind a 4.13 management API, or a console that is not on
the backend's version.

#### DEP-V002
**warning.** A Gravitee image or chart tag is not on the target `--version`. For a catalogued template, the target
is the docs version of its page.

#### DEP-V003
**error.** A plugin release that is known to break on the core in use. The core version is the gateway image tag,
or else `--version`.

| Plugin | Broken releases | Core | Use | Symptom |
|---|---|---|---|---|
| llm-proxy (endpoint, entrypoint, reactor) | 3.3.3, 4.0.0 | 4.12.14 and later (reproduced on 4.12.14) | 3.3.4 | Every LLM proxy deploys without a handler (ArrayIndexOutOfBoundsException in the reactor factory) and its context path answers 404 |

### Field pitfalls

#### DEP-P001
**error, Compose.** The licence file mounted into a container is base64 text. The licence loader reads the decoded
binary and reports a corrupted licence. Decode the file with `base64 -d` before you mount it, or pass the base64
string through the licence environment variable.

#### DEP-P002
**warning, Compose.** The licence is bind-mounted read-write. Append `:ro`.

#### DEP-P003
**warning.** The management API heap is too small for the Gamma AIM workflow engine. The rule applies when the file
runs AIM: a Gamma console, `AIM_*` settings, or `gamma.enabled: true`.

When `GIO_MAX_MEM` is unset, the APIM image starts the JVM with `-Xmx256m`. The WASI workflow engine is
OOM-killed at 2g and runs at 4g. Set `GIO_MAX_MEM=4g` (or `-Xmx4g` in `JAVA_OPTS`).

#### DEP-P004
**error.** The AIM private-endpoint opt-out (`modules.aim.catalog.mcp-discovery.allow-private-endpoints`) is set as
an environment variable. The hyphens in the key do not survive the environment-variable mapping, so the setting is
silently ignored. Set it as a JVM flag instead:
`JAVA_OPTS=-Dmodules.aim.catalog.mcp-discovery.allow-private-endpoints=true`.

#### DEP-P005
**warning.** The private-endpoint opt-out is on. It turns off AIM's SSRF protection for every private and loopback
target. Keep it on development stacks only.

#### DEP-P006
**warning.** The file runs AIM but the management API has no `AIM_WORKFLOW_GATEWAY_ORIGIN`, or the variable points at
localhost. Workflow tools execute inside the management API container, so they reach the gateway only at its
in-network address, for example `http://gateway:8082`.

#### DEP-P007
**warning.** A server-side target of a Gravitee component points at `localhost` or `127.0.0.1`. Examples are a
MongoDB URI, Elasticsearch endpoints or a Redis host. Inside a container, localhost is that container. Use the
service name.

These are not reported:

- browser-facing URLs (`MGMT_API_URL`, portal and console URLs, CORS, redirect URIs);
- bind addresses (`http.host`);
- third-party images that point at themselves.

#### DEP-P008
**warning.** A secret is written inline: an environment variable or values key that names a password, secret, token
or key, or a password inside a URI (an environment value or a values key such as `mongo.uri`). Reference it instead with `${VAR}` and an `.env` file, a Kubernetes Secret, or a
`secret://` reference.

An inline licence key (`GRAVITEE_LICENSE_KEY`, the Helm `license.key`) is reported too: mount the licence file or
reference a Secret. These are not reported: placeholders (`<...>`, `[...]`, `changeme`, `your-...`), booleans and
numbers. The message
never contains the value.

#### DEP-P009
**warning.** The default admin credentials stay active.

- **Compose.** The APIM management API has no `gravitee_security_providers_0_users_0_password` override and no
  mounted `gravitee.yml`.
- **Helm.** A complete values file keeps the chart's default `adminPasswordBcrypt` and does not set
  `adminAccountEnable: false`.

#### DEP-P010
**warning.** The JWT secret that signs console tokens is the documented default, or missing.

- **Compose.** The APIM management API sets no `gravitee_jwt_secret`, or sets the documented default.
- **Helm.** A complete APIM values file keeps the chart's default `jwtSecret`.

DEP-P009 on Compose also reports an admin password override that is the documented default hash.

#### DEP-P011
**warning.** An image tag is `latest` or missing.

#### DEP-P012
**info.** An image tag follows a release line (`4.14`, `7.0`, `4`) instead of a patch release, so a redeploy can
change versions.

#### DEP-P013
**warning, Compose.** A MongoDB, Elasticsearch or OpenSearch service has no healthcheck. Make the Gravitee services
depend on it with `condition: service_healthy`.

#### DEP-P014
**warning, Compose.** A MongoDB, Elasticsearch or OpenSearch service has no volume, so its data is lost with the
container.

#### DEP-P015
**warning, Compose.** No volume is mounted on `/usr/share/elasticsearch/data`, where the official Elasticsearch image
keeps its data, so the index data is not persisted.

#### DEP-P016
**error, Compose.** A healthcheck URL is wrapped in `< >`. This is Markdown autolink residue. The probe calls the
literal text and never succeeds.

#### DEP-P017
**info, Compose.** A fixed `container_name` or a global `networks.*.name` / `volumes.*.name`. Two stacks on one host
then collide.

#### DEP-P018
**warning.** TLS verification is turned off: a `trustAll` setting is true (for example
`gravitee_http_ssl_trustall=true`), or a hostname-verification setting (`hostnameVerifier`, `verifyHostname`) is
false. Trust the upstream CA with a trust store instead, and keep these flags to development stacks.

#### DEP-P019
**warning.** A JVM debug agent listens beyond localhost: an environment value such as `JAVA_OPTS` holds
`-agentlib:jdwp=…server=y…address=*:5005` (or `-Xrunjdwp:`, or a host other than `localhost`, `127.0.0.1` or `::1`).
Anyone who reaches that port can run code in the JVM. Remove the option, or bind it to `localhost:<port>` on a
development stack. A bare port (`address=5005`) listens on loopback only and is not reported.

#### DEP-P020
**warning.** The management API allows every CORS origin: `gravitee_http_cors_allow-origin=*` (or the per-API
`gravitee_http_api_management_cors_allow-origin`) on the management API, or a `cors-allow-origin: "*"` ingress
annotation under `api.` in a values file. Set the console and portal origins instead.

#### DEP-P021
**error.** The file uses Gamma (AIM settings such as `AIM_WORKFLOW_GATEWAY_ORIGIN`, a Gamma console, or
`gamma.enabled`), but the management API or a gateway does not set `gravitee_gamma_enabled=true` (Compose), or the
values file does not set `gamma.enabled: true`. Gamma ships disabled: the management API logs `Gamma is disabled.
Plugin authz|apim|aim|edge not loaded`, `gctl ai capabilities` reports Gamma as disabled, and a gateway without it never
runs the PDP, so every authorization decision is `NOT_APPLICABLE` (default deny) while the policy says `DEPLOYED`.

#### DEP-P022
**warning, Compose.** An AM management API or gateway sets `gravitee_management_mongodb_*` but no
`gravitee_ds_mongodb_*`. The AM data plane and the system identity provider then use `localhost:27017`, which inside the
container is the container itself; user creation fails with HTTP 500. Set `gravitee_ds_mongodb_host`, `_port` and
`_dbname` (or `gravitee_ds_mongodb_uri`).

#### DEP-P023
**warning, Compose.** The AM management API does not set `gravitee_gateway_url`, so it assumes
`http://localhost:8092`. Set it to the AM gateway's address.

#### DEP-P024
**warning, Compose.** The file runs the Gamma console (`graviteeio/gamma-ui`) on a published port, and the management
API sets an explicit CORS list (`gravitee_http_cors_allow-origin` or the management variant) that does not name that
port. The console calls the management API from the browser, so its calls fail CORS. Add the console's origin, for
example `http://localhost:8086`. An unset list or `*` is not judged by this rule (see DEP-P020).

## Known documentation issues

Some catalogued templates fail `deploy check` with an error. Each one carries a reviewed known issue, which names the
rules it fails and a suggested documentation fix. `template list` shows these rule ids in the `ISSUES` column,
`template get` prints the note in the header, and `check --template` repeats it.

A test keeps this honest. Every catalogued template must pass with zero errors, or carry a known issue that names
exactly the rules it fails. A known issue that no longer fails breaks the build, so a fixed docs page forces the
entry out.

## Provenance, licence and maintenance

The templates come from [gravitee-io/gravitee-platform-docs](https://github.com/gravitee-io/gravitee-platform-docs).
That repository is licensed under the Apache License 2.0, the same licence as gctl. The templates are reproduced
verbatim at one pinned commit. Each one carries its docs path, line, heading and URL, and `template get` repeats
them.

There is one exception to verbatim. A value that looks like a live credential (a JWT-shaped token) or that is a
default password is replaced by a `<redacted-by-gctl-…>` marker. The entry lists it under `redactions` and keeps
the hash of the original block as `docsSha256`. `template get` says so in its header. The docs link has the
original.

The Helm rules check values against a known-keys model built from the pinned official charts (helm.gravitee.io). The
charts publish no `values.schema.json`, so the model is the keys of each chart's `values.yaml`, plus the field names
its templates read.

| Docs version | APIM chart | AM chart |
|---|---|---|
| 4.14 | apim 4.14.11 | am 4.14.5 |
| 4.15 | apim 4.15.0-alpha.6 | am 4.14.5 (no AM 4.15 chart was published at the pinned commit) |

At the pinned commit, the 4.15 docs are in the repository but not yet on the docs site (`published: false`).

To re-pin, regenerate the catalogue with `hack/gen-deploy-templates` (see its README). The generator reads local
checkouts only. Then:

1. Run `go test ./internal/deploy/...`.
2. Review every template that now fails with an error: add or update its entry in
   `internal/deploy/catalog/known_issues.json`, or remove the entry when the docs were fixed.
3. Regenerate the goldens (`go test ./cmd/ -run TestDeploy -update`) and review the diff.

The drift check re-validates the catalogue for each release.

## Limits

- `deploy check` re-implements the Compose specification's structure. It is not `docker compose config`. Run both:
  `docker compose config` also resolves `.env` files and validates the value types.
- The Helm key model cannot see every way a chart reads a value. `helm template` and `helm lint` against the chart
  remain the ground truth for rendering.
- The AM Docker Compose install downloads its Compose file from the AM source repository, so that file is not in the
  docs repository and not in the catalogue. Only the documented AM excerpt is.

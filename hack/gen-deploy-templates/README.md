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

# gen-deploy-templates

This tool builds the `gctl deploy` catalogue (`internal/deploy/catalog`) from local checkouts. It never opens a
network connection and gctl never fetches anything at run time.

What it does:

1. **Checks the licence.** It refuses to run unless the docs repository `LICENSE` is the Apache License 2.0, the
   licence the catalogue was reviewed for.
2. **Extracts the snippets.** It reads every Markdown page under `docs/{apim,am}/<version>/` and keeps the fenced
   blocks that are Docker Compose (a `services:` mapping of Compose attributes, a service excerpt, or a block the
   page titles `docker-compose.yml`) or Helm values (top-level keys of the pinned chart, on a page or in a tab that
   names Helm or `values.yaml`).
3. **Records provenance.** For each snippet: docs path, line, heading, code or tab title, docs URL and SHA-256.
4. **Builds the chart key model.** For each pinned official chart: the keys of its `values.yaml`, the field names
   its templates read, the maps it passes through whole, and its subcharts.

## Re-pin

```bash
# 1. The docs at the commit to pin (a partial clone is enough).
git clone --filter=blob:none https://github.com/gravitee-io/gravitee-platform-docs "$DOCS"
git -C "$DOCS" checkout <commit>

# 2. The official charts for each docs version.
helm pull --repo https://helm.gravitee.io apim --version <x.y.z> --untar --untardir "$CHARTS/apim-<x.y.z>"
helm pull --repo https://helm.gravitee.io am   --version <x.y.z> --untar --untardir "$CHARTS/am-<x.y.z>"

# 3. Regenerate.
go run ./hack/gen-deploy-templates \
  -docs "$DOCS" -commit "$(git -C "$DOCS" rev-parse HEAD)" -commit-date "$(git -C "$DOCS" log -1 --format=%cs)" \
  -versions 4.14,4.15 -published apim/4.14,am/4.14 \
  -chart apim/4.14="$CHARTS/apim-<x.y.z>/apim" -chart apim/4.15="$CHARTS/apim-<x.y.z>/apim" \
  -chart am/4.14="$CHARTS/am-<x.y.z>/am" -chart am/4.15="$CHARTS/am-<x.y.z>/am" \
  -report /tmp/deploy-catalogue-review.txt

# 4. Review.
go test ./internal/deploy/...
go test ./cmd/ -run TestDeploy -update
```

`-report` lists the near misses: blocks on a Helm page whose top-level keys are mostly not chart keys. Read them, and
read every template that now fails `deploy check` with an error.

The catalogue test (`TestEveryTemplatePassesOrCarriesAKnownIssue`) fails in two cases:

- a template fails with an error and has no entry in `internal/deploy/catalog/known_issues.json`;
- an entry no longer matches what the template fails.

Fix the entry, and keep its note to a suggested documentation fix.

Pass `-published` with the product/version pairs that the docs site serves. The others are catalogued with
`published: false`.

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

package domain

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/am"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/redact"
	"gravitee.io/gctl/internal/secretout"
)

type applyOptions struct {
	factory *factory.Factory
	file    string
	name    string
	dryRun  bool
}

func newApplyCmd(f *factory.Factory) *cobra.Command {
	opts := &applyOptions{factory: f}

	cmd := &cobra.Command{
		Use:   "apply -f <file>",
		Short: "Create or update a domain and its resources from a 'domain export' file",
		Long: `Create or update a domain and its resources from a file that 'domain export'
wrote. Apply finds the domain by name and each resource by name (scopes by key).
It creates what is missing, updates what differs, and leaves the rest alone, so a
second run changes nothing.

Apply maps the ids that resources use to refer to each other: an application's
identity providers, factors and certificate.

AM's PATCH API does not accept an application's client type, PAR and CIBA
settings, so apply leaves them as they are.

Apply only sets the fields in the file. A field that the target holds and the
file leaves out keeps its value.

AM masks some secrets as ********, and gctl masks every secret it prints (an
export to stdout, unless --show-secrets). Apply keeps a secret that AM masked
when it updates a resource. It refuses (exit 2, before any change) an update that
would send a value gctl masked, because AM returns that value in clear and would
store the mask: export with -f <file>, which keeps the values. To create a
resource, the file must hold the real value. A real secret in the file is sent on
each run, because AM never returns the stored one.

Apply prints the client secret of each application it creates, because AM
shows it only once.`,
		Example: `  gctl am domain apply -f fixture.yaml
  gctl am domain apply -f fixture.yaml --dry-run
  gctl am domain export my-domain-id -f fixture.json && gctl am domain apply -f fixture.json --name my-domain-copy`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			return opts.run()
		},
	}

	cmd.Flags().StringVarP(&opts.file, "file", "f", "", "File from 'domain export', or '-' for stdin (required)")
	cmd.Flags().StringVar(&opts.name, "name", "", "Apply to the domain with this name instead of the name in the file")
	cmd.Flags().BoolVar(&opts.dryRun, "dry-run", false, "Show what would change and change nothing")
	_ = cmd.MarkFlagRequired("file")

	return cmd
}

func (o *applyOptions) run() error {
	doc, err := o.readDocument()
	if err != nil {
		return err
	}

	return o.applyDocument(doc)
}

func (o *applyOptions) applyDocument(doc *domainDocument) error {
	svc := o.factory.AM()

	if !o.dryRun {
		if err := (&applier{svc: svc, dryRun: true, idMap: map[string]string{}}).apply(doc, o.name); err != nil {
			return err
		}
	}

	a := &applier{svc: svc, dryRun: o.dryRun, idMap: map[string]string{}}

	runErr := a.apply(doc, o.name)

	out := o.factory.IOStreams.Out
	for _, line := range a.plan {
		fmt.Fprintln(out, line)
	}

	for _, note := range a.notes {
		fmt.Fprintln(out, note)
	}

	if runErr != nil {
		return runErr
	}

	if o.dryRun {
		fmt.Fprintf(out, "Dry run: %d to create, %d to update, %d unchanged. No changes made.\n", a.created, a.updated, a.unchanged)
	} else {
		fmt.Fprintf(out, "Applied: %d created, %d updated, %d unchanged.\n", a.created, a.updated, a.unchanged)
	}

	return nil
}

func (o *applyOptions) readDocument() (*domainDocument, error) {
	var (
		raw []byte
		err error
	)
	if o.file == "-" {
		raw, err = io.ReadAll(o.factory.IOStreams.In)
	} else {
		raw, err = os.ReadFile(filepath.Clean(o.file))
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read %s: %w", o.file, err)
	}

	var generic any
	if err = yaml.Unmarshal(raw, &generic); err != nil {
		return nil, fmt.Errorf("failed to parse %s: %w", o.file, err)
	}
	normalized, err := json.Marshal(generic)
	if err != nil {
		return nil, fmt.Errorf("failed to parse %s: %w", o.file, err)
	}

	var doc domainDocument
	if err = json.Unmarshal(normalized, &doc); err != nil {
		return nil, fmt.Errorf("failed to parse %s: %w", o.file, err)
	}

	if doc.Kind != documentKind || doc.Version != documentVersion {
		return nil, fmt.Errorf("%s is not a 'domain export' file (kind %q, version %d)", o.file, doc.Kind, doc.Version)
	}

	return &doc, nil
}

type applier struct {
	svc      am.Service
	dryRun   bool
	domainID string
	idMap    map[string]string
	plan     []string
	notes    []string

	created, updated, unchanged int
}

func (a *applier) record(action, kind, name string) {
	a.plan = append(a.plan, fmt.Sprintf("%-10s %-18s %s", action, kind, name))
	switch action {
	case "create":
		a.created++
	case "update":
		a.updated++
	default:
		a.unchanged++
	}
}

func (a *applier) apply(doc *domainDocument, nameOverride string) error {
	if err := a.applyDomain(doc.Domain, nameOverride); err != nil {
		return err
	}

	steps := []struct {
		kind  string
		items []map[string]any
		fn    func([]map[string]any) error
	}{
		{"certificate", doc.Certificates, a.applyCertificates},
		{"identity provider", doc.IdentityProviders, a.applyIdentityProviders},
		{"factor", doc.Factors, a.applyFactors},
		{"scope", doc.Scopes, a.applyScopes},
		{"role", doc.Roles, a.applyRoles},
		{"application", doc.Applications, a.applyApplications},
	}
	for _, step := range steps {
		if len(step.items) == 0 {
			continue
		}
		if err := step.fn(step.items); err != nil {
			return fmt.Errorf("%s: %w", step.kind, err)
		}
	}

	return nil
}

func (a *applier) applyDomain(desired map[string]any, nameOverride string) error {
	name, _ := desired["name"].(string)
	body := copyMap(desired)
	dataPlaneID, _ := body["dataPlaneId"].(string)
	delete(body, "dataPlaneId")

	if nameOverride != "" {
		name = nameOverride
		body["name"] = name
		stripFields(body, "path", "vhosts", "vhostMode")
	}
	if name == "" {
		return fmt.Errorf("the file has no domain name")
	}

	current, err := a.findDomain(name)
	if err != nil {
		return err
	}
	if current == nil {
		return a.createDomain(name, dataPlaneID, body)
	}

	a.domainID, _ = current["id"].(string)
	full, err := a.svc.GetDomain(a.domainID)
	if err != nil {
		return err
	}
	if current, err = toMap(full); err != nil {
		return err
	}

	if matches(body, current) {
		a.record("unchanged", "domain", name)
		return nil
	}

	if err := refuseMasked("domain "+name, body, current); err != nil {
		return err
	}

	if !a.dryRun {
		if err := a.patchDomain(name, body); err != nil {
			return err
		}
	}
	a.record("update", "domain", name)

	return nil
}

func (a *applier) findDomain(name string) (map[string]any, error) {
	domains, err := am.FetchAllPages(func(page int) (*am.PaginatedResponse, error) {
		return a.svc.ListDomains(am.ListDomainsParams{Page: page, PerPage: pageSize})
	}, pageSize)
	if err != nil {
		return nil, err
	}

	for _, d := range domains {
		m, parseErr := toMap(d)
		if parseErr != nil {
			return nil, parseErr
		}
		if m["name"] == name {
			return m, nil
		}
	}

	return nil, nil
}

func (a *applier) createDomain(name, dataPlaneID string, body map[string]any) error {
	if path := maskedPath(body, ""); path != "" {
		return fmt.Errorf("domain %s: cannot create it, because %s holds a masked secret (********); put the real value in the file", name, path)
	}

	if a.dryRun {
		a.record("create", "domain", name)
		return nil
	}

	if dataPlaneID == "" {
		dataPlaneID = "default"
	}
	createBody, _ := json.Marshal(map[string]any{"name": name, "description": body["description"], "dataPlaneId": dataPlaneID})
	created, err := a.svc.CreateDomain(createBody)
	if err != nil {
		return fmt.Errorf("domain %s: %w", name, err)
	}
	current, err := toMap(created)
	if err != nil {
		return err
	}
	a.domainID, _ = current["id"].(string)

	if err = a.patchDomain(name, body); err != nil {
		return err
	}
	a.record("create", "domain", name)

	return nil
}

func (a *applier) patchDomain(name string, body map[string]any) error {
	raw, _ := json.Marshal(body)
	if _, err := a.svc.PatchDomain(a.domainID, raw); err != nil {
		return fmt.Errorf("domain %s: %w", name, err)
	}

	return nil
}

type resourceKind struct {
	label      string
	key        string
	list       func() ([]json.RawMessage, error)
	get        func(id string) (json.RawMessage, error)
	createBody func(item map[string]any) map[string]any
	updateBody func(item map[string]any, targetID string) map[string]any
	create     func(body json.RawMessage) (json.RawMessage, error)
	update     func(id string, body json.RawMessage) (json.RawMessage, error)
	onCreate   func(name string, created map[string]any)
}

func (a *applier) reconcile(k resourceKind, desired []map[string]any) error {
	current, err := a.listCurrent(k)
	if err != nil {
		return err
	}

	for _, item := range desired {
		if err = a.reconcileItem(k, item, findByKey(current, k.key, item[k.key])); err != nil {
			return err
		}
	}

	return nil
}

func (a *applier) listCurrent(k resourceKind) ([]map[string]any, error) {
	if a.domainID == "" {
		return nil, nil
	}

	items, err := k.list()
	if err != nil {
		return nil, err
	}

	return toMaps(items)
}

func findByKey(items []map[string]any, key string, value any) map[string]any {
	for _, item := range items {
		if item[key] == value {
			return item
		}
	}

	return nil
}

func (a *applier) reconcileItem(k resourceKind, item, match map[string]any) error {
	name, _ := item[k.key].(string)
	srcID, _ := item["id"].(string)
	system, _ := item["system"].(bool)

	if match == nil {
		if system {
			return nil
		}
		return a.createResource(k, item, name, srcID)
	}

	targetID, _ := match["id"].(string)
	if srcID != "" {
		a.idMap[srcID] = targetID
	}
	if system {
		return nil
	}

	changed, err := a.sync(k, item, targetID, name)
	if err != nil {
		return err
	}
	if changed {
		a.record("update", k.label, name)
	} else {
		a.record("unchanged", k.label, name)
	}

	return nil
}

func (a *applier) sync(k resourceKind, item map[string]any, targetID, name string) (bool, error) {
	full, err := k.get(targetID)
	if err != nil {
		return false, fmt.Errorf("%s: %w", name, err)
	}
	currentFull, err := toMap(full)
	if err != nil {
		return false, err
	}

	body := k.updateBody(item, targetID)
	if matches(body, currentFull) {
		return false, nil
	}

	if err := refuseMasked(k.label+" "+name, body, currentFull); err != nil {
		return false, err
	}

	if !a.dryRun {
		raw, _ := json.Marshal(body)
		if _, err := k.update(targetID, raw); err != nil {
			return false, fmt.Errorf("%s: %w", name, err)
		}
	}

	return true, nil
}

func (a *applier) createResource(k resourceKind, item map[string]any, name, srcID string) error {
	body := k.createBody(item)
	if path := maskedPath(body, ""); path != "" {
		return fmt.Errorf("%s: cannot create it, because %s holds a masked secret (********); put the real value in the file", name, path)
	}

	if a.dryRun {
		if srcID != "" {
			a.idMap[srcID] = srcID
		}
		a.record("create", k.label, name)
		return nil
	}

	raw, _ := json.Marshal(body)
	created, err := k.create(raw)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}

	createdMap, err := toMap(created)
	if err != nil {
		return err
	}
	targetID, _ := createdMap["id"].(string)
	if srcID != "" {
		a.idMap[srcID] = targetID
	}
	if k.onCreate != nil {
		k.onCreate(name, createdMap)
	}

	// Some fields are not part of the create request (an application's
	// settings, a role's permissions), so a create is followed by an update.
	if _, err := a.sync(k, item, targetID, name); err != nil {
		return err
	}

	a.record("create", k.label, name)

	return nil
}

func (a *applier) applyCertificates(items []map[string]any) error {
	return a.reconcile(resourceKind{
		label: "certificate", key: "name",
		list:       func() ([]json.RawMessage, error) { return a.svc.ListCertificates(a.domainID) },
		get:        func(id string) (json.RawMessage, error) { return a.svc.GetCertificate(a.domainID, id) },
		createBody: func(item map[string]any) map[string]any { return pick(item, "name", "type", "configuration") },
		updateBody: func(item map[string]any, _ string) map[string]any { return pick(item, "name", "type", "configuration") },
		create:     func(body json.RawMessage) (json.RawMessage, error) { return a.svc.CreateCertificate(a.domainID, body) },
		update: func(id string, body json.RawMessage) (json.RawMessage, error) {
			return a.svc.UpdateCertificate(a.domainID, id, body)
		},
	}, items)
}

func (a *applier) applyIdentityProviders(items []map[string]any) error {
	return a.reconcile(resourceKind{
		label: "identity provider", key: "name",
		list: func() ([]json.RawMessage, error) { return a.svc.ListIdentityProviders(a.domainID, false) },
		get:  func(id string) (json.RawMessage, error) { return a.svc.GetIdentityProvider(a.domainID, id) },
		createBody: func(item map[string]any) map[string]any {
			return pick(item, "name", "type", "configuration", "domainWhitelist", "external")
		},
		updateBody: func(item map[string]any, targetID string) map[string]any {
			body := pick(item, "name", "type", "configuration", "mappers", "roleMapper", "groupMapper", "domainWhitelist")
			body["configuration"] = remapUsersCollection(body["configuration"], item["id"], targetID)
			return body
		},
		create: func(body json.RawMessage) (json.RawMessage, error) {
			return a.svc.CreateIdentityProvider(a.domainID, body)
		},
		update: func(id string, body json.RawMessage) (json.RawMessage, error) {
			return a.svc.UpdateIdentityProvider(a.domainID, id, body)
		},
	}, items)
}

// remapUsersCollection follows the Mongo IdP rule that AM names an IdP's user
// collection idp_<id>: the source IdP's collection becomes the target IdP's.
func remapUsersCollection(configuration, sourceID any, targetID string) any {
	raw, ok := configuration.(string)
	if !ok {
		return configuration
	}

	var config map[string]any
	if json.Unmarshal([]byte(raw), &config) != nil {
		return configuration
	}

	if config["usersCollection"] != fmt.Sprintf("idp_%v", sourceID) {
		return configuration
	}
	config["usersCollection"] = "idp_" + targetID

	out, _ := json.Marshal(config)

	return string(out)
}

func (a *applier) applyFactors(items []map[string]any) error {
	return a.reconcile(resourceKind{
		label: "factor", key: "name",
		list: func() ([]json.RawMessage, error) { return a.svc.ListFactors(a.domainID) },
		get:  func(id string) (json.RawMessage, error) { return a.svc.GetFactor(a.domainID, id) },
		createBody: func(item map[string]any) map[string]any {
			body := pick(item, "name", "type", "factorType", "configuration")
			if factorType, ok := body["factorType"].(string); ok {
				body["factorType"] = am.FactorCreateType(factorType)
			}
			return body
		},
		updateBody: func(item map[string]any, _ string) map[string]any { return pick(item, "name", "type", "configuration") },
		create:     func(body json.RawMessage) (json.RawMessage, error) { return a.svc.CreateFactor(a.domainID, body) },
		update: func(id string, body json.RawMessage) (json.RawMessage, error) {
			return a.svc.UpdateFactor(a.domainID, id, body)
		},
	}, items)
}

func (a *applier) applyScopes(items []map[string]any) error {
	return a.reconcile(resourceKind{
		label: "scope", key: "key",
		list: func() ([]json.RawMessage, error) {
			return am.FetchAllPages(func(page int) (*am.PaginatedResponse, error) {
				return a.svc.ListScopes(a.domainID, am.ListScopesParams{Page: page, PerPage: pageSize})
			}, pageSize)
		},
		get: func(id string) (json.RawMessage, error) { return a.svc.GetScope(a.domainID, id) },
		createBody: func(item map[string]any) map[string]any {
			return pick(item, "key", "name", "description", "iconUri", "expiresIn", "discovery", "parameterized")
		},
		updateBody: func(item map[string]any, _ string) map[string]any {
			return pick(item, "name", "description", "iconUri", "expiresIn", "discovery", "parameterized")
		},
		create: func(body json.RawMessage) (json.RawMessage, error) { return a.svc.CreateScope(a.domainID, body) },
		update: func(id string, body json.RawMessage) (json.RawMessage, error) {
			return a.svc.UpdateScope(a.domainID, id, body)
		},
	}, items)
}

func (a *applier) applyRoles(items []map[string]any) error {
	return a.reconcile(resourceKind{
		label: "role", key: "name",
		list: func() ([]json.RawMessage, error) {
			return am.FetchAllPages(func(page int) (*am.PaginatedResponse, error) {
				return a.svc.ListRoles(a.domainID, am.ListRolesParams{Page: page, PerPage: pageSize})
			}, pageSize)
		},
		get:        func(id string) (json.RawMessage, error) { return a.svc.GetRole(a.domainID, id) },
		createBody: func(item map[string]any) map[string]any { return pick(item, "name", "description", "assignableType") },
		updateBody: func(item map[string]any, _ string) map[string]any {
			return pick(item, "name", "description", "permissions", "oauthScopes")
		},
		create: func(body json.RawMessage) (json.RawMessage, error) { return a.svc.CreateRole(a.domainID, body) },
		update: func(id string, body json.RawMessage) (json.RawMessage, error) {
			return a.svc.UpdateRole(a.domainID, id, body)
		},
	}, items)
}

func (a *applier) applyApplications(items []map[string]any) error {
	return a.reconcile(resourceKind{
		label: "application", key: "name",
		list: func() ([]json.RawMessage, error) {
			return am.FetchAllPages(func(page int) (*am.PaginatedResponse, error) {
				return a.svc.ListApplications(a.domainID, am.ListApplicationsParams{Page: page, PerPage: pageSize})
			}, pageSize)
		},
		get:        func(id string) (json.RawMessage, error) { return a.svc.GetApplication(a.domainID, id) },
		createBody: applicationCreateBody,
		updateBody: func(item map[string]any, _ string) map[string]any { return a.applicationPatch(item) },
		create: func(body json.RawMessage) (json.RawMessage, error) {
			return a.svc.CreateApplication(a.domainID, body)
		},
		update: func(id string, body json.RawMessage) (json.RawMessage, error) {
			return a.svc.PatchApplication(a.domainID, id, body)
		},
		onCreate: func(name string, created map[string]any) {
			a.saveClientSecret(name, created)
		},
	}, items)
}

// saveClientSecret writes the client secret AM returns once for a new
// application to a new 0600 file under ~/.gctl/secrets and notes the path:
// it is never printed. A secret that cannot be saved is noted with
// the way to rotate it.
func (a *applier) saveClientSecret(name string, created map[string]any) {
	_, found := secretout.MaskValue(created, "settings.oauth.clientSecret", "secrets[].secret")
	if len(found) == 0 {
		return
	}

	var note strings.Builder

	if _, err := secretout.Deliver(&note, found, secretout.Delivery{What: "the client secret of application " + name, ID: name, Once: true}); err != nil {
		a.notes = append(a.notes, fmt.Sprintf("Warning: the client secret of application %s was not saved (%s); rotate it with "+
			"'gctl am app secret renew'.", name, clierr.Classify(err).Message))

		return
	}

	a.notes = append(a.notes, strings.TrimSpace(note.String()))
}

func applicationCreateBody(item map[string]any) map[string]any {
	body := pick(item, "name", "type", "description", "kind")
	oauth := nestedMap(item, "settings", "oauth")
	if clientID, ok := oauth["clientId"]; ok {
		body["clientId"] = clientID
	}
	if uris, ok := oauth["redirectUris"]; ok {
		body["redirectUris"] = uris
	}

	return body
}

// applicationPatch builds the PATCH body for an application, with the ids of
// its identity providers, factors and certificate mapped to the target domain.
func (a *applier) applicationPatch(item map[string]any) map[string]any {
	body := copyMap(pick(item, "name", "description", "enabled", "template", "certificate", "factors", "identityProviders", "settings"))

	body["certificate"] = a.mapID(body["certificate"])
	a.mapFactorAndIdpIDs(body)
	a.mapMFAIDs(body)

	if oauth := nestedMap(body, "settings", "oauth"); oauth != nil {
		stripFields(oauth, readOnlyOAuthFields...)
	}

	for key, value := range body {
		if value == nil {
			delete(body, key)
		}
	}

	return body
}

func (a *applier) mapFactorAndIdpIDs(body map[string]any) {
	if factors, ok := body["factors"].([]any); ok {
		for i, id := range factors {
			factors[i] = a.mapID(id)
		}
	}

	if idps, ok := body["identityProviders"].([]any); ok {
		for _, binding := range idps {
			if b, ok := binding.(map[string]any); ok {
				b["identity"] = a.mapID(b["identity"])
			}
		}
	}
}

func (a *applier) mapMFAIDs(body map[string]any) {
	factor := nestedMap(body, "settings", "mfa", "factor")
	if factor == nil {
		return
	}

	factor["defaultFactorId"] = a.mapID(factor["defaultFactorId"])
	if list, ok := factor["applicationFactors"].([]any); ok {
		for _, entry := range list {
			if e, ok := entry.(map[string]any); ok {
				e["id"] = a.mapID(e["id"])
			}
		}
	}
}

// readOnlyOAuthFields are in an application GET but not in AM's PATCH model,
// which rejects unknown properties.
var readOnlyOAuthFields = []string{
	"clientId", "clientSecret", "clientType", "scopes", "defaultScopes", "scopeApprovals", "requireParRequest",
	"backchannelTokenDeliveryMode", "backchannelClientNotificationEndpoint", "backchannelAuthRequestSignAlg", "backchannelUserCodeParameter",
}

func (a *applier) mapID(id any) any {
	s, ok := id.(string)
	if !ok {
		return id
	}
	if target, ok := a.idMap[s]; ok {
		return target
	}

	return s
}

func pick(item map[string]any, keys ...string) map[string]any {
	out := map[string]any{}
	for _, key := range keys {
		if value, ok := item[key]; ok {
			out[key] = value
		}
	}

	return out
}

func copyMap(m map[string]any) map[string]any {
	out, _ := deepCopy(m).(map[string]any)
	return out
}

func deepCopy(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[k] = deepCopy(val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = deepCopy(val)
		}
		return out
	default:
		return v
	}
}

func nestedMap(m map[string]any, keys ...string) map[string]any {
	current := m
	for _, key := range keys {
		next, ok := current[key].(map[string]any)
		if !ok {
			return nil
		}
		current = next
	}

	return current
}

// AM never returns a stored secret, so a masked value in desired matches.
func matches(desired, current any) bool {
	switch d := desired.(type) {
	case nil:
		return true
	case map[string]any:
		return matchesMap(d, current)
	case []any:
		return matchesSlice(d, current)
	case string:
		return matchesString(d, current)
	case bool:
		c, ok := current.(bool)
		return (ok && c == d) || (current == nil && !d)
	default:
		return fmt.Sprint(desired) == fmt.Sprint(current)
	}
}

func matchesMap(d map[string]any, current any) bool {
	c, ok := current.(map[string]any)
	if !ok {
		return len(d) == 0 && current == nil
	}
	for key, value := range d {
		if !matches(value, c[key]) {
			return false
		}
	}

	return true
}

func matchesSlice(d []any, current any) bool {
	c, ok := current.([]any)
	if !ok {
		return len(d) == 0 && current == nil
	}
	if len(d) != len(c) {
		return false
	}
	for i := range d {
		if !matches(d[i], c[i]) {
			return false
		}
	}

	return true
}

func matchesString(d string, current any) bool {
	if d == maskedValue {
		return true
	}
	c, ok := current.(string)
	if !ok {
		return d == "" && current == nil
	}
	if d == c {
		return true
	}
	var dj, cj map[string]any
	if json.Unmarshal([]byte(d), &dj) == nil && json.Unmarshal([]byte(c), &cj) == nil {
		return matches(dj, cj)
	}

	return false
}

func maskedPath(v any, path string) string {
	switch t := v.(type) {
	case map[string]any:
		for key, value := range t {
			if p := maskedPath(value, strings.TrimPrefix(path+"."+key, ".")); p != "" {
				return p
			}
		}
	case []any:
		for i, value := range t {
			if p := maskedPath(value, fmt.Sprintf("%s[%d]", path, i)); p != "" {
				return p
			}
		}
	case string:
		var nested map[string]any
		if strings.HasPrefix(t, "{") && json.Unmarshal([]byte(t), &nested) == nil {
			return maskedPath(nested, path)
		}
		if redact.ContainsMask(t) {
			return path
		}
	}

	return ""
}

// refuseMasked refuses (exit 2) an update whose body holds a masked value
// (whole or partial) that the current object does not hold at the same path.
// AM puts back a secret it masked itself when the same mask comes back, but
// a value that only gctl masked in its printed output is one AM returns in
// clear: sent back, the mask would be stored as the secret.
func refuseMasked(what string, body, current any) error {
	var paths []string

	unrestorableMasked(body, current, "", &paths)
	if len(paths) == 0 {
		return nil
	}

	sort.Strings(paths)

	shown := paths
	if len(shown) > 5 {
		shown = shown[:5]
	}

	return clierr.Usage("%s: cannot update it, because %d field(s) hold a value gctl masked (%s) where AM holds another "+
		"value; nothing was sent", clierr.Sanitize(what), len(paths), clierr.Sanitize(strings.Join(shown, ", "))).
		WithHint("an export printed to stdout is redacted: export with 'gctl am domain export <id> -f <file>' to keep " +
			"the values, or put the real values in the file")
}

// unrestorableMasked appends to out each path where desired holds a masked
// value and current holds a different one. A string holding a JSON object
// (an AM plugin configuration) is compared field by field.
func unrestorableMasked(desired, current any, path string, out *[]string) {
	switch d := desired.(type) {
	case map[string]any:
		c, _ := current.(map[string]any)
		for key, value := range d {
			unrestorableMasked(value, c[key], strings.TrimPrefix(path+"."+key, "."), out)
		}
	case []any:
		c, _ := current.([]any)
		for i, value := range d {
			var cur any
			if i < len(c) {
				cur = c[i]
			}
			unrestorableMasked(value, cur, fmt.Sprintf("%s[%d]", path, i), out)
		}
	case string:
		var nested map[string]any
		if strings.HasPrefix(d, "{") && json.Unmarshal([]byte(d), &nested) == nil {
			var cur map[string]any
			if c, ok := current.(string); ok {
				_ = json.Unmarshal([]byte(c), &cur)
			}
			unrestorableMasked(nested, cur, path, out)

			return
		}
		if redact.ContainsMask(d) && d != current {
			*out = append(*out, path)
		}
	}
}

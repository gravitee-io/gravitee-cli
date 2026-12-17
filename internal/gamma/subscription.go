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

package gamma

import (
	"bytes"
	"encoding/json"
	"net/url"
	"sort"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/redact"
	"gravitee.io/gctl/internal/secretout"
)

// SubscriptionService covers the subscriptions of an AI proxy and their API
// keys (wp11-platform). The AIM detail and the key renewal return the
// plaintext key under "key", which the generic deny-list keeps (a listed
// non-secret, WP11 SB-SUB-1): every method here masks it explicitly.
type SubscriptionService interface {
	// ListProxySubscriptions is GET {PX}/subscriptions (Spring page); a
	// non-empty status is sent as ?status= (filters server-side, VERIFIED
	// live; ?statuses= is ignored).
	ListProxySubscriptions(t ProxyType, apiID string, opts ListOpts, status string) (Page, error)
	// GetProxySubscription is GET {PX}/subscriptions/{subId}; apiKeys[].key
	// is masked.
	GetProxySubscription(t ProxyType, apiID, subID string) ([]byte, error)
	// CreateProxySubscription is POST {PX}/subscriptions {applicationId, planId}.
	CreateProxySubscription(t ProxyType, apiID, applicationID, planID string) ([]byte, error)
	// ProxySubscriptionAction is POST {PX}/subscriptions/{subId}/<action>.
	ProxySubscriptionAction(t ProxyType, apiID, subID, action string, body any) ([]byte, error)
	// ExportProxySubscriptions is GET {PX}/subscriptions/_export[?status=]
	// (CSV, value patterns masked). With no status, 4.14.3 exports only
	// PENDING, ACCEPTED and PAUSED subscriptions, as the list does.
	ExportProxySubscriptions(t ProxyType, apiID, status string) ([]byte, error)
	// RenewProxySubscriptionKey is POST …/api-keys/_renew; the new key is
	// masked in the response.
	RenewProxySubscriptionKey(t ProxyType, apiID, subID string) ([]byte, error)
	// ProxySubscriptionKeyAction is POST …/api-keys/{keyId}/<action> for
	// _revoke and _set_expiry.
	ProxySubscriptionKeyAction(t ProxyType, apiID, subID, keyID, action string, body any) ([]byte, error)
	// SubscriptionAPIKeys is GET {V2}/apis/{id}/subscriptions/{subId}/api-keys
	// with every data[].key masked.
	SubscriptionAPIKeys(apiID, subID string) ([]byte, error)
	// RevealSubscriptionAPIKey returns the newest usable key of the
	// subscription (or keyID when set) as a Secret, and its id (T10).
	RevealSubscriptionAPIKey(apiID, subID, keyID string) (secretout.Secret, string, error)
}

// Subscription actions accepted by ProxySubscriptionAction.
const (
	SubAccept        = "_accept"
	SubReject        = "_reject"
	SubPause         = "_pause"
	SubResume        = "_resume"
	SubClose         = "_close"
	SubTransfer      = "_transfer"
	SubChangeEndDate = "_change_end_date"
	KeyRevoke        = "_revoke"
	KeySetExpiry     = "_set_expiry"
)

var (
	subActions = map[string]bool{
		SubAccept: true, SubReject: true, SubPause: true, SubResume: true,
		SubClose: true, SubTransfer: true, SubChangeEndDate: true,
	}
	keyActions = map[string]bool{KeyRevoke: true, KeySetExpiry: true}
)

// ListProxySubscriptions implements SubscriptionService.
func (s *service) ListProxySubscriptions(t ProxyType, apiID string, opts ListOpts, status string) (Page, error) {
	if err := checkProxyType(t); err != nil {
		return Page{}, err
	}

	extra := url.Values{}
	if status != "" {
		extra.Set("status", status)
	}

	page, err := s.list(s.px(t, apiID).Lit("subscriptions"), SpringPage{}, opts, extra)
	if err != nil {
		return Page{}, err
	}

	for i, item := range page.Items {
		if page.Items[i], err = maskKeys(item, "apiKeys"); err != nil {
			return Page{}, err
		}
	}

	return page, nil
}

// GetProxySubscription implements SubscriptionService.
func (s *service) GetProxySubscription(t ProxyType, apiID, subID string) ([]byte, error) {
	if err := checkProxyType(t); err != nil {
		return nil, err
	}

	data, err := s.get(s.px(t, apiID).Lit("subscriptions").ID(subID).Build())
	if err != nil {
		return nil, err
	}

	return maskKeys(data, "apiKeys")
}

// CreateProxySubscription implements SubscriptionService.
func (s *service) CreateProxySubscription(t ProxyType, apiID, applicationID, planID string) ([]byte, error) {
	if err := checkProxyType(t); err != nil {
		return nil, err
	}

	path, err := s.px(t, apiID).Lit("subscriptions").Build()

	data, err := s.post(path, err, map[string]string{"applicationId": applicationID, "planId": planID})
	if err != nil {
		return nil, err
	}

	return maskKeys(data, "apiKeys")
}

// ProxySubscriptionAction implements SubscriptionService.
func (s *service) ProxySubscriptionAction(t ProxyType, apiID, subID, action string, body any) ([]byte, error) {
	if err := checkProxyType(t); err != nil {
		return nil, err
	}

	if !subActions[action] {
		return nil, clierr.Usage("unknown subscription action %q", clierr.Sanitize(action))
	}

	path, err := s.px(t, apiID).Lit("subscriptions").ID(subID).Lit(action).Build()

	data, err := s.post(path, err, body)
	if err != nil {
		return nil, err
	}

	return maskKeys(data, "apiKeys")
}

// ExportProxySubscriptions implements SubscriptionService.
func (s *service) ExportProxySubscriptions(t ProxyType, apiID, status string) ([]byte, error) {
	if err := checkProxyType(t); err != nil {
		return nil, err
	}

	return s.getText(s.px(t, apiID).Lit("subscriptions", "_export").Query("status", status).Build())
}

// RenewProxySubscriptionKey implements SubscriptionService.
func (s *service) RenewProxySubscriptionKey(t ProxyType, apiID, subID string) ([]byte, error) {
	if err := checkProxyType(t); err != nil {
		return nil, err
	}

	path, err := s.px(t, apiID).Lit("subscriptions").ID(subID).Lit("api-keys", "_renew").Build()

	data, err := s.post(path, err, nil)
	if err != nil {
		return nil, err
	}

	return maskKeys(data, "")
}

// ProxySubscriptionKeyAction implements SubscriptionService.
func (s *service) ProxySubscriptionKeyAction(t ProxyType, apiID, subID, keyID, action string, body any) ([]byte, error) {
	if err := checkProxyType(t); err != nil {
		return nil, err
	}

	if !keyActions[action] {
		return nil, clierr.Usage("unknown API key action %q", clierr.Sanitize(action))
	}

	path, err := s.px(t, apiID).Lit("subscriptions").ID(subID).Lit("api-keys").ID(keyID).Lit(action).Build()

	data, err := s.post(path, err, body)
	if err != nil {
		return nil, err
	}

	return maskKeys(data, "")
}

func (s *service) v2Keys(apiID, subID string) (string, error) {
	return s.v2().Lit("apis").ID(apiID).Lit("subscriptions").ID(subID).Lit("api-keys").Query("perPage", "100").Build()
}

// SubscriptionAPIKeys implements SubscriptionService.
func (s *service) SubscriptionAPIKeys(apiID, subID string) ([]byte, error) {
	data, err := s.get(s.v2Keys(apiID, subID))
	if err != nil {
		return nil, err
	}

	return maskKeys(data, "data")
}

// apiKey is one v2 API key, decoded in memory only.
type apiKey struct {
	ID        string `json:"id"`
	Key       string `json:"key"`
	CreatedAt string `json:"createdAt"`
	Revoked   bool   `json:"revoked"`
	Expired   bool   `json:"expired"`
}

// RevealSubscriptionAPIKey implements SubscriptionService. The raw body is
// decoded in memory; only the chosen key leaves, wrapped in a Secret.
func (s *service) RevealSubscriptionAPIKey(apiID, subID, keyID string) (secretout.Secret, string, error) {
	raw, err := s.getUnredacted(s.v2Keys(apiID, subID))
	if err != nil {
		return secretout.Secret{}, "", err
	}

	var env struct {
		Data []apiKey `json:"data"`
	}

	if err := json.Unmarshal(raw, &env); err != nil {
		return secretout.Secret{}, "", clierr.Invalid("failed to parse the API key list")
	}

	k, ok := pickKey(env.Data, keyID)
	if !ok {
		if keyID != "" {
			return secretout.Secret{}, "", clierr.NotFound("API key %q not found on subscription %q", clierr.Sanitize(keyID), clierr.Sanitize(subID))
		}

		return secretout.Secret{}, "", clierr.NotFound("subscription %q has no usable API key (all revoked or expired)", clierr.Sanitize(subID)).
			WithHint("renew one with 'gctl ai subscription key renew'")
	}

	if k.Key == "" {
		return secretout.Secret{}, "", clierr.Invalid("the server returned an empty API key")
	}

	return secretout.New(k.Key), k.ID, nil
}

// pickKey returns keyID, or the newest key that is neither revoked nor expired.
func pickKey(keys []apiKey, keyID string) (apiKey, bool) {
	if keyID != "" {
		for _, k := range keys {
			if k.ID == keyID {
				return k, true
			}
		}

		return apiKey{}, false
	}

	usable := make([]apiKey, 0, len(keys))

	for _, k := range keys {
		if !k.Revoked && !k.Expired {
			usable = append(usable, k)
		}
	}

	if len(usable) == 0 {
		return apiKey{}, false
	}

	sort.SliceStable(usable, func(i, j int) bool { return usable[i].CreatedAt > usable[j].CreatedAt })

	return usable[0], true
}

// maskKeys masks "key" in the objects of the array under field, or in the
// top-level object when field is "". Other content is untouched. The body
// was already redacted by the generic rules.
func maskKeys(data []byte, field string) ([]byte, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return data, nil
	}

	var doc map[string]any

	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	if err := dec.Decode(&doc); err != nil {
		// Not an object: nothing of this shape to mask.
		return data, nil //nolint:nilerr // a non-object body carries no key field
	}

	maskOne := func(o map[string]any) {
		if v, ok := o["key"].(string); ok && v != "" {
			o["key"] = redact.Mask
		}
	}

	if field == "" {
		maskOne(doc)
	} else if arr, ok := doc[field].([]any); ok {
		for _, item := range arr {
			if o, ok := item.(map[string]any); ok {
				maskOne(o)
			}
		}
	}

	return redact.Marshal(doc)
}

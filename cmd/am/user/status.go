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

package user

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

// accessHelp is shared by the user commands that disable, enable or delete a
// user: what each one does to the access the user already has.
const accessHelp = `
Disabling is not deletion. A disabled user stays in the security domain with
its profile, roles and credentials, and can be enabled again; AM refuses its
new logins. gctl disables through the user status route ('am user disable',
'am user update --enabled false', 'am user lock'), on which AM is expected to
delete the tokens it issued to the user (AM's behaviour: gctl cannot list a
domain user's OAuth tokens to confirm it), so an API on an OAUTH2 (token
introspection) plan rejects them on the next call. An API on a JWT plan checks a token offline
(signature and expiry): it keeps accepting a JWT already issued until the token
expires, plus the gateway's fixed 60 s clock-skew allowance. Keep access token
lifetimes short, or use an OAUTH2 plan where access must end at once.

To remove a person's access for good:
  1. transfer what they own first: an APIM console account that is primary
     owner of an API or application cannot be deleted (transfer ownership in
     the Console; gctl has no transfer command);
  2. delete the user ('gctl am user delete'; and 'gctl apim user delete' for
     their console account). AM deletes the user's tokens with it;
  3. revoke what is not tied to the user: deleting an APIM application closes
     its subscriptions and revokes its API keys ('gctl apim app delete'), or
     close one subscription ('gctl apim subscription close'); revoke console
     personal access tokens ('gctl apim user token delete').`

func newDisableCmd(f *factory.Factory, domainID *string) *cobra.Command {
	var revoke bool

	cmd := &cobra.Command{
		Use:   "disable <userID>",
		Short: "Disable a user (new logins refused)",
		Long: `Disable a user through the AM user status route: AM refuses the user's new
logins and is expected to delete the tokens it issued to the user (AM's
behaviour; gctl cannot confirm it). 'gctl am user enable' reverses it.

--revoke-tokens (dangerous) revokes consents, not tokens: it also revokes
every consent the user gave (DELETE .../users/<id>/consents), so the grants
behind refresh tokens are gone too, and prints what was revoked: the consents
it read first (id and client). AM has no route that lists a domain user's
OAuth tokens, so gctl neither revokes nor counts them one by one.
` + accessHelp,
		Example: `  gctl am user disable user-id --domain my-domain
  gctl am user disable user-id --domain my-domain --revoke-tokens -o json`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			if revoke {
				return runDisableRevoke(f, *domainID, args[0])
			}

			return runSetEnabled(f, *domainID, args[0], false)
		},
	}

	cmd.Flags().BoolVar(&revoke, "revoke-tokens", false, "Also revoke every consent the user gave (consents, not tokens) and print what was revoked")

	return cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunNone)
}

// revokedConsent is one consent revoked by disable --revoke-tokens.
type revokedConsent struct {
	ID       string `json:"id"`
	ClientID string `json:"clientId,omitempty"`
}

// disableResult is the output of disable --revoke-tokens (FB-33).
type disableResult struct {
	ID              string           `json:"id"`
	Status          string           `json:"status"`
	RevokedConsents []revokedConsent `json:"revokedConsents"`
	Tokens          string           `json:"tokens"`
}

// tokensNote says what gctl can and cannot report about OAuth tokens.
const tokensNote = "expected to be deleted by AM on the user status route (AM's behaviour: AM has no route that lists " +
	"a domain user's OAuth tokens, so gctl cannot confirm or count it); JWTs already issued stay valid on JWT plans " +
	"until they expire (+60 s)"

// runDisableRevoke reads the consents, disables the user, revokes every
// consent and prints what it revoked. A failure after the disable says
// that the user is disabled.
func runDisableRevoke(f *factory.Factory, domainID, userID string) error {
	consents, err := f.AM().ListUserConsents(domainID, userID)
	if err != nil {
		return err
	}

	if _, err = setStatus(f, domainID, userID, false); err != nil {
		return err
	}

	res := disableResult{ID: userID, Status: "disabled", RevokedConsents: []revokedConsent{}, Tokens: tokensNote}

	if len(consents) > 0 {
		if err = f.AM().RevokeAllUserConsents(domainID, userID); err != nil {
			return clierr.Classify(err).WithHint("the user is disabled, but its consents were not revoked: run " +
				"'gctl am user consent revoke-all --user-id <id> --domain <domain>'")
		}
	}

	for _, raw := range consents {
		var c revokedConsent
		if json.Unmarshal(raw, &c) == nil && c.ID != "" {
			res.RevokedConsents = append(res.RevokedConsents, revokedConsent{ID: clierr.Sanitize(c.ID), ClientID: clierr.Sanitize(c.ClientID)})
		}
	}

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if f.OutputFormat != printer.FormatTable {
		data, _ := json.Marshal(res)

		return p.PrintDetail(json.RawMessage(data))
	}

	p.PrintMessage("User '%s' disabled; %d consent(s) revoked; tokens %s.", userID, len(res.RevokedConsents), tokensNote)

	for _, c := range res.RevokedConsents {
		p.PrintMessage("  revoked consent %s (client %s)", c.ID, c.ClientID)
	}

	return nil
}

func newEnableCmd(f *factory.Factory, domainID *string) *cobra.Command {
	return &cobra.Command{
		Use:   "enable <userID>",
		Short: "Enable a disabled user",
		Long: `Enable a user through the AM user status route: the user can log in again.
Tokens deleted when the user was disabled stay deleted.
` + accessHelp,
		Example: `  gctl am user enable user-id --domain my-domain`,
		Args:    cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			return runSetEnabled(f, *domainID, args[0], true)
		},
	}
}

// setStatus sends enabled through the status route (PUT .../users/<id>/status),
// the route on which AM deletes a disabled user's tokens. The plain user PUT
// stores the flag without deleting them.
func setStatus(f *factory.Factory, domainID, userID string, enabled bool) (json.RawMessage, error) {
	raw, _ := json.Marshal(map[string]any{"enabled": enabled})

	return f.AM().UpdateUserStatus(domainID, userID, json.RawMessage(raw))
}

func runSetEnabled(f *factory.Factory, domainID, userID string, enabled bool) error {
	if _, err := setStatus(f, domainID, userID, enabled); err != nil {
		return err
	}

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if enabled {
		p.PrintMessage("User '%s' enabled.", userID)

		return nil
	}

	p.PrintMessage("User '%s' disabled.", userID)
	disabledNote(f)

	return nil
}

// disabledNote reminds on stderr that a disabled user is not deleted and that
// a JWT plan keeps accepting the tokens already issued.
func disabledNote(f *factory.Factory) {
	_, _ = fmt.Fprintln(f.IOStreams.Err, "Note: the user is disabled, not deleted; APIs on a JWT plan accept the JWTs "+
		"already issued until they expire (+60 s). See 'gctl am user disable --help' to remove access for good.")
}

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

package edge

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aileaf"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

func newDaemonAuthGroup(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("daemon-auth", "Inspect or change edge daemon authentication")
	aicmd.ROHelp(cmd, "Inspect edge daemon authentication", "")

	get := read(f, "get", "Show edge daemon authentication (secrets redacted)",
		"Show edge daemon authentication: configured, certificates and methods {mtls, keyless} "+
			"(GET {EDGE}/daemon-authentication). A warning goes to stderr when keyless is on: daemon traffic is "+
			"then unauthenticated.",
		"  gctl ai edge daemon-auth get -o json", aicmd.NoArgs,
		func(svc gamma.Service, _ []string) ([]byte, error) {
			data, err := svc.EdgeDaemonAuth()
			if err == nil && keylessOn(data) {
				// gctl-authored; it never quotes the server.
				aicmd.NewPrinter(f).Warn("keyless daemon authentication is on: daemon traffic is unauthenticated")
			}

			return data, err
		})

	cert := aicmd.GroupCmd("cert", "Inspect, enrol or remove the daemon certificate")
	aicmd.ROHelp(cert, "Inspect a daemon certificate", "")
	cert.AddCommand(newCertInspectCmd(f), newCertEnrolCmd(f), newCertRemoveCmd(f))

	cmd.AddCommand(get, newSetMethodsCmd(f), cert)

	return cmd
}

// methods is the {mtls, keyless} object of daemon authentication.
type methods struct {
	MTLS    bool `json:"mtls"`
	Keyless bool `json:"keyless"`
}

func daemonMethods(data []byte) (methods, error) {
	var doc struct {
		Methods methods `json:"methods"`
	}

	if err := json.Unmarshal(data, &doc); err != nil {
		return methods{}, clierr.New(clierr.CodeError, "the server response is not JSON").WithCause(err)
	}

	return doc.Methods, nil
}

func keylessOn(data []byte) bool {
	m, err := daemonMethods(data)

	return err == nil && m.Keyless
}

//nolint:gocognit,cyclop,funlen // one linear validate → plan → confirm → write → read-back sequence, kept in one place so the order is reviewable
func newSetMethodsCmd(f *factory.Factory) *cobra.Command {
	var (
		opts          aicmd.ConfirmOpts
		mtls, keyless string
	)

	cmd := &cobra.Command{
		Use:   "set-methods",
		Short: "Turn the daemon authentication methods on or off",
		Long: "Turn mTLS and keyless daemon authentication on or off (PUT {EDGE}/daemon-authentication/methods " +
			"with {mtls, keyless}). A method you do not pass keeps its current value; an unchanged request sends no " +
			"PUT. Dangerous: turning keyless on lets any daemon connect unauthenticated, turning mTLS off removes " +
			"certificate authentication. The command reads the methods back after the PUT and exits 6 if they differ.",
		Example: "  gctl ai edge daemon-auth set-methods --keyless off --dry-run -o json\n" +
			"  gctl ai edge daemon-auth set-methods --keyless off --confirm <token>",
		Args: aicmd.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			if mtls == "" && keyless == "" {
				return clierr.Usage("pass --mtls or --keyless (on|off)")
			}

			for flag, v := range map[string]string{"mtls": mtls, "keyless": keyless} {
				if v != "" {
					if err := aileaf.StringFlagEnum(flag, v, []string{"on", "off"}); err != nil {
						return err
					}
				}
			}

			svc, err := aileaf.Service(f)
			if err != nil {
				return err
			}

			before, err := svc.EdgeDaemonAuth()
			if err != nil {
				return err
			}

			cur, err := daemonMethods(before)
			if err != nil {
				return err
			}

			want := cur
			if mtls != "" {
				want.MTLS = mtls == "on"
			}

			if keyless != "" {
				want.Keyless = keyless == "on"
			}

			plan := aileaf.NewPlan(f, c, cmdmeta.TierDangerous)

			if want == cur {
				plan.Note("no change: the methods already have these values, no PUT is sent")

				if opts.DryRun {
					_, cerr := aicmd.Confirm(f, opts, plan)

					return cerr
				}

				return aicmd.PrintAction(f, aicmd.Action{ID: "daemon-authentication", Status: "unchanged",
					Target: targetPtr(f), Fields: map[string]any{"mtls": cur.MTLS, "keyless": cur.Keyless}})
			}

			if want.Keyless {
				plan.Note("keyless on: any daemon can connect without authentication")
			}

			plan.Add(aicmd.PlanItem{
				Action: "set", Method: "PUT", Path: "{EDGE}/daemon-authentication/methods", Kind: "DaemonAuthMethods",
				Description:  describeMethods(want),
				BeforeDigest: aicmd.BeforeDigest(before), BodyDigest: aicmd.BodyDigest(want),
			})
			plan.Add(aicmd.PlanItem{Action: "read-back", Method: "GET", Path: "{EDGE}/daemon-authentication"})

			proceed, err := aicmd.Confirm(f, opts, plan)
			if !proceed || err != nil {
				return err
			}

			if _, werr := svc.EdgeSetDaemonAuthMethods(want); werr != nil {
				return werr
			}

			after, err := svc.EdgeDaemonAuth()
			if err != nil {
				return err
			}

			got, err := daemonMethods(after)
			if err != nil {
				return err
			}

			if got != want {
				return aileaf.ReadBackMismatch("the daemon methods are " + describeMethods(got))
			}

			return aicmd.PrintAction(f, aicmd.Action{ID: "daemon-authentication", Status: "methods-set",
				Target: targetPtr(f), Fields: map[string]any{"mtls": got.MTLS, "keyless": got.Keyless}})
		},
	}

	cmd.Flags().StringVar(&mtls, "mtls", "", "mTLS daemon authentication: on or off")
	cmd.Flags().StringVar(&keyless, "keyless", "", "Keyless daemon authentication: on or off")
	cmdmeta.FlagEnum(cmd, "mtls", "on", "off")
	cmdmeta.FlagEnum(cmd, "keyless", "on", "off")
	aicmd.AddConfirmFlags(cmd, &opts)
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	cmdmeta.VerifiedOn(cmd, cmdmeta.VerifiedScratch) // drift check: proved on the scratch stack (07 P1b-8)

	return cmd
}

func describeMethods(m methods) string {
	onOff := func(b bool) string {
		if b {
			return "on"
		}

		return "off"
	}

	return "mtls " + onOff(m.MTLS) + ", keyless " + onOff(m.Keyless)
}

func readPEM(f *factory.Factory, file string) (string, error) {
	data, err := aileaf.ReadInput(f, file)
	if err != nil {
		return "", err
	}

	pemText := strings.TrimSpace(string(data))
	if !strings.HasPrefix(pemText, "-----BEGIN CERTIFICATE-----") {
		return "", clierr.Usage("the file is not a PEM certificate (it must start with -----BEGIN CERTIFICATE-----)").
			WithHint("pass the daemon's leaf certificate, never a private key")
	}

	return pemText, nil
}

func newCertInspectCmd(f *factory.Factory) *cobra.Command {
	var file string

	cmd := &cobra.Command{
		Use:   "inspect",
		Short: "Inspect a daemon certificate without enrolling it",
		Long: "Inspect a PEM leaf certificate as the edge module would enrol it (POST " +
			"{EDGE}/daemon-authentication/certificate/_validate; nothing is saved): {thumbprint, subject, issuer, " +
			"notAfter}. A CA certificate is refused by the server (exit 7).",
		Example: "  gctl ai edge daemon-auth cert inspect -f daemon.crt -o json",
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			pemText, err := readPEM(f, file)
			if err != nil {
				return err
			}

			svc, err := aileaf.Service(f)
			if err != nil {
				return err
			}

			data, err := svc.EdgeInspectCertificate(pemText)
			if err != nil {
				return err
			}

			return aileaf.PrintObject(f, data)
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "The PEM certificate; - for stdin")
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func newCertEnrolCmd(f *factory.Factory) *cobra.Command {
	var (
		opts aicmd.ConfirmOpts
		file string
	)

	cmd := &cobra.Command{
		Use:   "enrol",
		Short: "Enrol the daemon certificate",
		Long: "Enrol a PEM leaf certificate for mTLS daemon authentication (PUT " +
			"{EDGE}/daemon-authentication/certificate). The command reads daemon authentication first: when a " +
			"certificate with the same thumbprint (base64url SHA-256 of the DER, as the edge module computes it) is " +
			"already enrolled it reports status unchanged and sends nothing, because the server refuses a second " +
			"enrolment. Otherwise the certificate is inspected (POST …/_validate), so an invalid one is refused " +
			"before the plan. Dangerous: it changes who may connect as the daemon, and the edge module redeploys " +
			"its configuration. The command reads daemon authentication back and exits 6 if the certificate is " +
			"not listed.",
		Example: "  gctl ai edge daemon-auth cert enrol -f daemon.crt --dry-run -o json\n" +
			"  gctl ai edge daemon-auth cert enrol -f daemon.crt --confirm <token>",
		Args: aicmd.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			pemText, err := readPEM(f, file)
			if err != nil {
				return err
			}

			svc, err := aileaf.Service(f)
			if err != nil {
				return err
			}

			before, err := svc.EdgeDaemonAuth()
			if err != nil {
				return err
			}

			plan := aileaf.NewPlan(f, c, cmdmeta.TierDangerous)

			if done, uerr := enrolUnchanged(f, opts, plan, before, pemText); done {
				return uerr
			}

			inspected, err := svc.EdgeInspectCertificate(pemText)
			if err != nil {
				return err
			}

			thumb, _ := decodeField(inspected, "thumbprint")

			plan.Add(aicmd.PlanItem{
				Action: "enrol", Method: "PUT", Path: "{EDGE}/daemon-authentication/certificate", Kind: "DaemonCertificate",
				ID: thumb, BeforeDigest: aicmd.BeforeDigest(before), BodyDigest: aicmd.BodyDigest(pemText),
			})
			plan.Add(aicmd.PlanItem{Action: "read-back", Method: "GET", Path: "{EDGE}/daemon-authentication"})

			proceed, err := aicmd.Confirm(f, opts, plan)
			if !proceed || err != nil {
				return err
			}

			if _, werr := svc.EdgeEnrolCertificate(pemText); werr != nil {
				return werr
			}

			after, err := svc.EdgeDaemonAuth()
			if err != nil {
				return err
			}

			return enrolReadBack(f, before, after, thumb)
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "The PEM leaf certificate; - for stdin")
	aicmd.AddConfirmFlags(cmd, &opts)
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	cmdmeta.VerifiedOn(cmd, cmdmeta.VerifiedScratch) // drift check: proved on the scratch stack (07 P1b-8)

	return cmd
}

func newCertRemoveCmd(f *factory.Factory) *cobra.Command {
	var opts aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "remove <certificateId>",
		Short: "Remove a daemon certificate",
		Long: "Remove an enrolled daemon certificate (DELETE {EDGE}/daemon-authentication/certificate/{id}). The " +
			"command first checks that daemon authentication lists the id (exit 5 otherwise, nothing sent), then " +
			"reads it back after the DELETE and exits 6 if it is still listed. Dangerous: a daemon that presents it " +
			"can no longer connect over mTLS.",
		Example: "  gctl ai edge daemon-auth cert remove <certificateId> --dry-run -o json\n" +
			"  gctl ai edge daemon-auth cert remove <certificateId> --confirm <token>",
		Args: aicmd.ExactArgs("certificateId"),
		RunE: func(c *cobra.Command, args []string) error {
			id := args[0]
			if err := aileaf.ValidateID("certificate id", id); err != nil {
				return err
			}

			svc, err := aileaf.Service(f)
			if err != nil {
				return err
			}

			before, err := svc.EdgeDaemonAuth()
			if err != nil {
				return err
			}

			if !listsCertificate(before, id) {
				return clierr.NotFound("daemon authentication lists no certificate with this id").
					WithHint("run 'gctl ai edge daemon-auth get' to see the enrolled certificates")
			}

			plan := aileaf.NewPlan(f, c, cmdmeta.TierDangerous)
			plan.Add(aicmd.PlanItem{
				Action: "remove", Method: "DELETE", Path: "{EDGE}/daemon-authentication/certificate/" + id,
				Kind: "DaemonCertificate", ID: id, BeforeDigest: aicmd.BeforeDigest(before),
			})
			plan.Add(aicmd.PlanItem{Action: "read-back", Method: "GET", Path: "{EDGE}/daemon-authentication"})

			proceed, err := aicmd.Confirm(f, opts, plan)
			if !proceed || err != nil {
				return err
			}

			if werr := svc.EdgeRemoveCertificate(id); werr != nil {
				return werr
			}

			after, err := svc.EdgeDaemonAuth()
			if err != nil {
				return err
			}

			if listsCertificate(after, id) {
				return aileaf.ReadBackMismatch("the certificate is still listed")
			}

			return aicmd.PrintAction(f, aicmd.Action{ID: id, Status: "removed", Target: targetPtr(f),
				Fields: map[string]any{"certificates": certCount(after)}})
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	cmdmeta.VerifiedOn(cmd, cmdmeta.VerifiedScratch) // drift check: proved on the scratch stack (07 P1b-8)

	return cmd
}

// certificates returns the certificates array of daemon authentication.
func certificates(data []byte) []any {
	var doc struct {
		Certificates []any `json:"certificates"`
	}

	_ = json.Unmarshal(data, &doc)

	return doc.Certificates
}

func certCount(data []byte) int {
	return len(certificates(data))
}

// enrolUnchanged handles a certificate whose thumbprint daemon
// authentication already lists: status unchanged (a dry run prints the plan
// with zero items), nothing sent. done is false when the certificate is new.
func enrolUnchanged(f *factory.Factory, opts aicmd.ConfirmOpts, plan *aicmd.Plan, before []byte, pemText string) (bool, error) {
	local := pemThumbprint(pemText)

	certID, ok := certificateWith(before, "thumbprint", local)
	if !ok {
		return false, nil
	}

	plan.Note("no change: a certificate with this thumbprint is already enrolled, nothing is sent")

	if opts.DryRun {
		_, err := aicmd.Confirm(f, opts, plan)

		return true, err
	}

	return true, aicmd.PrintAction(f, aicmd.Action{ID: local, Status: "unchanged", Target: targetPtr(f),
		Fields: map[string]any{"certificateId": certID, "certificates": certCount(before)}})
}

// enrolReadBack checks that daemon authentication lists the certificate the
// module inspected (by thumbprint; by a grown count when the module returned
// none) and prints the result with the new entry's id.
func enrolReadBack(f *factory.Factory, before, after []byte, thumb string) error {
	certID, listed := certificateWith(after, "thumbprint", thumb)
	if thumb == "" {
		listed = certCount(after) > certCount(before)
	}

	if !listed {
		return aileaf.ReadBackMismatch("the certificate is not listed in daemon authentication")
	}

	fields := map[string]any{"certificates": certCount(after)}
	if certID != "" {
		fields["certificateId"] = certID
	}

	return aicmd.PrintAction(f, aicmd.Action{ID: thumb, Status: "enrolled", Target: targetPtr(f), Fields: fields})
}

// certificateWith finds the certificate entry whose key (id or thumbprint,
// DaemonAuthenticationResponse.CertificateResponse of the edge 3.0.1 module)
// equals value, and returns that entry's id.
func certificateWith(data []byte, key, value string) (string, bool) {
	if value == "" {
		return "", false
	}

	for _, c := range certificates(data) {
		n, _ := c.(map[string]any)
		if s, _ := n[key].(string); s == value {
			id, _ := n["id"].(string)

			return id, true
		}
	}

	return "", false
}

// listsCertificate reports whether daemon authentication lists a certificate
// with this id (the {certificateId} of DELETE …/certificate/{certificateId}).
func listsCertificate(data []byte, id string) bool {
	_, ok := certificateWith(data, "id", id)

	return ok
}

// pemThumbprint is the edge module's thumbprint of the first certificate of
// a PEM: base64url (no padding) of the SHA-256 of its DER (live 4.14.3,
// spikes.md WP1-R2S2). "" when the PEM does not decode.
func pemThumbprint(text string) string {
	block, _ := pem.Decode([]byte(text))
	if block == nil || block.Type != "CERTIFICATE" {
		return ""
	}

	sum := sha256.Sum256(block.Bytes)

	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func decodeField(data []byte, key string) (string, error) {
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return "", err
	}

	s, _ := m[key].(string)

	return s, nil
}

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
	"os"
	"time"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
)

type createOptions struct {
	factory       *factory.Factory
	email         string
	firstName     string
	lastName      string
	password      string
	passwordStdin bool
	jwtSecret     string
}

func newCreateCmd(f *factory.Factory) *cobra.Command {
	opts := &createOptions{factory: f}

	cmd := &cobra.Command{
		Use:   "create --email <email> --firstname <f> --lastname <l> --jwt-secret <secret>",
		Short: "Create a console user with a password",
		Long: `Create an APIM console user end to end: pre-register the user, then finalize
their registration with a password.

Finalizing requires a registration token signed with the server's jwt.secret.
Pass it with --jwt-secret, or set GCTL_APIM_JWT_SECRET to keep it out of the
process list. If the finalize step fails, the pre-registered user is removed.
This is a local-stack / lab workflow — production users should be invited via
the UI.`,
		Example: `  gctl apim user create --email test@example.com --firstname Test --lastname User \
    --password-stdin --jwt-secret my-jwt-secret`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			return opts.run()
		},
	}

	cmd.Flags().StringVar(&opts.email, "email", "", "User email (required)")
	cmd.Flags().StringVar(&opts.firstName, "firstname", "", "User first name (required)")
	cmd.Flags().StringVar(&opts.lastName, "lastname", "", "User last name (required)")
	cmd.Flags().StringVar(&opts.password, "password", "", "Password (use --password-stdin to avoid leaks)")
	cmd.Flags().BoolVar(&opts.passwordStdin, "password-stdin", false, "Read password from stdin")
	cmd.Flags().StringVar(&opts.jwtSecret, "jwt-secret", "", "Server jwt.secret, used to mint the registration token (default: GCTL_APIM_JWT_SECRET)")
	_ = cmd.MarkFlagRequired("email")
	_ = cmd.MarkFlagRequired("firstname")
	_ = cmd.MarkFlagRequired("lastname")

	return cmd
}

func (o *createOptions) run() error {
	f := o.factory

	jwtSecret := o.jwtSecret
	if jwtSecret == "" {
		jwtSecret = os.Getenv("GCTL_APIM_JWT_SECRET")
	}
	if jwtSecret == "" {
		return fmt.Errorf("--jwt-secret or GCTL_APIM_JWT_SECRET is required")
	}

	password, err := cmdutil.ResolvePassword(
		o.password,
		o.passwordStdin,
		fmt.Sprintf("Password for %s: ", o.email),
		f.IOStreams.In,
		f.IOStreams.Err,
	)
	if err != nil {
		return err
	}

	created, err := f.APIM().PreRegisterUser(apim.PreRegisterUser{
		Email:     o.email,
		FirstName: o.firstName,
		LastName:  o.lastName,
	})
	if err != nil {
		return err
	}

	userID, err := userIDFrom(created)
	if err != nil {
		return err
	}

	token, err := mintRegistrationToken(jwtSecret, userID, time.Now())
	if err != nil {
		return err
	}

	data, err := f.APIM().FinalizeRegistration(apim.FinalizeRegistration{
		Token:     token,
		Password:  password,
		FirstName: o.firstName,
		LastName:  o.lastName,
	})
	if err != nil {
		if delErr := f.APIM().DeleteUser(userID); delErr != nil {
			return fmt.Errorf("finalizing the registration failed: %w; removing the pre-registered user %s also failed: %w", err, userID, delErr)
		}
		return fmt.Errorf("finalizing the registration failed, so the pre-registered user was removed: %w", err)
	}

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	return p.PrintDetail(data)
}

func userIDFrom(data json.RawMessage) (string, error) {
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return "", fmt.Errorf("parse pre-register response: %w", err)
	}

	id, _ := m["id"].(string)
	if id == "" {
		return "", fmt.Errorf("pre-register response missing user id")
	}

	return id, nil
}

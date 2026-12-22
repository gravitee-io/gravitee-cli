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

package aicmd

import (
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"gravitee.io/gctl/internal/clierr"
)

// createVerbs are the leaves that make a new object from their flags.
var createVerbs = map[string]bool{"create": true, "import": true, "add": true, "duplicate": true}

// emptyAllowed are the create flags whose empty value means something
// (no description).
var emptyAllowed = map[string]bool{"description": true, "summary": true}

// CheckEmptyCreateFlags refuses (exit 2) a create whose string flag is
// given with an empty value: '--agent ""' would otherwise read as "no
// agent" and create an object without the reference the caller meant to
// set (a shell variable that expanded to nothing).
func CheckEmptyCreateFlags(cmd *cobra.Command) error {
	if !createVerbs[cmd.Name()] {
		return nil
	}

	var err error

	cmd.Flags().Visit(func(fl *pflag.Flag) {
		if err != nil || fl.Value.Type() != "string" || emptyAllowed[fl.Name] {
			return
		}

		if strings.TrimSpace(fl.Value.String()) == "" {
			err = clierr.Usage("--%s is empty: give a value, or leave the flag out", fl.Name).
				WithHint("an empty value often comes from a shell variable that is not set; nothing was sent")
		}
	})

	return err
}

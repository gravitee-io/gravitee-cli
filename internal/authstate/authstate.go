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

// Package authstate remembers which contexts were last refused with HTTP
// 401, so `gctl context list` can mark a context whose token no longer works
// (acceptance gap F-C1). The file sits next to the config file, holds only
// context names, products and times (never a URL or token) and is written
// with mode 0600.
package authstate

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// FileName is the state file in the config directory.
const FileName = "auth-failures.json"

// Failure is one context's last authentication failure.
type Failure struct {
	Product string `json:"product"`
	At      string `json:"at"`
}

func path(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), FileName)
}

// Load returns the recorded failures by context name; a missing or unreadable
// file is no failure.
func Load(configPath string) map[string]Failure {
	out := map[string]Failure{}
	if configPath == "" {
		return out
	}

	data, err := os.ReadFile(path(configPath)) //nolint:gosec // gctl's own state file next to its config
	if err != nil {
		return out
	}

	_ = json.Unmarshal(data, &out)

	return out
}

// Mark records that context was refused with 401 for product.
func Mark(configPath, context, product string, now time.Time) error {
	if configPath == "" || context == "" {
		return nil
	}

	all := Load(configPath)
	all[context] = Failure{Product: product, At: now.UTC().Format(time.RFC3339)}

	return save(configPath, all)
}

// Clear forgets a context's failure (a later call succeeded, or the context
// was logged in again). It writes nothing when there is nothing to forget.
func Clear(configPath, context string) error {
	if configPath == "" || context == "" {
		return nil
	}

	all := Load(configPath)
	if _, ok := all[context]; !ok {
		return nil
	}

	delete(all, context)

	if len(all) == 0 {
		err := os.Remove(path(configPath))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}

		return err
	}

	return save(configPath, all)
}

func save(configPath string, all map[string]Failure) error {
	data, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		return err
	}

	return os.WriteFile(path(configPath), append(data, '\n'), 0o600)
}

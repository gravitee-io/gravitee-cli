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

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/deploy"
)

// chartMeta is the part of Chart.yaml (and requirements.yaml) we read.
type chartMeta struct {
	Name         string `yaml:"name"`
	Version      string `yaml:"version"`
	AppVersion   string `yaml:"appVersion"`
	Dependencies []struct {
		Name  string `yaml:"name"`
		Alias string `yaml:"alias"`
	} `yaml:"dependencies"`
}

// loadChart reads an untarred chart directory (helm pull --untar) and
// builds its known-keys model.
func loadChart(dir string) (*deploy.ChartKeys, error) {
	var meta chartMeta
	if err := readYAML(filepath.Join(dir, "Chart.yaml"), &meta); err != nil {
		return nil, err
	}

	var req chartMeta
	if _, err := os.Stat(filepath.Join(dir, "requirements.yaml")); err == nil {
		if err := readYAML(filepath.Join(dir, "requirements.yaml"), &req); err != nil {
			return nil, err
		}
	}

	subcharts := []string{}

	for _, d := range append(meta.Dependencies, req.Dependencies...) {
		name := d.Name
		if d.Alias != "" {
			name = d.Alias
		}

		subcharts = append(subcharts, name)
	}

	values, err := os.ReadFile(filepath.Join(dir, "values.yaml"))
	if err != nil {
		return nil, err
	}

	templates, err := readTemplates(filepath.Join(dir, "templates"))
	if err != nil {
		return nil, err
	}

	return deploy.BuildChartKeys(meta.Name, meta.Version, meta.AppVersion, values, templates, subcharts)
}

func readYAML(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}

	if err := yaml.Unmarshal(data, v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}

	return nil
}

func readTemplates(dir string) ([][]byte, error) {
	var paths []string

	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if !d.IsDir() && (strings.HasSuffix(p, ".yaml") || strings.HasSuffix(p, ".tpl") || strings.HasSuffix(p, ".txt")) {
			paths = append(paths, p)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.Strings(paths)

	out := make([][]byte, 0, len(paths))

	for _, p := range paths {
		data, err := os.ReadFile(p) //nolint:gosec // generator input chosen by the maintainer
		if err != nil {
			return nil, err
		}

		out = append(out, data)
	}

	return out, nil
}

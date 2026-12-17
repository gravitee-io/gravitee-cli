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

// MockPlugin is the test double for PluginService. An unset func field fails with errNotMocked.
type MockPlugin struct {
	PluginListFunc   func(kind string) (Page, error)
	PluginGetFunc    func(kind, id string) ([]byte, error)
	PluginSchemaFunc func(kind, id string) ([]byte, error)
	PluginDocsFunc   func(kind, id string) ([]byte, error)
}

// PluginList implements PluginService.
func (m *MockPlugin) PluginList(kind string) (Page, error) {
	if m.PluginListFunc == nil {
		return Page{}, errNotMocked
	}

	return m.PluginListFunc(kind)
}

// PluginGet implements PluginService.
func (m *MockPlugin) PluginGet(kind, id string) ([]byte, error) {
	if m.PluginGetFunc == nil {
		return nil, errNotMocked
	}

	return m.PluginGetFunc(kind, id)
}

// PluginSchema implements PluginService.
func (m *MockPlugin) PluginSchema(kind, id string) ([]byte, error) {
	if m.PluginSchemaFunc == nil {
		return nil, errNotMocked
	}

	return m.PluginSchemaFunc(kind, id)
}

// PluginDocs implements PluginService.
func (m *MockPlugin) PluginDocs(kind, id string) ([]byte, error) {
	if m.PluginDocsFunc == nil {
		return nil, errNotMocked
	}

	return m.PluginDocsFunc(kind, id)
}

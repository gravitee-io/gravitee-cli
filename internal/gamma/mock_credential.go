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

// MockCredential is the test double for CredentialService. An unset func field fails with errNotMocked.
type MockCredential struct {
	CredentialListFunc      func(opts ListOpts) (Page, error)
	CredentialGetFunc       func(id string) ([]byte, error)
	CredentialConsumersFunc func(id string) ([]byte, error)
	CredentialCreateFunc    func(body any) ([]byte, error)
	CredentialUpdateFunc    func(id string, body any) ([]byte, error)
	CredentialRotateFunc    func(id string, body any) ([]byte, error)
	CredentialDeleteFunc    func(id string) error
}

// CredentialList implements CredentialService.
func (m *MockCredential) CredentialList(opts ListOpts) (Page, error) {
	if m.CredentialListFunc == nil {
		return Page{}, errNotMocked
	}

	return m.CredentialListFunc(opts)
}

// CredentialGet implements CredentialService.
func (m *MockCredential) CredentialGet(id string) ([]byte, error) {
	if m.CredentialGetFunc == nil {
		return nil, errNotMocked
	}

	return m.CredentialGetFunc(id)
}

// CredentialConsumers implements CredentialService.
func (m *MockCredential) CredentialConsumers(id string) ([]byte, error) {
	if m.CredentialConsumersFunc == nil {
		return nil, errNotMocked
	}

	return m.CredentialConsumersFunc(id)
}

// CredentialCreate implements CredentialService.
func (m *MockCredential) CredentialCreate(body any) ([]byte, error) {
	if m.CredentialCreateFunc == nil {
		return nil, errNotMocked
	}

	return m.CredentialCreateFunc(body)
}

// CredentialUpdate implements CredentialService.
func (m *MockCredential) CredentialUpdate(id string, body any) ([]byte, error) {
	if m.CredentialUpdateFunc == nil {
		return nil, errNotMocked
	}

	return m.CredentialUpdateFunc(id, body)
}

// CredentialRotate implements CredentialService.
func (m *MockCredential) CredentialRotate(id string, body any) ([]byte, error) {
	if m.CredentialRotateFunc == nil {
		return nil, errNotMocked
	}

	return m.CredentialRotateFunc(id, body)
}

// CredentialDelete implements CredentialService.
func (m *MockCredential) CredentialDelete(id string) error {
	if m.CredentialDeleteFunc == nil {
		return errNotMocked
	}

	return m.CredentialDeleteFunc(id)
}

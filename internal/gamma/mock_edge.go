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

// MockEdge is the test double for EdgeService. An unset func field fails with errNotMocked.
type MockEdge struct {
	EdgeConfigurationFunc        func() ([]byte, error)
	EdgeValidationFunc           func() ([]byte, error)
	EdgeValidateDraftFunc        func(proxy any) ([]byte, error)
	EdgeSaveConfigurationFunc    func(section string, body any) ([]byte, error)
	EdgeDaemonFunc               func() ([]byte, error)
	EdgeDaemonAuthFunc           func() ([]byte, error)
	EdgeSetDaemonAuthMethodsFunc func(body any) ([]byte, error)
	EdgeInspectCertificateFunc   func(pem string) ([]byte, error)
	EdgeEnrolCertificateFunc     func(pem string) ([]byte, error)
	EdgeRemoveCertificateFunc    func(certificateID string) error
	EdgeAgentTemplatesFunc       func() (Page, error)
	EdgeAPIsFunc                 func(query string) (Page, error)
	EdgeAPIFunc                  func(apiID string) ([]byte, error)
	EdgeCreateAPIFunc            func(body any) ([]byte, error)
	EdgeAPISubscriptionsFunc     func(apiID, planID string) (Page, error)
	EdgePlatformURLsFunc         func() ([]byte, error)
}

// EdgeConfiguration implements EdgeService.
func (m *MockEdge) EdgeConfiguration() ([]byte, error) {
	if m.EdgeConfigurationFunc == nil {
		return nil, errNotMocked
	}

	return m.EdgeConfigurationFunc()
}

// EdgeValidation implements EdgeService.
func (m *MockEdge) EdgeValidation() ([]byte, error) {
	if m.EdgeValidationFunc == nil {
		return nil, errNotMocked
	}

	return m.EdgeValidationFunc()
}

// EdgeValidateDraft implements EdgeService.
func (m *MockEdge) EdgeValidateDraft(proxy any) ([]byte, error) {
	if m.EdgeValidateDraftFunc == nil {
		return nil, errNotMocked
	}

	return m.EdgeValidateDraftFunc(proxy)
}

// EdgeSaveConfiguration implements EdgeService.
func (m *MockEdge) EdgeSaveConfiguration(section string, body any) ([]byte, error) {
	if m.EdgeSaveConfigurationFunc == nil {
		return nil, errNotMocked
	}

	return m.EdgeSaveConfigurationFunc(section, body)
}

// EdgeDaemon implements EdgeService.
func (m *MockEdge) EdgeDaemon() ([]byte, error) {
	if m.EdgeDaemonFunc == nil {
		return nil, errNotMocked
	}

	return m.EdgeDaemonFunc()
}

// EdgeDaemonAuth implements EdgeService.
func (m *MockEdge) EdgeDaemonAuth() ([]byte, error) {
	if m.EdgeDaemonAuthFunc == nil {
		return nil, errNotMocked
	}

	return m.EdgeDaemonAuthFunc()
}

// EdgeSetDaemonAuthMethods implements EdgeService.
func (m *MockEdge) EdgeSetDaemonAuthMethods(body any) ([]byte, error) {
	if m.EdgeSetDaemonAuthMethodsFunc == nil {
		return nil, errNotMocked
	}

	return m.EdgeSetDaemonAuthMethodsFunc(body)
}

// EdgeInspectCertificate implements EdgeService.
func (m *MockEdge) EdgeInspectCertificate(pem string) ([]byte, error) {
	if m.EdgeInspectCertificateFunc == nil {
		return nil, errNotMocked
	}

	return m.EdgeInspectCertificateFunc(pem)
}

// EdgeEnrolCertificate implements EdgeService.
func (m *MockEdge) EdgeEnrolCertificate(pem string) ([]byte, error) {
	if m.EdgeEnrolCertificateFunc == nil {
		return nil, errNotMocked
	}

	return m.EdgeEnrolCertificateFunc(pem)
}

// EdgeRemoveCertificate implements EdgeService.
func (m *MockEdge) EdgeRemoveCertificate(certificateID string) error {
	if m.EdgeRemoveCertificateFunc == nil {
		return errNotMocked
	}

	return m.EdgeRemoveCertificateFunc(certificateID)
}

// EdgeAgentTemplates implements EdgeService.
func (m *MockEdge) EdgeAgentTemplates() (Page, error) {
	if m.EdgeAgentTemplatesFunc == nil {
		return Page{}, errNotMocked
	}

	return m.EdgeAgentTemplatesFunc()
}

// EdgeAPIs implements EdgeService.
func (m *MockEdge) EdgeAPIs(query string) (Page, error) {
	if m.EdgeAPIsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.EdgeAPIsFunc(query)
}

// EdgeAPI implements EdgeService.
func (m *MockEdge) EdgeAPI(apiID string) ([]byte, error) {
	if m.EdgeAPIFunc == nil {
		return nil, errNotMocked
	}

	return m.EdgeAPIFunc(apiID)
}

// EdgeCreateAPI implements EdgeService.
func (m *MockEdge) EdgeCreateAPI(body any) ([]byte, error) {
	if m.EdgeCreateAPIFunc == nil {
		return nil, errNotMocked
	}

	return m.EdgeCreateAPIFunc(body)
}

// EdgeAPISubscriptions implements EdgeService.
func (m *MockEdge) EdgeAPISubscriptions(apiID, planID string) (Page, error) {
	if m.EdgeAPISubscriptionsFunc == nil {
		return Page{}, errNotMocked
	}

	return m.EdgeAPISubscriptionsFunc(apiID, planID)
}

// EdgePlatformURLs implements EdgeService.
func (m *MockEdge) EdgePlatformURLs() ([]byte, error) {
	if m.EdgePlatformURLsFunc == nil {
		return nil, errNotMocked
	}

	return m.EdgePlatformURLsFunc()
}

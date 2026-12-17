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

import "net/url"

// ApplicationService covers the AIM application picker (wp11-platform).
// Applications are created with `gctl apim application create` or the
// Application apply kind.
type ApplicationService interface {
	// ListAIMApplications is GET {AIM}/applications (a bare array).
	ListAIMApplications() (Page, error)
}

// ListAIMApplications implements ApplicationService.
func (s *service) ListAIMApplications() (Page, error) {
	return s.list(s.aim().Lit("applications"), BareArray{}, ListOpts{All: true}, url.Values{})
}

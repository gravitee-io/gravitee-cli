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

// StudioService covers the STUDIO-only routes of MCP proxies (create,
// composition, upstream auth, FGA, unavailable items). Owned by wp3-mcp. A
// studio is read and deleted through the mcp-proxies routes (MCPService).
type StudioService interface {
	// CreateMCPStudio is POST {AIM}/mcp-studios.
	CreateMCPStudio(body any) ([]byte, error)
	// SetMCPStudioSpecification is PUT {AIM}/mcp-studios/{id}/specification
	// {specification, upstreamAuth?}. It changes the read-back on aim 6.0.0
	// (spike SB-MCP-3) and leaves the API NEED_REDEPLOY.
	SetMCPStudioSpecification(id string, body any) ([]byte, error)
	// SetMCPStudioFGA is PUT {AIM}/mcp-studios/{id}/fga {"enabled":…}.
	SetMCPStudioFGA(id string, enabled bool) ([]byte, error)
	// MCPStudioUnavailableItems is GET {AIM}/mcp-studios/{id}/unavailable-items.
	MCPStudioUnavailableItems(id string) ([]byte, error)
	// SetMCPStudioFilterToolsList is PUT {AIM}/mcp-studios/{id}/fga
	// {"enabled":true,"filterToolsList":…}: AIM keeps the tools/list filter
	// only while FGA is on (spike WP3-R2-1), so the body keeps FGA on.
	SetMCPStudioFilterToolsList(id string, filter bool) ([]byte, error)
	// UpdateStudioAPI is PUT {V2}/apis/{id} with a whole V4 API definition
	// (read with APIDefinition; the caller refuses one that holds a masked
	// secret): used to rewrite the endpoint target of a studio's API tools
	// (spike WP3-R2-1).
	UpdateStudioAPI(id string, body any) ([]byte, error)
}

// CreateMCPStudio implements StudioService.
func (s *service) CreateMCPStudio(body any) ([]byte, error) {
	p, err := s.aim().Lit("mcp-studios").Build()

	return s.post(p, err, body)
}

// SetMCPStudioSpecification implements StudioService.
func (s *service) SetMCPStudioSpecification(id string, body any) ([]byte, error) {
	p, err := s.aim().Lit("mcp-studios").ID(id).Lit("specification").Build()

	return s.mcpPut(p, err, body)
}

// SetMCPStudioFGA implements StudioService.
func (s *service) SetMCPStudioFGA(id string, enabled bool) ([]byte, error) {
	p, err := s.aim().Lit("mcp-studios").ID(id).Lit("fga").Build()

	return s.mcpPut(p, err, map[string]bool{"enabled": enabled})
}

// MCPStudioUnavailableItems implements StudioService.
func (s *service) MCPStudioUnavailableItems(id string) ([]byte, error) {
	return s.get(s.aim().Lit("mcp-studios").ID(id).Lit("unavailable-items").Build())
}

// SetMCPStudioFilterToolsList implements StudioService.
func (s *service) SetMCPStudioFilterToolsList(id string, filter bool) ([]byte, error) {
	p, err := s.aim().Lit("mcp-studios").ID(id).Lit("fga").Build()

	return s.mcpPut(p, err, map[string]bool{"enabled": true, "filterToolsList": filter})
}

// UpdateStudioAPI implements StudioService.
func (s *service) UpdateStudioAPI(id string, body any) ([]byte, error) {
	p, err := s.v2().Lit("apis").ID(id).Build()

	return s.mcpPut(p, err, body)
}

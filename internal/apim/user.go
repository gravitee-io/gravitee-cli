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

package apim

import (
	"encoding/json"
	"fmt"
	"net/url"
)

type UserService interface {
	ListUsers(query string) (json.RawMessage, error)
	GetUser(userID string) (json.RawMessage, error)
	DeleteUser(userID string) error
	PreRegisterUser(req PreRegisterUser) (json.RawMessage, error)
	FinalizeRegistration(req FinalizeRegistration) (json.RawMessage, error)
	AddUserRole(userID, scope, role string) (json.RawMessage, error)
}

type PreRegisterUser struct {
	Email     string
	FirstName string
	LastName  string
}

type FinalizeRegistration struct {
	Token     string
	Password  string
	FirstName string
	LastName  string
}

func (s *service) ListUsers(query string) (json.RawMessage, error) {
	path := s.orgV1("users")
	if query != "" {
		path = s.orgV1("users?" + url.Values{"q": {query}}.Encode())
	}

	data, err := s.client.Get(path)
	if err != nil {
		return nil, fmt.Errorf("user list failed: %w", err)
	}

	return raw(data), nil
}

func (s *service) GetUser(userID string) (json.RawMessage, error) {
	data, err := s.client.Get(s.orgV1("users/" + userID))
	if err != nil {
		return nil, fmt.Errorf("user get failed: %w", err)
	}

	return raw(data), nil
}

func (s *service) DeleteUser(userID string) error {
	if err := s.client.Delete(s.orgV1("users/" + userID)); err != nil {
		return fmt.Errorf("user delete failed: %w", err)
	}

	return nil
}

func (s *service) PreRegisterUser(req PreRegisterUser) (json.RawMessage, error) {
	body := map[string]any{
		"email":         req.Email,
		"firstname":     req.FirstName,
		"lastname":      req.LastName,
		"source":        "gravitee",
		"preRegistered": true,
	}

	data, err := s.client.Post(s.orgV1("users"), body)
	if err != nil {
		return nil, fmt.Errorf("user pre-registration failed: %w", err)
	}

	return raw(data), nil
}

func (s *service) FinalizeRegistration(req FinalizeRegistration) (json.RawMessage, error) {
	body := map[string]any{
		"token":     req.Token,
		"password":  req.Password,
		"firstname": req.FirstName,
		"lastname":  req.LastName,
	}

	data, err := s.client.Post(s.orgV1("users/registration/finalize"), body)
	if err != nil {
		return nil, fmt.Errorf("user registration finalize failed: %w", err)
	}

	return raw(data), nil
}

func (s *service) AddUserRole(userID, scope, role string) (json.RawMessage, error) {
	body := map[string]any{"scope": scope, "name": role}

	data, err := s.client.Post(s.orgV1("users/"+userID+"/roles"), body)
	if err != nil {
		return nil, fmt.Errorf("user role assignment failed: %w", err)
	}

	return raw(data), nil
}

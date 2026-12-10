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
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestMintRegistrationToken(t *testing.T) {
	secret := "s3cr3t"
	now := time.Unix(1_800_000_000, 0)
	token, err := mintRegistrationToken(secret, "user-1", now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("expected 3 JWT segments, got %d", len(parts))
	}

	headerJSON, _ := base64.RawURLEncoding.DecodeString(parts[0])
	var header map[string]any
	if err := json.Unmarshal(headerJSON, &header); err != nil {
		t.Fatalf("decode header: %v", err)
	}
	if header["alg"] != "HS256" {
		t.Errorf("expected alg HS256, got %v", header["alg"])
	}

	claimsJSON, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var claims map[string]any
	if err := json.Unmarshal(claimsJSON, &claims); err != nil {
		t.Fatalf("decode claims: %v", err)
	}
	if claims["sub"] != "user-1" {
		t.Errorf("expected sub 'user-1', got %v", claims["sub"])
	}
	if claims["iss"] != "gravitee-management-auth" {
		t.Errorf("expected iss 'gravitee-management-auth', got %v", claims["iss"])
	}
	if claims["action"] != "USER_CREATION" {
		t.Errorf("expected action 'USER_CREATION', got %v", claims["action"])
	}
	if claims["exp"] != float64(now.Add(10*time.Minute).Unix()) {
		t.Errorf("expected exp 10 minutes after now, got %v", claims["exp"])
	}

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(parts[0] + "." + parts[1]))
	want := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if parts[2] != want {
		t.Errorf("signature mismatch:\n got %s\nwant %s", parts[2], want)
	}
}

func TestMintRegistrationTokenRequiresSecret(t *testing.T) {
	if _, err := mintRegistrationToken("", "user-1", time.Now()); err == nil {
		t.Errorf("expected error for empty secret")
	}
}

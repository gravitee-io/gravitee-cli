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
	"fmt"
	"time"
)

// mintRegistrationToken builds the HS256 JWT that the APIM registration
// finalize endpoint expects. The server signs these with its `jwt.secret`, so
// to set a password without the UI we mint an equivalent token locally. The
// claims mirror what gravitee-management-auth emits for a USER_CREATION action.
func mintRegistrationToken(secret, userID string, now time.Time) (string, error) {
	if secret == "" {
		return "", fmt.Errorf("jwt secret is required to mint a registration token (--jwt-secret)")
	}

	header, err := json.Marshal(map[string]string{"typ": "JWT", "alg": "HS256"})
	if err != nil {
		return "", err
	}

	claims, err := json.Marshal(map[string]any{
		"sub":    userID,
		"iss":    "gravitee-management-auth",
		"action": "USER_CREATION",
		"iat":    now.Unix(),
		"exp":    now.Add(10 * time.Minute).Unix(),
	})
	if err != nil {
		return "", err
	}

	signingInput := base64.RawURLEncoding.EncodeToString(header) + "." +
		base64.RawURLEncoding.EncodeToString(claims)

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(signingInput))
	signature := base64.RawURLEncoding.EncodeToString(mac.Sum(nil))

	return signingInput + "." + signature, nil
}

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

// Package clierr is the error contract of the gctl ai subtree: stable exit
// codes, a typed error, server-error classification and the JSON/YAML error
// envelope. It must not import factory (see 01 §6.1 import rules).
package clierr

// Code is a stable process exit code of the ai contract.
type Code int

// Exit codes. They are part of the public agent contract: never renumber.
const (
	CodeOK          Code = 0
	CodeError       Code = 1
	CodeUsage       Code = 2
	CodeAuth        Code = 3
	CodeForbidden   Code = 4
	CodeNotFound    Code = 5
	CodeConflict    Code = 6
	CodeInvalid     Code = 7
	CodeUnsupported Code = 8
	CodeTransient   Code = 9
	CodeFindings    Code = 10
)

var codeNames = map[Code]string{
	CodeOK:          "OK",
	CodeError:       "ERROR",
	CodeUsage:       "USAGE",
	CodeAuth:        "AUTH",
	CodeForbidden:   "FORBIDDEN",
	CodeNotFound:    "NOT_FOUND",
	CodeConflict:    "CONFLICT",
	CodeInvalid:     "INVALID",
	CodeUnsupported: "UNSUPPORTED",
	CodeTransient:   "TRANSIENT",
	CodeFindings:    "FINDINGS",
}

// Name returns the symbolic name of the code (for example NOT_FOUND).
func (c Code) Name() string {
	if n, ok := codeNames[c]; ok {
		return n
	}

	return "ERROR"
}

// Retryable reports whether an operation that failed with this code may be
// retried. Only transient failures are; callers must still check the
// command's idempotent annotation.
//
// Contract exception (documented, review F9): a response body over the
// 32 MiB limit is TRANSIENT (exit 9) but carries "retryable": false in the
// envelope, because a retry returns the same body. Agents must read the
// envelope's retryable field, not infer it from the exit code.
func (c Code) Retryable() bool {
	return c == CodeTransient
}

// AllCodes returns every defined code in ascending order.
func AllCodes() []Code {
	return []Code{
		CodeOK, CodeError, CodeUsage, CodeAuth, CodeForbidden, CodeNotFound,
		CodeConflict, CodeInvalid, CodeUnsupported, CodeTransient, CodeFindings,
	}
}

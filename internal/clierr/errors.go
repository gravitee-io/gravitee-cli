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

package clierr

import (
	"errors"
	"fmt"
)

// Error is the typed error carried through the ai subtree. Message and Hint
// are written by gctl only and never interpolate server text; server text goes
// to ServerMessage, which is untrusted (SEC-03).
type Error struct {
	cause   error
	Details any
	// TextDetails are gctl-built lines that text mode prints between the
	// "Error:" and "Hint:" lines (for example the plan of a refused
	// dangerous command, SEC-05). Each line is sanitised when printed.
	// Structured formats ignore them: Details carries the same data.
	TextDetails   []string
	Message       string
	Hint          string
	ServerMessage string
	TechnicalCode string
	HTTPStatus    int
	Code          Code
	// notRetryable overrides Code.Retryable for a transient code whose
	// retry cannot succeed (for example a body over the size limit).
	notRetryable bool
}

// Retryable reports whether the failed operation may be retried.
func (e *Error) Retryable() bool {
	return e.Code.Retryable() && !e.notRetryable
}

// WithRetryable sets whether the error is retryable. It can only turn
// retrying off: a code that is not retryable never becomes retryable.
func (e *Error) WithRetryable(retryable bool) *Error {
	e.notRetryable = !retryable

	return e
}

// Error implements error. It returns the gctl-authored message only.
func (e *Error) Error() string {
	return e.Message
}

// Unwrap returns the underlying cause, if any.
func (e *Error) Unwrap() error {
	return e.cause
}

// ExitCode returns the process exit code for this error.
func (e *Error) ExitCode() int {
	return int(e.Code)
}

// WithHint returns the error with a gctl-authored hint.
func (e *Error) WithHint(hint string) *Error {
	e.Hint = hint

	return e
}

// WithDetails attaches machine-readable details to the envelope.
func (e *Error) WithDetails(details any) *Error {
	e.Details = details

	return e
}

// WithTextDetails sets the lines text mode prints before the hint.
func (e *Error) WithTextDetails(lines []string) *Error {
	e.TextDetails = lines

	return e
}

// WithCause records the underlying error (never rendered).
func (e *Error) WithCause(err error) *Error {
	e.cause = err

	return e
}

// New builds an error with the given code and gctl-authored message.
func New(code Code, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// Usage is a bad flag, argument, manifest or target conflict (exit 2).
func Usage(format string, args ...any) *Error {
	return New(CodeUsage, format, args...)
}

// Auth is a missing context or rejected credentials (exit 3).
func Auth(format string, args ...any) *Error {
	return New(CodeAuth, format, args...)
}

// Forbidden is a 403 or a read-only guard refusal (exit 4).
func Forbidden(format string, args ...any) *Error {
	return New(CodeForbidden, format, args...)
}

// NotFound is a missing resource (exit 5).
func NotFound(format string, args ...any) *Error {
	return New(CodeNotFound, format, args...)
}

// Conflict is a 409, a read-back mismatch or a rejected confirm token (exit 6).
func Conflict(format string, args ...any) *Error {
	return New(CodeConflict, format, args...)
}

// Invalid is a server-side validation failure (exit 7).
func Invalid(format string, args ...any) *Error {
	return New(CodeInvalid, format, args...)
}

// Unsupported is a missing module, version gate or unimplemented command (exit 8).
func Unsupported(format string, args ...any) *Error {
	return New(CodeUnsupported, format, args...)
}

// Transient is a 5xx, network failure or timeout (exit 9).
func Transient(format string, args ...any) *Error {
	return New(CodeTransient, format, args...)
}

// Findings means the command ran and the answer is negative (exit 10).
func Findings(format string, args ...any) *Error {
	return New(CodeFindings, format, args...)
}

// Wrap classifies err and replaces its message with a gctl-authored one,
// keeping the classified code, status and server message.
func Wrap(err error, format string, args ...any) *Error {
	ce := Classify(err)
	ce.Message = fmt.Sprintf(format, args...)

	return ce
}

// As extracts a *Error from err.
func As(err error) (*Error, bool) {
	var ce *Error
	if errors.As(err, &ce) {
		return ce, true
	}

	return nil, false
}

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
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"strings"

	"gravitee.io/gctl/internal/client"
)

// Technical codes with a dedicated mapping (02-api-surface).
const (
	TechKindNotFound      = "gamma.resource.kind.notFound"
	TechModuleUnavailable = "gamma.module.unavailable"
	TechHridNotFound      = "hrid.notFound"
	TechPaginationInvalid = "pagination.invalid"
)

// Classify maps any error to a *Error. It classifies from the HTTP status
// first, because 401 bodies are empty, then refines from the
// technicalCode/error/code field of one of the four known body shapes.
func Classify(err error) *Error {
	if err == nil {
		return nil
	}

	if ce, ok := As(err); ok {
		return ce
	}

	if ce := classifyClientError(err); ce != nil {
		return ce.WithCause(err)
	}

	if isUsageText(err.Error()) {
		return Usage("%s", cleanLocalText(err.Error())).WithHint("run the command with --help for usage").WithCause(err)
	}

	return New(CodeError, "%s", cleanLocalText(err.Error())).WithCause(err)
}

func classifyClientError(err error) *Error {
	var apiErr *client.APIError
	if errors.As(err, &apiErr) {
		return FromHTTP(apiErr.Status, apiErr.Body)
	}

	var tooLarge *client.BodyTooLargeError
	if errors.As(err, &tooLarge) {
		// Exit 9 as the contract asks, but a retry returns the same body.
		return Transient("the response body exceeds the 32 MiB limit; nothing was printed").
			WithRetryable(false).
			WithHint("narrow the request (filters, --limit) so the response is smaller")
	}

	var redirect *client.RedirectError
	if errors.As(err, &redirect) {
		ce := New(CodeError, "the server answered with a redirect, which gctl ai refuses so the token never leaves the context host").
			WithHint("check that the context URL points directly at the management API")
		ce.HTTPStatus = redirect.Status
		if redirect.LocationHost != "" {
			ce.ServerMessage = cleanServerText("redirect location host: " + redirect.LocationHost)
		}

		return ce
	}

	return classifyLocalError(err)
}

func classifyLocalError(err error) *Error {
	var insecure *client.InsecureURLError
	if errors.As(err, &insecure) {
		return Usage("refusing to send credentials over plain http to a non-loopback host").
			WithHint("use https, or set allowInsecureHTTP: true on a non-protected context")
	}

	var guard *client.GuardError
	if errors.As(err, &guard) {
		return Forbidden("blocked by the read-only guard: %s requests are not allowed by gctl-ro", guard.Method).
			WithHint("use gctl (not gctl-ro) with a token allowed to make this change")
	}

	var idErr *client.IDError
	if errors.As(err, &idErr) {
		return Usage("invalid id: %s", idErr.Reason)
	}

	// Before the network checks: a file error wraps a syscall.Errno, which has
	// the methods of a net.Error, so a missing -f file read as "connection
	// failed", retryable.
	var file *fs.PathError
	if errors.As(err, &file) {
		return Usage("cannot %s the file %s: %s", file.Op, Sanitize(file.Path), file.Err).
			WithHint("check the path and its permissions")
	}

	var transport *client.TransportError
	if (errors.As(err, &transport) || isNetworkError(err)) && isTimeout(err) {
		// a client timeout is not a refused connection.
		return Transient("the request timed out").
			WithHint("the server did not answer in time; retry, or narrow the request so it is cheaper (use --debug for details)")
	}

	if errors.As(err, &transport) || isNetworkError(err) {
		return Transient("connection failed").
			WithHint("check that the server is running and the URL is correct (use --debug for details)")
	}

	return nil
}

// isTimeout reports a deadline or a network timeout anywhere in the chain.
func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}

	var netErr net.Error

	return errors.As(err, &netErr) && netErr.Timeout()
}

func isNetworkError(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}

	var netErr net.Error

	return errors.As(err, &netErr)
}

// FromHTTP classifies an HTTP error status and its (possibly empty) body.
func FromHTTP(status int, body []byte) *Error {
	fields := parseErrorBody(body)

	ce := statusError(status, fields)
	ce.HTTPStatus = status
	ce.TechnicalCode = fields.technicalCode
	ce.ServerMessage = cleanServerText(fields.message)

	return ce
}

func statusError(status int, fields errorBody) *Error {
	switch fields.technicalCode {
	case TechKindNotFound:
		return Unsupported("this resource kind is not supported by the server").
			WithHint("run 'gctl ai schema' to list the supported kinds")
	case TechModuleUnavailable:
		return Unsupported("the required module is not available on this server").
			WithHint("run 'gctl ai version' to see the installed modules")
	}

	if fields.severe {
		return Invalid("the server rejected the request with severe findings")
	}

	if status == 400 && datastoreDown(fields.message) {
		// The management API answers 400 when its repository (MongoDB) is
		// unreachable: the request is fine, the server is not.
		return Transient("the server's datastore is unavailable").
			WithHint("the request was not the problem; retry once the server's database is reachable again")
	}

	return statusOnly(status)
}

// datastoreMarkers are the substrings (lower case) of a repository outage
// message: the MongoDB driver's timeout and socket errors, Spring's
// resource failure.
var datastoreMarkers = []string{
	"mongotimeoutexception", "mongosocketopenexception", "mongosocketreadexception", "mongosocketexception",
	"mongoserverunavailableexception", "dataaccessresourcefailureexception",
	"while waiting for a server that matches", "while waiting to connect",
	"no server chosen by",
}

// datastoreDown reports whether a server message says its datastore is
// unreachable.
func datastoreDown(message string) bool {
	m := strings.ToLower(message)
	for _, marker := range datastoreMarkers {
		if strings.Contains(m, marker) {
			return true
		}
	}

	return strings.Contains(m, "mongo") && (strings.Contains(m, "timed out after") ||
		strings.Contains(m, "connection refused"))
}

func statusOnly(status int) *Error {
	switch {
	case status == 400:
		return Invalid("the server rejected the request as invalid")
	case status == 401:
		return Auth("authentication failed").
			WithHint("check GCTL_APIM_TOKEN or run 'gctl login apim'")
	case status == 403:
		return Forbidden("access denied").
			WithHint("check the token's permissions for this operation")
	case status == 404:
		return NotFound("resource not found")
	case status == 405:
		return Unsupported("the server does not support this operation")
	case status == 409:
		return Conflict("the server reported a conflict")
	case status == 500:
		// a 500 stays transient (HTTP semantics, exit 9), but some
		// servers answer 500 for a request they can never handle, with a
		// body no different from a passing failure (4.14.3 AIM
		// import-candidates on a source of the wrong kind: only
		// http_status and message). The hint bounds the retry.
		return Transient("the server failed to handle the request").
			WithHint("retry once later; if the same request fails again, the server cannot handle this input " +
				"(see serverMessage) and further retries will not help")
	case status == 408, status == 429, status >= 500:
		return Transient("the server failed to handle the request").
			WithHint("retry later or check the Gravitee server status")
	default:
		return New(CodeError, "unexpected HTTP status")
	}
}

type errorBody struct {
	technicalCode string
	message       string
	severe        bool
}

// parseErrorBody understands the four known error shapes: Automation
// {details,httpStatus,message,parameters,technicalCode}, AIM
// {http_status,message[,technicalCode]}, authz {error,message} and the
// wrong-base 404 {http_status,message}. Non-JSON bodies become the message.
func parseErrorBody(body []byte) errorBody {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return errorBody{}
	}

	var m map[string]any
	if err := json.Unmarshal([]byte(trimmed), &m); err != nil {
		return errorBody{message: trimmed}
	}

	out := errorBody{
		technicalCode: cleanTechnicalCode(firstString(m, "technicalCode", "error", "code")),
		message:       firstString(m, "message", "error_description", "detail"),
	}

	if errs, ok := m["errors"].(map[string]any); ok {
		if severe, ok := errs["severe"].([]any); ok && len(severe) > 0 {
			out.severe = true
		}
	}

	return out
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}

	return ""
}

var usageMarkers = []string{
	"unknown command",
	"unknown flag",
	"unknown shorthand flag",
	"flag needs an argument",
	"invalid argument",
	"required flag(s)",
	"accepts ",
	"requires at least",
	"requires at most",
	"if any flags in the group",
	"bad flag syntax",
}

func isUsageText(s string) bool {
	for _, m := range usageMarkers {
		if strings.Contains(s, m) {
			return true
		}
	}

	return false
}

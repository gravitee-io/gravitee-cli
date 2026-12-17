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
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/redact"
)

// Output formats understood by Render.
const (
	FormatJSON = "json"
	FormatYAML = "yaml"
)

// Envelope is the stderr error document for structured output formats.
type Envelope struct {
	Error EnvelopeBody `json:"error"`
}

// EnvelopeBody holds the error fields. Every key is always present so agents
// can rely on a fixed key set; absent values are null.
//
// Field order is the documented order (01 §5.3); keep it.
type EnvelopeBody struct {
	Code          string  `json:"code"`
	ExitCode      int     `json:"exitCode"`
	HTTPStatus    *int    `json:"httpStatus"`
	TechnicalCode *string `json:"technicalCode"`
	Message       string  `json:"message"`
	Hint          *string `json:"hint"`
	ServerMessage *string `json:"serverMessage"`
	Retryable     bool    `json:"retryable"`
	Details       any     `json:"details"`
}

// ToEnvelope converts an error to its envelope.
func ToEnvelope(e *Error) Envelope {
	body := EnvelopeBody{
		Code:      e.Code.Name(),
		ExitCode:  e.ExitCode(),
		Message:   Sanitize(e.Message),
		Retryable: e.Retryable(),
		Details:   cleanDetails(e.Details),
	}

	if e.HTTPStatus != 0 {
		status := e.HTTPStatus
		body.HTTPStatus = &status
	}

	body.TechnicalCode = optional(Sanitize(e.TechnicalCode))
	body.Hint = optional(Sanitize(e.Hint))
	body.ServerMessage = optional(e.ServerMessage)

	return Envelope{Error: body}
}

// cleanDetails runs details through the redactor (SEC-01): they may carry
// server-derived data such as a plan built from a before-state or server
// findings. A value that cannot be encoded is dropped rather than shown raw.
// Invisible runes are escaped later, by the envelope encoders (SEC-10).
func cleanDetails(details any) any {
	if details == nil {
		return nil
	}

	raw, err := json.Marshal(details)
	if err != nil {
		return nil
	}

	red, err := redact.JSON(raw)
	if err != nil || !json.Valid(red) {
		return nil
	}

	return json.RawMessage(red)
}

func optional(s string) *string {
	if s == "" {
		return nil
	}

	return &s
}

// Render writes the error to w: an envelope for json and yaml, otherwise the
// house text format "Error: …" / "Hint: …" (with any TextDetails lines in
// between). Server text appears only in the
// serverMessage field (or the "Server message:" line in text mode). The
// document is written in one Write call, so a scrubbing writer sees it whole.
func Render(w io.Writer, e *Error, format string) error {
	var buf bytes.Buffer

	var err error

	switch format {
	case FormatJSON:
		err = renderJSON(&buf, ToEnvelope(e))
	case FormatYAML:
		err = renderYAML(&buf, ToEnvelope(e))
	default:
		err = renderText(&buf, e)
	}

	if err != nil {
		return err
	}

	_, err = w.Write(buf.Bytes())

	return err
}

// renderJSON writes the envelope with bidi and zero-width characters escaped
// as \uXXXX, like every other structured output (SEC-10).
func renderJSON(w io.Writer, env Envelope) error {
	var buf bytes.Buffer

	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")

	if err := enc.Encode(env); err != nil {
		return fmt.Errorf("failed to encode error envelope: %w", err)
	}

	_, err := w.Write(redact.EscapeInvisibleJSON(buf.Bytes()))

	return err
}

func renderYAML(w io.Writer, env Envelope) error {
	var buf bytes.Buffer
	if err := renderJSON(&buf, env); err != nil {
		return err
	}

	var generic any
	if err := yaml.Unmarshal(buf.Bytes(), &generic); err != nil {
		return fmt.Errorf("failed to convert error envelope: %w", err)
	}

	var node yaml.Node
	if err := node.Encode(generic); err != nil {
		return fmt.Errorf("failed to convert error envelope: %w", err)
	}

	redact.QuoteInvisibleYAML(&node)

	var out bytes.Buffer

	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)

	if err := enc.Encode(&node); err != nil {
		return fmt.Errorf("failed to encode error envelope: %w", err)
	}

	if err := enc.Close(); err != nil {
		return fmt.Errorf("failed to encode error envelope: %w", err)
	}

	_, err := w.Write(redact.EscapeInvisibleYAML(out.Bytes()))

	return err
}

func renderText(w io.Writer, e *Error) error {
	var b bytes.Buffer

	fmt.Fprintf(&b, "Error: %s\n", Sanitize(e.Message))

	if e.ServerMessage != "" {
		fmt.Fprintf(&b, "Server message: %s\n", e.ServerMessage)
	}

	for _, line := range e.TextDetails {
		fmt.Fprintf(&b, "%s\n", Sanitize(line))
	}

	if e.Hint != "" {
		fmt.Fprintf(&b, "Hint: %s\n", Sanitize(e.Hint))
	}

	_, err := w.Write(b.Bytes())

	return err
}

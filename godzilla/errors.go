// Package godzilla drives the official GSL5 Godzilla protocol jar from Ghoul.
//
// The Go side resolves the jar/JDK, compiles the embedded Java helper once into
// a cache directory, and talks JSON to it over a private request file. Protocol
// crypto/payload/generator behavior is never reimplemented in Go and there is
// no simplified fallback: every probe, command and file operation goes through
// the jar's own payload/cryptor classes.
package godzilla

import (
	"errors"
)

// Probe/generation phases reported in structured errors and results.
const (
	PhaseConfigure    = "configure"
	PhaseCryptorInit  = "cryptor_init"
	PhaseCryptorCheck = "cryptor_check"
	PhasePayloadInit  = "payload_init"
	PhasePayloadTest  = "payload_test"
	PhaseBasicsInfo   = "basics_info"
	PhaseAlive        = "alive"
	PhaseGenerate     = "generate"
	PhaseExec         = "exec"
	PhaseRead         = "read"
	PhaseWrite        = "write"
)

// Stable error codes surfaced to tools and callers.
const (
	CodeInvalidOptions         = "invalid_options"
	CodeUnsupportedContainer   = "unsupported_container"
	CodeUnsupportedCryptor     = "unsupported_cryptor"
	CodeUnsupportedPayload     = "unsupported_payload"
	CodeUnsupportedCombination = "unsupported_combination"
	CodeOfficialUnavailable    = "official_unavailable"
	CodeBridgeCompileFailed    = "bridge_compile_failed"
	CodeBridgeTimeout          = "bridge_timeout"
	CodeBridgeFailed           = "bridge_failed"
	CodeBridgeOutputInvalid    = "bridge_output_invalid"
	CodeOutputTooLarge         = "output_too_large"
	CodeProtocolError          = "protocol_error"
	CodeGenerateFailed         = "generate_failed"
	CodeExecFailed             = "exec_failed"
	CodeReadFailed             = "read_failed"
	CodeWriteFailed            = "write_failed"
	CodeFileTooLarge           = "file_too_large"
)

// Error is the structured error returned by every bridge call. Phase is one of
// the probe phases or a generate/exec/read/write label; JavaError carries the
// redacted exception chain from the helper; KeyFingerprint is an audit-only
// digest (never the key or password).
type Error struct {
	Phase          string   `json:"phase"`
	Code           string   `json:"code"`
	Message        string   `json:"message"`
	JavaError      string   `json:"java_error,omitempty"`
	KeyFingerprint string   `json:"key_fingerprint,omitempty"`
	Supported      []string `json:"supported,omitempty"`
}

// Error implements the error interface. Passwords and secret keys are never
// part of Message/JavaError; callers redact before constructing errors.
func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	text := "godzilla " + e.Phase + ": " + e.Message
	if e.JavaError != "" {
		text += " (java: " + e.JavaError + ")"
	}
	return text
}

// IsCode reports whether err is a *Error carrying the given stable code.
func IsCode(err error, code string) bool {
	var target *Error
	if errors.As(err, &target) {
		return target.Code == code
	}
	return false
}

// PhaseOf returns the phase of err when it is a *Error, otherwise "".
func PhaseOf(err error) string {
	var target *Error
	if errors.As(err, &target) {
		return target.Phase
	}
	return ""
}

func newError(phase, code, message string) *Error {
	return &Error{Phase: phase, Code: code, Message: message}
}

// IsProtocolPhase reports whether phase is one of the target-protocol stages
// (as opposed to local configuration/generation errors).
func IsProtocolPhase(phase string) bool {
	switch phase {
	case PhaseCryptorInit, PhaseCryptorCheck, PhasePayloadInit, PhasePayloadTest, PhaseBasicsInfo, PhaseAlive:
		return true
	default:
		return false
	}
}

// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package cfenforcement

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

// The registered keys of the Enforcement contract's `extra` envelope.
//
// The envelope shipped as a generic map<string,string>; the registry that keeps
// it from becoming an untyped side channel lives in
// docs/specs/enforcement-contract.md and is governed by ADR 0031. Two rules from
// that decision are enforced here rather than left to review:
//
//   - An unregistered key is a defect. Extra is built by this repository's own
//     code, never from external input, so an unrecognized key can only be a
//     programming error and is refused loudly rather than dropped silently.
//   - Values carry addressing and provenance, never content. ADR 0011 keeps the
//     submit reference-only, and this envelope is not a loophole in it.
const (
	KeyEnforcementPhase        = "ioc.enforcement.phase"
	PhaseA2AResponse           = "a2a_response"
	KeyTransport               = "ioc.transport"
	KeyItemKind                = "ioc.item.kind"
	KeyL9EpisodeURN            = "ioc.l9.episode_urn"
	KeyAdapter                 = "ioc.adapter"
	AdapterOpenShellMiddleware = "openshell_middleware"
	// Observe SDK correlation IDs: provenance for pairing send/receive activity
	// and grouping fan-out, never content (ADR 0042).
	KeyObserveMessageID = "ioc.observe.message_id"
	KeyObserveForkID    = "ioc.observe.fork_id"
	// KeyObserveSessionID is the Observe SDK session the activity belongs to. It is a
	// reference a CE can use to read that session from OXP, never content.
	KeyObserveSessionID = "ioc.observe.session_id"
	// KeyObserveEventID is the Observe SDK event ID the sender carries for the activity (`event.id` in
	// the carrier), which names the `*.message.sent` event of the send. It is a reference a CE can use to
	// read that event from OXP, never content, and it is sender-asserted: the CE must confirm the event it reads against the submitted trace and span.
	KeyObserveEventID = "ioc.observe.event_id"
)

// MaxCorrelationIDLen bounds the Observe correlation ID values.
const MaxCorrelationIDLen = 256

// ValidCorrelationID reports whether value fits the grammar of the
// ioc.observe.* keys: a non-empty opaque string of valid UTF-8 without control
// characters, at most MaxCorrelationIDLen bytes.
func ValidCorrelationID(value string) bool {
	return value != "" && len(value) <= MaxCorrelationIDLen && utf8.ValidString(value) && !strings.ContainsFunc(value, unicode.IsControl)
}

// TransportHTTP is required on every submit from either HTTP adapter.
const TransportHTTP = "http"

// Registered values for KeyItemKind.
//
// Both adapters use this vocabulary and the shared core derives the registered key.
const (
	ItemKindL9Message = "l9_message"
	ItemKindToolCall  = "tool_call"
)

var registeredKeys = map[string]struct{}{
	KeyEnforcementPhase: {},
	KeyTransport:        {},
	KeyItemKind:         {},
	KeyL9EpisodeURN:     {},
	KeyAdapter:          {},
	KeyObserveMessageID: {},
	KeyObserveForkID:    {},
	KeyObserveSessionID: {},
	KeyObserveEventID:   {},
}

// IsRegisteredKey reports whether key appears in the enforcement contract's key
// registry.
func IsRegisteredKey(key string) bool {
	_, ok := registeredKeys[key]
	return ok
}

// ErrInvalidExtra reports missing or malformed registered metadata.
var ErrInvalidExtra = errors.New("cf enforcement: invalid extra metadata")

// ValidateExtra checks the registry grammar before any request reaches CF.
// Authentication and binding workload identities remain adapter duties.
func ValidateExtra(extra map[string]string) (map[string]string, error) {
	for key := range extra {
		if !IsRegisteredKey(key) {
			return nil, fmt.Errorf("%w: %q", ErrUnregisteredExtraKey, key)
		}
	}
	invalid := func(key string) (map[string]string, error) {
		return nil, fmt.Errorf("%w: %s", ErrInvalidExtra, key)
	}
	transport := extra[KeyTransport]
	if transport != TransportHTTP {
		return invalid(KeyTransport)
	}
	for key, value := range extra {
		switch key {
		case KeyEnforcementPhase:
			if value != PhaseA2AResponse || transport != TransportHTTP || extra[KeyItemKind] != ItemKindL9Message {
				return invalid(key)
			}
			for _, ref := range []string{KeyObserveSessionID, KeyObserveEventID, KeyObserveMessageID} {
				if !ValidCorrelationID(extra[ref]) {
					return invalid(ref)
				}
			}
		case KeyAdapter:
			if value != AdapterOpenShellMiddleware {
				return invalid(key)
			}
		case KeyItemKind:
			if value != ItemKindL9Message && value != ItemKindToolCall {
				return invalid(key)
			}
		case KeyObserveMessageID, KeyObserveForkID, KeyObserveSessionID, KeyObserveEventID:
			if !ValidCorrelationID(value) {
				return invalid(key)
			}
		case KeyL9EpisodeURN:
			u, err := url.Parse(value)
			if err != nil || u.Scheme != "urn" || !strings.HasPrefix(u.Opaque, "l9:") || len(u.Opaque) <= len("l9:") || u.RawQuery != "" || u.Fragment != "" || strings.ContainsFunc(value, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
				return invalid(key)
			}
		}
	}
	return extra, nil
}

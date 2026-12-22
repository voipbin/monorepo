package poppy

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func Test_NewError(t *testing.T) {
	tests := []struct {
		name string
		code string

		expectStatus int
	}{
		{"invalid_session", CodeInvalidSession, http.StatusBadRequest},
		{"session_ended", CodeSessionEnded, http.StatusBadRequest},
		{"version_unsupported", CodeVersionUnsupported, http.StatusBadRequest},
		{"version_mismatch", CodeVersionMismatch, http.StatusConflict},
		{"extension_required", CodeExtensionRequired, http.StatusForbidden},
		{"invalid_request", CodeInvalidRequest, http.StatusBadRequest},
		{"invalid_cursor", CodeInvalidCursor, http.StatusBadRequest},
		{"cursor_expired", CodeCursorExpired, http.StatusGone},
		{"conversation_not_found", CodeConversationNotFound, http.StatusNotFound},
		{"conversation_closed", CodeConversationClosed, http.StatusConflict},
		{"direct_conversation_open", CodeDirectConversationOpn, http.StatusConflict},
		{"request_id_conflict", CodeRequestIDConflict, http.StatusConflict},
		{"invalid_token", CodeInvalidToken, http.StatusUnauthorized},
		{"insufficient_scope", CodeInsufficientScope, http.StatusForbidden},
		{"unknown code", "nope", http.StatusBadRequest},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := NewError(tt.code)
			if res.Status != tt.expectStatus {
				t.Errorf("Wrong match. expect: %d, got: %d", tt.expectStatus, res.Status)
			}
			if res.Code != tt.code {
				t.Errorf("Wrong code. expect: %s, got: %s", tt.code, res.Code)
			}
		})
	}
}

func Test_Error_Error(t *testing.T) {
	if got := NewError(CodeInvalidSession).Error(); got != CodeInvalidSession {
		t.Errorf("Wrong match. expect: %s, got: %s", CodeInvalidSession, got)
	}

	if got := NewErrorf(CodeInvalidRequest, "bad %s", "wait").Error(); got != "invalid_request: bad wait" {
		t.Errorf("Wrong match. got: %s", got)
	}
}

func Test_Challenge(t *testing.T) {
	tests := []struct {
		name  string
		realm string
		code  string
		scope string

		expectRes string
	}{
		{"invalid token", "https://api.example.net/poppies/acme", CodeInvalidToken, "", `Bearer realm="https://api.example.net/poppies/acme", error="invalid_token"`},
		{"with scope", "https://api.example.net/poppies/acme", "", "poppy:orders", `Bearer realm="https://api.example.net/poppies/acme", scope="poppy:orders"`},
		{"insufficient scope", "r", CodeInsufficientScope, "poppy:orders", `Bearer realm="r", error="insufficient_scope", scope="poppy:orders"`},
		{"quote is escaped", `a"b`, CodeInvalidToken, "", `Bearer realm="a\"b", error="invalid_token"`},
		{"nothing", "", "", "", "Bearer"},
		{"backslash is escaped", `a\b`, CodeInvalidToken, "", `Bearer realm="a\\b", error="invalid_token"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := Challenge(tt.realm, tt.code, tt.scope)
			if res != tt.expectRes {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.expectRes, res)
			}
		})
	}
}

func Test_IsID(t *testing.T) {
	tests := []struct {
		name  string
		value string

		expectRes bool
	}{
		{"letters", "msg_Yq3v8LrT0aWc5NkE", true},
		{"uuid", "11111111-2222-3333-4444-555555555555", true},
		{"256 characters", strings.Repeat("a", 256), true},
		{"257 characters", strings.Repeat("a", 257), false},
		{"empty", "", false},
		{"slash", "a/b", false},
		{"space", "a b", false},
		{"dot", "a.b", false},
		{"percent", "a%41", false},
		{"newline", "a\n", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if res := IsID(tt.value); res != tt.expectRes {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_RequestHash(t *testing.T) {
	base, err := RequestHash("POST", "/poppies/acme/conversations", []byte(`{"id":"r1","message":{"text":"hi","n":1.50}}`))
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	same := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"key order", "POST", "/poppies/acme/conversations", `{"message":{"n":1.50,"text":"hi"},"id":"r1"}`},
		{"white space", "POST", "/poppies/acme/conversations", "{ \"id\" : \"r1\",\n \"message\" : {\"text\":\"hi\", \"n\": 1.50 } }"},
	}
	for _, tt := range same {
		t.Run("same "+tt.name, func(t *testing.T) {
			res, err := RequestHash(tt.method, tt.path, []byte(tt.body))
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res != base {
				t.Errorf("Wrong match. expect: %s, got: %s", base, res)
			}
		})
	}

	different := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"method", "PUT", "/poppies/acme/conversations", `{"id":"r1","message":{"text":"hi","n":1.50}}`},
		{"path", "POST", "/poppies/acme/conversations/x/messages", `{"id":"r1","message":{"text":"hi","n":1.50}}`},
		{"text", "POST", "/poppies/acme/conversations", `{"id":"r1","message":{"text":"hj","n":1.50}}`},
		{"id", "POST", "/poppies/acme/conversations", `{"id":"r2","message":{"text":"hi","n":1.50}}`},
		{"number text", "POST", "/poppies/acme/conversations", `{"id":"r1","message":{"text":"hi","n":1.5}}`},
	}
	for _, tt := range different {
		t.Run("different "+tt.name, func(t *testing.T) {
			res, err := RequestHash(tt.method, tt.path, []byte(tt.body))
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res == base {
				t.Errorf("Wrong match. the hash must differ for a different %s", tt.name)
			}
		})
	}

	for _, body := range []string{`{`, `{"a":1} {"b":2}`, `not json`} {
		if _, err := RequestHash("POST", "/p", []byte(body)); err == nil {
			t.Errorf("Wrong match. expect: error, got: nil. body: %s", body)
		}
	}

	empty, err := RequestHash("POST", "/p", nil)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if !reflect.DeepEqual(len(empty), 64) {
		t.Errorf("Wrong match. expect: 64 hex characters, got: %s", empty)
	}
}

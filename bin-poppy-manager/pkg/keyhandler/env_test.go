package keyhandler

import (
	"encoding/base64"
	"strings"
	"testing"
)

func Test_NewCryptoFromEnv(t *testing.T) {
	valid := "1:" + base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))

	tests := []struct {
		name      string
		value     string
		expectKey bool
		expectErr bool
	}{
		{name: "unset", value: ""},
		{name: "blank", value: "  "},
		{name: "unresolved placeholder", value: "[[BIN_MANAGER__WEBCHAT_MANAGER_POPPY_ENCRYPTION_KEYS]]"},
		{name: "valid", value: valid, expectKey: true},
		{name: "malformed", value: "1:short", expectErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(EnvEncryptionKeys, tt.value)

			res, err := NewCryptoFromEnv()
			if (err != nil) != tt.expectErr {
				t.Fatalf("Wrong error. got: %v", err)
			}
			if err != nil {
				if strings.Contains(err.Error(), "short") {
					t.Errorf("The error holds the value. got: %v", err)
				}
				return
			}
			if res.HasKey() != tt.expectKey {
				t.Errorf("Wrong key state. got: %v", res.HasKey())
			}
		})
	}
}

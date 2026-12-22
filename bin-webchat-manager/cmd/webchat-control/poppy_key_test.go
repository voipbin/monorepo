package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-webchat-manager/pkg/keyhandler"
)

func Test_poppyKeyReencrypt(t *testing.T) {
	tests := []struct {
		name string

		result *keyhandler.ReencryptResult
		err    error

		expectOutput []string
		expectErr    bool
	}{
		{
			name:         "all moved",
			result:       &keyhandler.ReencryptResult{Moved: 2, Versions: map[int]int{2: 3}},
			expectOutput: []string{"re-encrypted: 2, failed: 0", "keys with version 2: 3"},
		},
		{
			name:         "a key could not be moved",
			result:       &keyhandler.ReencryptResult{Failed: 1, Versions: map[int]int{1: 1, 2: 3}},
			expectOutput: []string{"failed: 1", "keys with version 1: 1"},
			expectErr:    true,
		},
		{name: "not configured", err: keyhandler.ErrNotUsable, expectErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			keys := keyhandler.NewMockKeyHandler(mc)
			keys.EXPECT().Reencrypt(gomock.Any()).Return(tt.result, tt.err)

			closed := false
			cmd := newPoppyKeyCommand(func() (keyhandler.KeyHandler, func(), error) {
				return keys, func() { closed = true }, nil
			})
			out := &bytes.Buffer{}
			cmd.SetOut(out)
			cmd.SetErr(&bytes.Buffer{})
			cmd.SetArgs([]string{"reencrypt"})

			err := cmd.ExecuteContext(context.Background())
			if (err != nil) != tt.expectErr {
				t.Errorf("Wrong error. got: %v", err)
			}
			if tt.err != nil && !errors.Is(err, tt.err) {
				t.Errorf("Wrong error. got: %v", err)
			}
			for _, s := range tt.expectOutput {
				if !strings.Contains(out.String(), s) {
					t.Errorf("Wrong output. expect: %q, got: %q", s, out.String())
				}
			}
			if !closed {
				t.Errorf("The database is not closed.")
			}
		})
	}
}

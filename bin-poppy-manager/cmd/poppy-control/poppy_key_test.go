package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-poppy-manager/pkg/keyhandler"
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
			cmd := newPoppyKeyCommand(func() (*keyStore, error) {
				return &keyStore{
					keys:      keys,
					dataReady: func(context.Context) (bool, error) { return true, nil },
					close:     func() { closed = true },
				}, nil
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

// Test_poppyKeyReencrypt_beforeTheDataCopy: before the copy the table is empty, so "nothing to move" would be wrong.
func Test_poppyKeyReencrypt_beforeTheDataCopy(t *testing.T) {
	errRead := errors.New("could not read")

	tests := []struct {
		name string

		ready bool
		err   error
	}{
		{name: "not copied"},
		{name: "not readable", err: errRead},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			// no Reencrypt expectation: a call fails the test
			keys := keyhandler.NewMockKeyHandler(mc)

			closed := false
			cmd := newPoppyKeyCommand(func() (*keyStore, error) {
				return &keyStore{
					keys:      keys,
					dataReady: func(context.Context) (bool, error) { return tt.ready, tt.err },
					close:     func() { closed = true },
				}, nil
			})
			cmd.SetOut(&bytes.Buffer{})
			cmd.SetErr(&bytes.Buffer{})
			cmd.SetArgs([]string{"reencrypt"})

			err := cmd.ExecuteContext(context.Background())
			if err == nil {
				t.Fatalf("Wrong match. expect: error, got: nil")
			}
			if tt.err != nil && !errors.Is(err, tt.err) {
				t.Errorf("Wrong error. got: %v", err)
			}
			if !closed {
				t.Errorf("The database is not closed.")
			}
		})
	}
}

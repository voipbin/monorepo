package main

import (
	"bytes"
	"monorepo/bin-tts-manager/models/tts"
	"monorepo/bin-tts-manager/pkg/ttshandler"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"go.uber.org/mock/gomock"
)

func Test_runCreate_inputValidation(t *testing.T) {
	tests := []struct {
		name   string
		values map[string]string

		expectErr string
	}{
		{
			name:      "missing call id",
			values:    map[string]string{"text": "hello"},
			expectErr: "failed to resolve call ID",
		},
		{
			name:      "malformed call id",
			values:    map[string]string{"call-id": "xyz", "text": "hello"},
			expectErr: "failed to resolve call ID",
		},
		{
			name:      "missing text",
			values:    map[string]string{"call-id": "a1b2c3d4-0000-4000-8000-000000000001"},
			expectErr: "text is required",
		},
		{
			name: "unknown provider",
			values: map[string]string{
				"call-id":  "a1b2c3d4-0000-4000-8000-000000000001",
				"text":     "hello",
				"provider": "other",
			},
			expectErr: "invalid provider: other (must be gcp or aws)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			viper.Reset()
			t.Cleanup(viper.Reset)
			for k, v := range tt.values {
				viper.Set(k, v)
			}

			err := runCreate(cmdCreate(), nil)
			if err == nil || !strings.Contains(err.Error(), tt.expectErr) {
				t.Fatalf("Wrong error. expected to contain %q, got: %v", tt.expectErr, err)
			}
		})
	}
}

// runCreate takes the handler from openTTSHandler.
func Test_runCreate_usesTheOpenedHandler(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockTTS := ttshandler.NewMockTTSHandler(mc)
	mockTTS.EXPECT().Create(gomock.Any(), gomock.Any(), "hello", "en-US", tts.Provider(""), "").Return(&tts.TTS{}, nil)

	saved := openTTSHandler
	openTTSHandler = func() (ttshandler.TTSHandler, error) { return mockTTS, nil }
	t.Cleanup(func() { openTTSHandler = saved })

	viper.Reset()
	t.Cleanup(viper.Reset)
	out := &bytes.Buffer{}
	cmd := initCommand()
	cmd.SetArgs([]string{"tts", "create", "--call-id", "a1b2c3d4-0000-4000-8000-000000000001", "--text", "hello", "--lang", "en-US"})
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetOut(out)
	cmd.SetErr(out)

	if err := cmd.Execute(); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
}

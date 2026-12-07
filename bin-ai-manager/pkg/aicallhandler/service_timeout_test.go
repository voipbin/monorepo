package aicallhandler

import (
	"context"
	"errors"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/pkg/requesthandler"
)

func Test_talkDurationSec(t *testing.T) {
	tests := []struct {
		name string

		durationSec int
		expectSec   int
	}{
		{"not set", 0, 21600},
		{"negative", -1, 21600},
		{"very negative", -1 << 31, 21600},
		{"one second", 1, 1},
		{"one hour", 3600, 3600},
		{"exactly the limit", 21600, 21600},
		{"above the limit", 21601, 21600},
		{"far above the limit", 1<<62 - 1, 21600},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := talkDurationSec(tt.durationSec); got != tt.expectSec {
				t.Errorf("Wrong duration. input: %d, expect: %d, got: %d", tt.durationSec, tt.expectSec, got)
			}
		})
	}
}

func Test_scheduleTalkTimeout(t *testing.T) {
	aicallID := uuid.FromStringOrNil("66666666-0000-0000-0000-0000000000b1")

	tests := []struct {
		name string

		durationSec int
		expectDelay int // milliseconds
		requestErr  error
	}{
		{name: "default", durationSec: 0, expectDelay: 21600000},
		{name: "configured", durationSec: 3600, expectDelay: 3600000},
		{name: "limited", durationSec: 100000, expectDelay: 21600000},
		{name: "enqueue fails and the call goes on", durationSec: 60, expectDelay: 60000, requestErr: errors.New("broker down")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &aicallHandler{reqHandler: mockReq}
			ctx := context.Background()

			mockReq.EXPECT().AIV1AIcallTerminateWithDelay(ctx, aicallID, tt.expectDelay).Return(tt.requestErr)

			h.scheduleTalkTimeout(ctx, aicallID, tt.durationSec)
		})
	}
}

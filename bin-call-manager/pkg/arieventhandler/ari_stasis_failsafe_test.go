package arieventhandler

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/ari"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/pkg/cachehandler"
	"monorepo/bin-call-manager/pkg/callhandler"
	"monorepo/bin-call-manager/pkg/channelhandler"
	"monorepo/bin-call-manager/pkg/confbridgehandler"
	"monorepo/bin-call-manager/pkg/dbhandler"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
)

var errFailSafeDB = errors.New("db down")

const testFailSafeTimeout = 300 * time.Millisecond

// failSafeEvent returns a StasisStart event of a call channel.
func failSafeEvent() *ari.StasisStart {
	return &ari.StasisStart{
		Event:   ari.Event{AsteriskID: "ast-1"},
		Channel: ari.Channel{ID: "ch-1"},
		Args: map[string]string{
			string(channel.StasisDataTypeContext):     string(channel.ContextCallOutgoing),
			string(channel.StasisDataTypeContextType): string(channel.ContextTypeCall),
		},
	}
}

// Test_EventHandlerStasisStart_failSafeHangup_realChannelHandler runs the StasisStart handler on the real
// channel handler with the database injected to fail, and checks the hangup request that reaches the
// Asterisk through the request handler.
func Test_EventHandlerStasisStart_failSafeHangup_realChannelHandler(t *testing.T) {
	stored := &channel.Channel{ID: "ch-1", AsteriskID: "ast-1"}
	updated := &channel.Channel{
		ID:         "ch-1",
		AsteriskID: "ast-1",
		StasisData: map[channel.StasisDataType]string{
			channel.StasisDataTypeContext:     string(channel.ContextCallOutgoing),
			channel.StasisDataTypeContextType: string(channel.ContextTypeCall),
		},
	}

	tests := []struct {
		name string

		// stasisErr is the error of the stasis info update.
		stasisErr error
		// handlerErr is the error of the context handler (call handler).
		handlerErr error
		// dbDown makes every channel read fail from the failing step on (the database goes down).
		dbDown bool

		expectHangupCause ari.ChannelCause // zero value (ChannelCauseUnknown) means no hangup request
		expectErr         bool
	}{
		{
			name:              "stasis info update fails, the hangup request is sent without the database",
			stasisErr:         errFailSafeDB,
			dbDown:            true,
			expectHangupCause: ari.ChannelCauseInterworking,
			expectErr:         true,
		},
		{
			name:              "context handler fails while the database is down, the hangup request is still sent",
			handlerErr:        errFailSafeDB,
			dbDown:            true,
			expectHangupCause: ari.ChannelCauseNoRouteDestination,
			expectErr:         true,
		},
		{
			name:              "context handler fails while the database is up, one hangup request is sent",
			handlerErr:        errFailSafeDB,
			expectHangupCause: ari.ChannelCauseNoRouteDestination,
			expectErr:         true,
		},
		{
			name: "normal path sends no hangup request",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockDB := dbhandler.NewMockDBHandler(mc)
			mockCache := cachehandler.NewMockCacheHandler(mc)
			mockCall := callhandler.NewMockCallHandler(mc)
			mockConf := confbridgehandler.NewMockConfbridgeHandler(mc)

			h := &eventHandler{
				channelHandler:    channelhandler.NewChannelHandler(mockReq, mockNotify, mockDB, mockCache),
				callHandler:       mockCall,
				confbridgeHandler: mockConf,
			}

			// the channel row exists until the database goes down.
			var dbDown atomic.Bool
			mockDB.EXPECT().ChannelGet(gomock.Any(), "ch-1").DoAndReturn(
				func(ctx context.Context, id string) (*channel.Channel, error) {
					if dbDown.Load() {
						return nil, errFailSafeDB
					}
					if tt.stasisErr == nil {
						return updated, nil
					}
					return stored, nil
				}).AnyTimes()

			mockDB.EXPECT().ChannelSetStasisInfo(gomock.Any(), "ch-1", gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
				func(ctx context.Context, id string, chType channel.Type, stasisName string, stasisData map[channel.StasisDataType]string, direction channel.Direction) error {
					if tt.stasisErr != nil && tt.dbDown {
						dbDown.Store(true)
					}
					return tt.stasisErr
				})

			if tt.stasisErr == nil {
				mockCall.EXPECT().ARIStasisStart(gomock.Any(), updated).DoAndReturn(
					func(ctx context.Context, cn *channel.Channel) error {
						if tt.dbDown {
							dbDown.Store(true)
						}
						return tt.handlerErr
					})
			}

			if tt.expectHangupCause != ari.ChannelCauseUnknown {
				// the hangup request carries the event's asterisk id and channel id.
				mockReq.EXPECT().AstChannelHangup(gomock.Any(), "ast-1", "ch-1", tt.expectHangupCause, 0).Return(nil).Times(1)
			}

			// the injected channel read failure makes the channel handler's HangingUp wait for the channel
			// until its timeout, so the context is bounded. the mocked request handler does not check the
			// context expiry, so the request after the wait is still matched. in production the context is
			// context.Background().
			ctx, cancel := context.WithTimeout(context.Background(), testFailSafeTimeout)
			defer cancel()

			err := h.EventHandlerStasisStart(ctx, failSafeEvent())
			if (err != nil) != tt.expectErr {
				t.Errorf("Wrong match. expect err: %v, got: %v", tt.expectErr, err)
			}
		})
	}
}

// Test_EventHandlerStasisStart_failSafeHangup_fallback checks the fallback of the hangup request with the mocked channel handler.
func Test_EventHandlerStasisStart_failSafeHangup_fallback(t *testing.T) {
	callCh := &channel.Channel{ID: "ch-1", StasisData: map[channel.StasisDataType]string{channel.StasisDataTypeContextType: string(channel.ContextTypeCall)}}

	tests := []struct {
		name string

		stasisResp *channel.Channel
		stasisErr  error
		handlerErr error

		hangingUpErr         error
		asteriskHangupErr    error
		expectHangingUp      bool
		expectAsteriskHangup ari.ChannelCause // zero value means not called
	}{
		{
			name:                 "stasis info failure, hangup by the asterisk id",
			stasisErr:            errFailSafeDB,
			expectAsteriskHangup: ari.ChannelCauseInterworking,
		},
		{
			name:                 "stasis info failure, the hangup request fails too, the original error is returned",
			stasisErr:            errFailSafeDB,
			asteriskHangupErr:    errors.New("rpc"),
			expectAsteriskHangup: ari.ChannelCauseInterworking,
		},
		{
			name:                 "context handler failure, the channel hangup fails, fallback to the asterisk id",
			stasisResp:           callCh,
			handlerErr:           errFailSafeDB,
			hangingUpErr:         errFailSafeDB,
			expectHangingUp:      true,
			expectAsteriskHangup: ari.ChannelCauseNoRouteDestination,
		},
		{
			name:            "context handler failure, the channel hangup succeeds, no fallback",
			stasisResp:      callCh,
			handlerErr:      errFailSafeDB,
			expectHangingUp: true,
		},
		{
			name:       "normal, no hangup request at all",
			stasisResp: callCh,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockChannel := channelhandler.NewMockChannelHandler(mc)
			mockCall := callhandler.NewMockCallHandler(mc)
			h := eventHandler{channelHandler: mockChannel, callHandler: mockCall}
			ctx := context.Background()
			e := &ari.StasisStart{Event: ari.Event{AsteriskID: "ast-1"}, Channel: ari.Channel{ID: "ch-1"}}

			mockChannel.EXPECT().Get(ctx, "ch-1").Return(&channel.Channel{ID: "ch-1"}, nil)
			mockChannel.EXPECT().ARIStasisStart(ctx, e).Return(tt.stasisResp, tt.stasisErr)
			if tt.stasisErr == nil {
				mockCall.EXPECT().ARIStasisStart(ctx, tt.stasisResp).Return(tt.handlerErr)
			}
			if tt.expectHangingUp {
				mockChannel.EXPECT().HangingUp(ctx, "ch-1", ari.ChannelCauseNoRouteDestination).Return(nil, tt.hangingUpErr)
			}
			if tt.expectAsteriskHangup != ari.ChannelCauseUnknown {
				mockChannel.EXPECT().HangingUpWithAsteriskID(ctx, "ast-1", "ch-1", tt.expectAsteriskHangup).Return(tt.asteriskHangupErr).Times(1)
			}

			err := h.EventHandlerStasisStart(ctx, e)
			if (err != nil) != (tt.stasisErr != nil || tt.handlerErr != nil) {
				t.Errorf("Wrong match. got err: %v", err)
			}
			if tt.stasisErr != nil && !errors.Is(err, tt.stasisErr) {
				t.Errorf("Wrong match. the original error must be returned. got: %v", err)
			}
		})
	}
}

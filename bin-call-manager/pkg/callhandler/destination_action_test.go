package callhandler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	commonidentity "monorepo/bin-common-handler/models/identity"

	fmaction "monorepo/bin-flow-manager/models/action"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/pkg/channelhandler"
	"monorepo/bin-call-manager/pkg/dbhandler"
)

func Test_Play_afterCheck(t *testing.T) {
	id := uuid.FromStringOrNil("7a1c3b2e-6f0d-4d0f-8e0a-0d4f2a9b6c01")
	actionID := uuid.FromStringOrNil("7a1c3b2e-6f0d-4d0f-8e0a-0d4f2a9b6c02")
	executed := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	later := executed.Add(time.Second)

	newCall := func(mod func(c *call.Call)) *call.Call {
		c := &call.Call{
			Identity:  commonidentity.Identity{ID: id},
			ChannelID: "ch",
			Status:    call.StatusProgressing,
			Action:    fmaction.Action{ID: actionID, TMExecute: &executed},
		}
		if mod != nil {
			mod(c)
		}
		return c
	}
	hold := newCall(func(c *call.Call) { c.ActionNextHold = true })
	movedOn := newCall(func(c *call.Call) { c.Action.ID = uuid.Nil })
	boom := errors.New("boom")

	tests := []struct {
		name string

		checkErr error
		reads    []*call.Call // reads of the call after the check. nil is a read error.

		expectPlayChannel string // empty: nothing is played
		expectErr         bool
	}{
		{name: "still on the action", reads: []*call.Call{newCall(nil)}, expectPlayChannel: "ch"},
		{name: "the channel has changed", reads: []*call.Call{newCall(func(c *call.Call) { c.ChannelID = "recovered" })}, expectPlayChannel: "recovered"},
		{name: "another action", reads: []*call.Call{movedOn}},
		{name: "same action executed again", reads: []*call.Call{newCall(func(c *call.Call) { c.Action.TMExecute = &later })}},
		{name: "hung up", reads: []*call.Call{newCall(func(c *call.Call) { c.Status = call.StatusHangup })}},
		{name: "terminating", reads: []*call.Call{newCall(func(c *call.Call) { c.Status = call.StatusTerminating })}},
		{name: "canceling", reads: []*call.Call{newCall(func(c *call.Call) { c.Status = call.StatusCanceling })}},
		{name: "next action lookup moves the call", reads: []*call.Call{hold, hold, movedOn}},
		{name: "next action lookup fails", reads: []*call.Call{hold, newCall(nil)}, expectPlayChannel: "ch"},
		{name: "refused url", checkErr: boom, reads: []*call.Call{newCall(nil)}, expectErr: true},
		{name: "refused url of an action the call has left", checkErr: boom, reads: []*call.Call{movedOn}},
		{name: "read error", reads: []*call.Call{nil}, expectErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockDB := dbhandler.NewMockDBHandler(mc)
			mockChannel := channelhandler.NewMockChannelHandler(mc)
			h := &callHandler{db: mockDB, channelHandler: mockChannel, urlChecker: &fakeURLChecker{err: tt.checkErr}}

			calls := []any{mockDB.EXPECT().CallGet(gomock.Any(), id).Return(newCall(nil), nil)}
			for _, c := range tt.reads {
				if c == nil {
					calls = append(calls, mockDB.EXPECT().CallGet(gomock.Any(), id).Return(nil, boom))
					continue
				}
				calls = append(calls, mockDB.EXPECT().CallGet(gomock.Any(), id).Return(c, nil))
			}
			gomock.InOrder(calls...)
			if tt.expectPlayChannel != "" {
				mockChannel.EXPECT().Play(gomock.Any(), tt.expectPlayChannel, gomock.Any(), []string{"sound:http://8.8.8.8/a.wav"}, "", 0, 0).Return(nil)
			}

			err := h.Play(context.Background(), id, true, []string{"http://8.8.8.8/a.wav"})
			if tt.expectErr != (err != nil) {
				t.Errorf("Wrong match. expect error: %v, got: %v", tt.expectErr, err)
			}
		})
	}
}

// Test_Play_checksTheGivenURLs checks that the checker sees every url and Asterisk gets them unchanged.
func Test_Play_checksTheGivenURLs(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockDB := dbhandler.NewMockDBHandler(mc)
	mockChannel := channelhandler.NewMockChannelHandler(mc)
	checker := &fakeURLChecker{}
	h := &callHandler{db: mockDB, channelHandler: mockChannel, urlChecker: checker}

	id := uuid.FromStringOrNil("7a1c3b2e-6f0d-4d0f-8e0a-0d4f2a9b6c03")
	urls := []string{"https://github.com/o/r/raw/main/a.wav", "http://example.com/b.mp3?x=1"}
	mockDB.EXPECT().CallGet(gomock.Any(), id).Return(&call.Call{Identity: commonidentity.Identity{ID: id}, ChannelID: "ch"}, nil)
	mockChannel.EXPECT().Play(gomock.Any(), "ch", gomock.Any(), []string{"sound:" + urls[0], "sound:" + urls[1]}, "", 0, 0).Return(nil)

	if err := h.Play(context.Background(), id, false, urls); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
	if len(checker.urls) != 2 || checker.urls[0] != urls[0] || checker.urls[1] != urls[1] {
		t.Errorf("Wrong match. expect: %v, got: %v", urls, checker.urls)
	}
}

func Test_checkExternalHost(t *testing.T) {
	resolver := &fakeHostResolver{addrs: map[string][]string{
		"media.test":  {"2606:4700:4700::1111", "93.184.216.34"},
		"v6.test":     {"2606:4700:4700::1111"},
		"inside.test": {"10.1.1.1"},
		"mixed.test":  {"93.184.216.34", "127.0.0.1"},
	}}

	tests := []struct {
		name string

		host           string
		transport      string
		connectionType string

		expect    string
		expectErr bool
	}{
		{name: "public address", host: "8.8.8.8:5000", expect: "8.8.8.8:5000"},
		{name: "name becomes the ipv4 address", host: "media.test:5000", transport: "udp", expect: "93.184.216.34:5000"},
		{name: "ipv6 only name", host: "v6.test:5000", transport: "tcp", expect: "[2606:4700:4700::1111]:5000"},
		{name: "mapped address", host: "[::ffff:8.8.8.8]:5000", expect: "8.8.8.8:5000"},
		{name: "unknown transport is an address", host: "10.0.0.1:5000", transport: "sctp", expectErr: true},
		{name: "internal address", host: "192.168.1.100:8000", expectErr: true},
		{name: "loopback ipv6", host: "[::1]:8000", expectErr: true},
		{name: "internal name", host: "inside.test:5000", expectErr: true},
		{name: "one address is internal", host: "mixed.test:5000", expectErr: true},
		{name: "unknown name", host: "unknown.test:5000", expectErr: true},
		{name: "no port", host: "media.test", expectErr: true},
		{name: "port zero", host: "media.test:0", expectErr: true},
		{name: "port too large", host: "media.test:65536", expectErr: true},
		{name: "port with a path", host: "media.test:5000/x", expectErr: true},
		{name: "empty", host: "", expectErr: true},
		{name: "incoming without websocket", host: "INCOMING", expectErr: true},

		{name: "websocket incoming", host: "INCOMING", transport: "websocket", expect: "INCOMING"},
		{name: "websocket upper case transport", host: "INCOMING", transport: "WebSocket", expect: "INCOMING"},
		{name: "websocket server without host", transport: "websocket", connectionType: "server", expect: ""},
		{name: "websocket client without host", transport: "websocket", connectionType: "client", expectErr: true},
		{name: "websocket connection name", host: "other", transport: "websocket", expectErr: true},
		{name: "websocket address", host: "8.8.8.8:5000", transport: "WEBSOCKET", expectErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &callHandler{hostResolver: resolver}

			res, err := h.checkExternalHost(context.Background(), tt.host, tt.transport, tt.connectionType)
			if tt.expectErr != (err != nil) {
				t.Fatalf("Wrong match. expect error: %v, got: %v", tt.expectErr, err)
			}
			if res != tt.expect {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.expect, res)
			}
		})
	}
}

package subscribehandler

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	cmcall "monorepo/bin-call-manager/models/call"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"
	"monorepo/bin-tts-manager/models/streaming"
	"monorepo/bin-tts-manager/pkg/speakinghandler"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"
)

var errTest = errors.New("test failure")

// The exact bind set on the global topic exchange.
func Test_topicPatterns_golden(t *testing.T) {
	expected := []string{
		"call-manager.call.*.hangup",
		"call-manager.confbridge.*.terminated",
	}
	if !reflect.DeepEqual(topicPatterns, expected) {
		t.Errorf("Wrong topic patterns. expect: %v, got: %v", expected, topicPatterns)
	}
}

func Test_Run(t *testing.T) {
	const queue = string(commonoutline.QueueNameTTSSubscribe)

	tests := []struct {
		name      string
		failAt    string
		expectErr bool
	}{
		{name: "normal"},
		{name: "queue failure", failAt: "queue", expectErr: true},
		{name: "exchange failure", failAt: "exchange", expectErr: true},
		{name: "bind failure", failAt: "bind", expectErr: true},
		{name: "consume failure is logged", failAt: "consume"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			mockSock := sockhandler.NewMockSockHandler(mc)
			result := func(step string) error {
				if tt.failAt == step {
					return errTest
				}
				return nil
			}

			consumed := make(chan struct{})
			calls := []any{mockSock.EXPECT().QueueCreate(queue, "normal").Return(result("queue"))}
			if tt.failAt != "queue" {
				calls = append(calls, mockSock.EXPECT().TopicCreateWithKind(string(commonoutline.QueueNameEvent), "topic").Return(result("exchange")))
			}
			if tt.failAt != "queue" && tt.failAt != "exchange" {
				count := len(topicPatterns)
				if tt.failAt == "bind" {
					count = 1
				}
				for _, pattern := range topicPatterns[:count] {
					calls = append(calls, mockSock.EXPECT().QueueBind(queue, pattern, string(commonoutline.QueueNameEvent), false, nil).Return(result("bind")))
				}
			}
			if !tt.expectErr {
				calls = append(calls, mockSock.EXPECT().ConsumeMessage(gomock.Any(), queue, string(commonoutline.ServiceNameTTSManager), false, false, false, 10, gomock.Any()).
					DoAndReturn(func(context.Context, string, string, bool, bool, bool, int, sock.CbMsgConsume) error {
						defer close(consumed)
						return result("consume")
					}))
			}
			gomock.InOrder(calls...)

			h := NewSubscribeHandler(mockSock, commonoutline.QueueNameTTSSubscribe, nil)
			if err := h.Run(); tt.expectErr != (err != nil) {
				t.Errorf("Wrong match. expect error: %v, got: %v", tt.expectErr, err)
			}
			if !tt.expectErr {
				select {
				case <-consumed:
				case <-time.After(time.Second):
					t.Errorf("not consumed")
				}
			}
		})
	}
}

func Test_processEvent(t *testing.T) {
	id := uuid.Must(uuid.NewV4())
	early := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	late := early.Add(time.Minute)

	marshal := func(v any) []byte {
		res, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("could not marshal: %v", err)
		}
		return res
	}
	callData := marshal(cmcall.Call{Identity: commonidentity.Identity{ID: id}, TMHangup: &early})
	terminated := marshal(cmconfbridge.Confbridge{Identity: commonidentity.Identity{ID: id}, TMUpdate: &late})
	deleted := marshal(cmconfbridge.Confbridge{Identity: commonidentity.Identity{ID: id}, TMUpdate: &late, TMDelete: &early})

	callTypes := []streaming.ReferenceType{streaming.ReferenceTypeCall, streaming.ReferenceTypeCallJoin}
	confbridgeTypes := []streaming.ReferenceType{streaming.ReferenceTypeConfbridge}
	publisher := string(commonoutline.ServiceNameCallManager)

	tests := []struct {
		name  string
		event *sock.Event

		expectTypes []streaming.ReferenceType
		expectEnd   *time.Time
		endErr      error
		expectErr   bool
	}{
		{name: "call hangup", event: &sock.Event{Publisher: publisher, Type: cmcall.EventTypeCallHangup, Data: callData}, expectTypes: callTypes, expectEnd: &early},
		{name: "confbridge terminated", event: &sock.Event{Publisher: publisher, Type: cmconfbridge.EventTypeConfbridgeTerminated, Data: terminated}, expectTypes: confbridgeTypes, expectEnd: &late},
		{name: "confbridge deleted earlier", event: &sock.Event{Publisher: publisher, Type: cmconfbridge.EventTypeConfbridgeTerminated, Data: deleted}, expectTypes: confbridgeTypes, expectEnd: &early},
		// an error makes the consumer retry the event
		{name: "failure is returned", event: &sock.Event{Publisher: publisher, Type: cmcall.EventTypeCallHangup, Data: callData}, expectTypes: callTypes, expectEnd: &early, endErr: errTest, expectErr: true},
		{name: "broken call", event: &sock.Event{Publisher: publisher, Type: cmcall.EventTypeCallHangup, Data: []byte("{")}, expectErr: true},
		{name: "broken confbridge", event: &sock.Event{Publisher: publisher, Type: cmconfbridge.EventTypeConfbridgeTerminated, Data: []byte("{")}, expectErr: true},
		{name: "other event", event: &sock.Event{Publisher: publisher, Type: "call_created"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			mockSpeaking := speakinghandler.NewMockSpeakingHandler(mc)
			if tt.expectTypes != nil {
				mockSpeaking.EXPECT().EndByReference(gomock.Any(), tt.expectTypes, id, tt.expectEnd).Return(tt.endErr)
			}

			h := &subscribeHandler{speakingHandler: mockSpeaking}
			if err := h.processEvent(tt.event); tt.expectErr != (err != nil) {
				t.Errorf("Wrong match. expect error: %v, got: %v", tt.expectErr, err)
			}
		})
	}
}

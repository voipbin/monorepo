package subscribehandler

import (
	"context"
	"errors"
	"testing"

	cmcall "monorepo/bin-call-manager/models/call"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"
	cucustomer "monorepo/bin-customer-manager/models/customer"
	tmstreaming "monorepo/bin-transcribe-manager/models/streaming"
	tmtranscribe "monorepo/bin-transcribe-manager/models/transcribe"
	tmtranscript "monorepo/bin-transcribe-manager/models/transcript"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-interpret-manager/pkg/interprethandler"
)

const testIDStr = "6f1c0a52-3d0e-4a0c-9d1a-0a1b2c3d4e11"

var testID = uuid.FromStringOrNil(testIDStr)

func newTestHandler(t *testing.T) (*subscribeHandler, *interprethandler.MockInterpretHandler, *sockhandler.MockSockHandler) {
	mc := gomock.NewController(t)
	t.Cleanup(mc.Finish)

	mockSock := sockhandler.NewMockSockHandler(mc)
	mockInterpret := interprethandler.NewMockInterpretHandler(mc)

	h := NewSubscribeHandler(mockSock, commonoutline.QueueNameInterpretSubscribe, mockInterpret).(*subscribeHandler)
	return h, mockInterpret, mockSock
}

func Test_Run(t *testing.T) {
	queue := string(commonoutline.QueueNameInterpretSubscribe)
	event := string(commonoutline.QueueNameEvent)

	t.Run("sequencing", func(t *testing.T) {
		h, _, mockSock := newTestHandler(t)

		calls := []any{
			mockSock.EXPECT().QueueCreate(queue, "normal").Return(nil),
			mockSock.EXPECT().TopicCreateWithKind(event, "topic").Return(nil),
		}
		for _, p := range topicPatterns {
			calls = append(calls, mockSock.EXPECT().QueueBind(queue, p, event, false, nil).Return(nil))
		}
		gomock.InOrder(calls...)
		mockSock.EXPECT().ConsumeMessage(gomock.Any(), queue, constConsumerName, false, false, false, 10, gomock.Any()).Return(nil).AnyTimes()

		if err := h.Run(); err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	})

	t.Run("queue create error", func(t *testing.T) {
		h, _, mockSock := newTestHandler(t)
		mockSock.EXPECT().QueueCreate(queue, "normal").Return(errors.New("e"))
		if err := h.Run(); err == nil {
			t.Error("want error")
		}
	})

	t.Run("topic create error", func(t *testing.T) {
		h, _, mockSock := newTestHandler(t)
		mockSock.EXPECT().QueueCreate(queue, "normal").Return(nil)
		mockSock.EXPECT().TopicCreateWithKind(event, "topic").Return(errors.New("e"))
		if err := h.Run(); err == nil {
			t.Error("want error")
		}
	})

	t.Run("bind error stops before consume", func(t *testing.T) {
		h, _, mockSock := newTestHandler(t)
		mockSock.EXPECT().QueueCreate(queue, "normal").Return(nil)
		mockSock.EXPECT().TopicCreateWithKind(event, "topic").Return(nil)
		mockSock.EXPECT().QueueBind(queue, topicPatterns[0], event, false, nil).Return(errors.New("e"))
		if err := h.Run(); err == nil {
			t.Error("want error")
		}
	})
}

func Test_topicPatterns(t *testing.T) {
	if len(topicPatterns) != 11 {
		t.Errorf("topicPatterns = %d, want 11", len(topicPatterns))
	}
	seen := map[string]bool{}
	for _, p := range topicPatterns {
		if p == "" || seen[p] {
			t.Errorf("empty or duplicate pattern: %q", p)
		}
		seen[p] = true
	}
}

func Test_processEvent_routing(t *testing.T) {
	cm := string(commonoutline.ServiceNameCallManager)
	tm := string(commonoutline.ServiceNameTranscribeManager)
	cu := string(commonoutline.ServiceNameCustomerManager)

	idBody := []byte(`{"id":"` + testIDStr + `"}`)
	joinedBody := []byte(`{"id":"` + testIDStr + `","joined_call_id":"` + testIDStr + `"}`)
	leavedBody := []byte(`{"id":"` + testIDStr + `","leaved_call_id":"` + testIDStr + `"}`)

	m := func(mock *interprethandler.MockInterpretHandler) *interprethandler.MockInterpretHandlerMockRecorder {
		return mock.EXPECT()
	}

	tests := []struct {
		name      string
		publisher string
		evType    string
		data      []byte
		expect    func(mock *interprethandler.MockInterpretHandler, ret error)
	}{
		{"call progressing", cm, cmcall.EventTypeCallProgressing, idBody, func(mock *interprethandler.MockInterpretHandler, ret error) {
			m(mock).EventCMCallProgressing(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, c *cmcall.Call) error {
				if c.ID != testID {
					t.Errorf("call id = %s", c.ID)
				}
				return ret
			})
		}},
		{"call hangup", cm, cmcall.EventTypeCallHangup, idBody, func(mock *interprethandler.MockInterpretHandler, ret error) {
			m(mock).EventCMCallHangup(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, c *cmcall.Call) error {
				if c.ID != testID {
					t.Errorf("call id = %s", c.ID)
				}
				return ret
			})
		}},
		{"confbridge joined", cm, cmconfbridge.EventTypeConfbridgeJoined, joinedBody, func(mock *interprethandler.MockInterpretHandler, ret error) {
			m(mock).EventCMConfbridgeJoined(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, e *cmconfbridge.EventConfbridgeJoined) error {
				if e.ID != testID || e.JoinedCallID != testID {
					t.Errorf("unexpected payload: %s %s", e.ID, e.JoinedCallID)
				}
				return ret
			})
		}},
		{"confbridge leaved", cm, cmconfbridge.EventTypeConfbridgeLeaved, leavedBody, func(mock *interprethandler.MockInterpretHandler, ret error) {
			m(mock).EventCMConfbridgeLeaved(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, e *cmconfbridge.EventConfbridgeLeaved) error {
				if e.ID != testID || e.LeavedCallID != testID {
					t.Errorf("unexpected payload: %s %s", e.ID, e.LeavedCallID)
				}
				return ret
			})
		}},
		{"confbridge terminated", cm, cmconfbridge.EventTypeConfbridgeTerminated, idBody, func(mock *interprethandler.MockInterpretHandler, ret error) {
			m(mock).EventCMConfbridgeTerminated(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, c *cmconfbridge.Confbridge) error {
				if c.ID != testID {
					t.Errorf("id = %s", c.ID)
				}
				return ret
			})
		}},
		{"transcript created", tm, tmtranscript.EventTypeTranscriptCreated, idBody, func(mock *interprethandler.MockInterpretHandler, ret error) {
			m(mock).EventTMTranscriptCreated(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, v *tmtranscript.Transcript) error {
				if v.ID != testID {
					t.Errorf("id = %s", v.ID)
				}
				return ret
			})
		}},
		{"speech started", tm, tmstreaming.EventTypeSpeechStarted, idBody, func(mock *interprethandler.MockInterpretHandler, ret error) {
			m(mock).EventTMSpeechStarted(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, v *tmstreaming.Speech) error {
				if v.ID != testID {
					t.Errorf("id = %s", v.ID)
				}
				return ret
			})
		}},
		{"speech ended", tm, tmstreaming.EventTypeSpeechEnded, idBody, func(mock *interprethandler.MockInterpretHandler, ret error) {
			m(mock).EventTMSpeechEnded(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, v *tmstreaming.Speech) error {
				if v.ID != testID {
					t.Errorf("id = %s", v.ID)
				}
				return ret
			})
		}},
		{"transcribe done", tm, tmtranscribe.EventTypeTranscribeDone, idBody, func(mock *interprethandler.MockInterpretHandler, ret error) {
			m(mock).EventTMTranscribeDone(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, v *tmtranscribe.Transcribe) error {
				if v.ID != testID {
					t.Errorf("id = %s", v.ID)
				}
				return ret
			})
		}},
		{"streaming stopped", tm, tmstreaming.EventTypeStreamingStopped, idBody, func(mock *interprethandler.MockInterpretHandler, ret error) {
			m(mock).EventTMStreamingStopped(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, v *tmstreaming.Streaming) error {
				if v.ID != testID {
					t.Errorf("id = %s", v.ID)
				}
				return ret
			})
		}},
		{"customer deleted", cu, cucustomer.EventTypeCustomerDeleted, idBody, func(mock *interprethandler.MockInterpretHandler, ret error) {
			m(mock).EventCUCustomerDeleted(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, v *cucustomer.Customer) error {
				if v.ID != testID {
					t.Errorf("id = %s", v.ID)
				}
				return ret
			})
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ev := &sock.Event{Publisher: tt.publisher, Type: tt.evType, DataType: "application/json", Data: tt.data}

			// handler returns nil
			h, mockInterpret, _ := newTestHandler(t)
			tt.expect(mockInterpret, nil)
			if err := h.processEvent(ev); err != nil {
				t.Errorf("processEvent() error = %v", err)
			}

			// handler error is returned by processEvent but swallowed by processEventRun
			h, mockInterpret, _ = newTestHandler(t)
			handlerErr := errors.New("handler failed")
			tt.expect(mockInterpret, handlerErr)
			if err := h.processEvent(ev); !errors.Is(err, handlerErr) {
				t.Errorf("processEvent() error = %v, want %v", err, handlerErr)
			}
			h, mockInterpret, _ = newTestHandler(t)
			tt.expect(mockInterpret, handlerErr)
			if err := h.processEventRun(ev); err != nil {
				t.Errorf("processEventRun() must swallow the error, got %v", err)
			}

			// invalid payload: handler is never called (no expectation set)
			h, _, _ = newTestHandler(t)
			bad := &sock.Event{Publisher: tt.publisher, Type: tt.evType, Data: []byte("{bad json")}
			if err := h.processEvent(bad); err == nil {
				t.Error("invalid payload must return an error")
			}
			if err := h.processEventRun(bad); err != nil {
				t.Errorf("processEventRun() must swallow the decode error, got %v", err)
			}

			// empty payload is not valid json
			if err := h.processEvent(&sock.Event{Publisher: tt.publisher, Type: tt.evType}); err == nil {
				t.Error("empty payload must return an error")
			}
		})
	}
}

func Test_processEvent_ignored(t *testing.T) {
	cm := string(commonoutline.ServiceNameCallManager)
	tm := string(commonoutline.ServiceNameTranscribeManager)
	cu := string(commonoutline.ServiceNameCustomerManager)

	tests := []struct {
		name      string
		publisher string
		evType    string
	}{
		{"unknown type of call-manager", cm, "call_created"},
		{"unknown publisher", "other-manager", cmcall.EventTypeCallHangup},
		{"known type from wrong publisher", tm, cmcall.EventTypeCallProgressing},
		{"customer type from call-manager", cm, cucustomer.EventTypeCustomerDeleted},
		{"transcribe interim speech", tm, tmstreaming.EventTypeSpeechInterim},
		{"customer created", cu, cucustomer.EventTypeCustomerCreated},
		{"empty", "", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, _, _ := newTestHandler(t) // no expectation: any handler call fails the test
			// valid and invalid payloads are both ignored, the payload is not even decoded
			for _, data := range [][]byte{[]byte(`{"id":"` + testIDStr + `"}`), []byte("{bad")} {
				if err := h.processEvent(&sock.Event{Publisher: tt.publisher, Type: tt.evType, Data: data}); err != nil {
					t.Errorf("processEvent() error = %v, want nil", err)
				}
			}
		})
	}
}

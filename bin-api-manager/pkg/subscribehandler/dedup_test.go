package subscribehandler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/gorilla/websocket"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-api-manager/pkg/pubsubhandler"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/requesthandler"
	tkparticipant "monorepo/bin-talk-manager/models/participant"
)

const (
	dedupCustomerID = "a1b2c3d4-0000-0000-0000-0000000000c1"
	dedupOwnerID    = "a1b2c3d4-0000-0000-0000-0000000000a1"
	dedupOtherID    = "a1b2c3d4-0000-0000-0000-0000000000a2"
	dedupResourceID = "ca740000-0000-0000-0000-000000000001"
	dedupSentinelID = "ca740000-0000-0000-0000-0000000000ff"
	dedupChatID     = "ca740000-0000-0000-0000-000000000011"
)

// dedupConn is one websocket connection of a client: a subscriber of the broker whose frames
// are collected from the other end of a real websocket.
type dedupConn struct {
	sub    pubsubhandler.SubHandler
	frames chan string
}

func newDedupConn(t *testing.T, b pubsubhandler.BrokerHandler, prefixes ...string) *dedupConn {
	t.Helper()

	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	frames := make(chan string, 1000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		for {
			_, m, errRead := conn.ReadMessage()
			if errRead != nil {
				return
			}
			frames <- string(m)
		}
	}))

	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		srv.Close()
		t.Fatalf("Could not dial the test websocket. err: %v", err)
	}

	sub := b.NewSubHandler()
	for _, p := range prefixes {
		if errSub := sub.Subscribe(p); errSub != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", errSub)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = sub.Run(ctx, ws) }()

	t.Cleanup(func() {
		cancel()
		sub.Terminate()
		_ = ws.Close()
		srv.Close()
	})

	return &dedupConn{sub: sub, frames: frames}
}

// count returns how many frames of the resource arrived before the frame of the sentinel
// resource. The frames of one connection keep their order, so everything published before the
// sentinel is counted without waiting.
func (c *dedupConn) count(t *testing.T, resourceID string) int {
	t.Helper()

	n := 0
	for {
		select {
		case f := <-c.frames:
			if strings.Contains(f, dedupSentinelID) {
				return n
			}
			if strings.Contains(f, resourceID) {
				n++
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("Timed out waiting for the sentinel frame. counted: %d", n)
			return n
		}
	}
}

func newDedupHandler(t *testing.T, b pubsubhandler.BrokerHandler) (*subscribeHandler, *requesthandler.MockRequestHandler) {
	t.Helper()
	mc := gomock.NewController(t)
	t.Cleanup(mc.Finish)

	mockReq := requesthandler.NewMockRequestHandler(mc)
	return &subscribeHandler{pubHandler: b, reqHandler: mockReq}, mockReq
}

func dedupEvent(eventType, eventID, id string, extra map[string]any) *sock.Event {
	payload := map[string]any{"id": id, "customer_id": dedupCustomerID, "owner_id": dedupOwnerID}
	for k, v := range extra {
		payload[k] = v
	}
	data, _ := json.Marshal(payload)

	return &sock.Event{Type: eventType, Publisher: "webhook-manager", DataType: "application/json", Data: data, EventID: eventID}
}

func dedupSentinel(t *testing.T, h *subscribeHandler) {
	t.Helper()
	// subscribed by every test connection, so that its frame closes the counted range.
	if err := h.processEventWebhookManagerRoutingKeyedEvent(context.Background(), dedupEvent("sentinel_created", "", dedupSentinelID, nil)); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
}

const dedupSentinelPrefix = "customer_id:" + dedupCustomerID + ":sentinel"

// AC1 to AC4 and AC7: one frame for every form of subscription, for one event.
func Test_frames_perSubscription(t *testing.T) {
	cid := dedupCustomerID

	tests := []struct {
		name string

		eventType string
		extra     map[string]any
		resource  string // the resource name of the event
		prefixes  []string

		expect int
	}{
		{"AC1 customer resource prefix", "call_created", nil, "call", []string{"customer_id:" + cid + ":call"}, 1},
		{"AC1 customer scope prefix", "call_created", nil, "call", []string{"customer_id:" + cid}, 1},
		{"AC1 customer scope with the trailing colon", "call_created", nil, "call", []string{"customer_id:" + cid + ":"}, 1},
		{"AC1 customer resource with the trailing colon", "call_created", nil, "call", []string{"customer_id:" + cid + ":call:"}, 1},
		{"AC1 agent resource prefix", "call_created", nil, "call", []string{"agent_id:" + dedupOwnerID + ":call"}, 1},
		{"AC2 partial resource name of chat family", "chatmessage_created", map[string]any{"chat_id": dedupChatID}, "chatmessage", []string{"customer_id:" + cid + ":chat"}, 1},
		{"AC2 partial resource name of webchat", "webchat_message_created", map[string]any{"session_id": dedupChatID}, "webchat", []string{"customer_id:" + cid + ":webchat"}, 1},
		{"AC3 old format full subscription", "call_created", nil, "call", []string{"customer_id:" + cid + ":call:" + dedupResourceID}, 1},
		{"AC3 new format prefix subscription", "call_created", nil, "call", []string{"customer_id:" + cid + ":call:call_created"}, 1},
		{"AC4 overlapping prefixes of one scope", "call_created", nil, "call", []string{"customer_id:" + cid, "customer_id:" + cid + ":call", "customer_id:" + cid + ":call:"}, 1},
		{"AC4 customer scope and agent scope together", "call_created", nil, "call", []string{"customer_id:" + cid + ":call", "agent_id:" + dedupOwnerID + ":call"}, 1},
		{"AC7 direct token of a webchat session", "webchat_message_created", map[string]any{"session_id": dedupChatID}, "webchat", []string{"customer_id:" + cid + ":webchat_session:" + dedupChatID}, 1},
		{"AC7 direct token of an aicall", "aimessage_created", map[string]any{"aicall_id": dedupChatID}, "aimessage", []string{"customer_id:" + cid + ":aicall:" + dedupChatID}, 1},
		{"no match", "call_created", nil, "call", []string{"customer_id:" + cid + ":conference"}, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := pubsubhandler.NewBrokerHandler()
			h, mockReq := newDedupHandler(t, b)
			mockReq.EXPECT().TalkV1ParticipantList(gomock.Any(), uuid.FromStringOrNil(dedupChatID)).Return([]*tkparticipant.Participant{
				{Owner: commonidentity.Owner{OwnerID: uuid.FromStringOrNil(dedupOwnerID)}},
				{Owner: commonidentity.Owner{OwnerID: uuid.FromStringOrNil(dedupOtherID)}},
			}, nil).AnyTimes()

			conn := newDedupConn(t, b, append(tt.prefixes, dedupSentinelPrefix)...)

			if err := h.processEventWebhookManagerRoutingKeyedEvent(context.Background(), dedupEvent(tt.eventType, "", dedupResourceID, tt.extra)); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			dedupSentinel(t, h)

			if got := conn.count(t, `"id":"`+dedupResourceID+`"`); got != tt.expect {
				t.Errorf("Wrong frame count. expect: %d, got: %d", tt.expect, got)
			}
		})
	}
}

// the frame keeps the payload and adds only event_type; no event id key appears in it.
func Test_frame_payload(t *testing.T) {
	b := pubsubhandler.NewBrokerHandler()
	h, _ := newDedupHandler(t, b)
	conn := newDedupConn(t, b, "customer_id:"+dedupCustomerID+":call", dedupSentinelPrefix)

	if err := h.processEventWebhookManagerRoutingKeyedEvent(context.Background(), dedupEvent("call_created", "event-1", dedupResourceID, nil)); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	select {
	case f := <-conn.frames:
		got := map[string]any{}
		if err := json.Unmarshal([]byte(f), &got); err != nil {
			t.Fatalf("Wrong frame. err: %v", err)
		}
		expect := map[string]any{"id": dedupResourceID, "customer_id": dedupCustomerID, "owner_id": dedupOwnerID, "event_type": "call_created"}
		if fmt.Sprint(got) != fmt.Sprint(expect) {
			t.Errorf("Wrong frame.\nexpect: %v\ngot: %v", expect, got)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("Timed out waiting for the frame.")
	}
}

// AC5: the messages of one logical event (one per routing key) reach this pod and are handled
// concurrently, one goroutine per message. Every connection gets one frame. Run with -race.
// Each message produces the same topic set, and every connection subscribes the exact topic of
// one format, so one message alone matches a connection at most once.
func Test_frames_sameEventManyMessages(t *testing.T) {
	cid, oid, rid := dedupCustomerID, dedupOwnerID, dedupResourceID

	for i := 0; i < 20; i++ {
		b := pubsubhandler.NewBrokerHandler()
		h, _ := newDedupHandler(t, b)

		customerConn := newDedupConn(t, b, "customer_id:"+cid+":call:call_created:"+rid, dedupSentinelPrefix)
		agentConn := newDedupConn(t, b, "agent_id:"+oid+":call:call_created:"+rid, dedupSentinelPrefix)
		bothConn := newDedupConn(t, b, "customer_id:"+cid+":call:call_created:"+rid, "agent_id:"+oid+":call:call_created:"+rid, dedupSentinelPrefix)

		eventID := fmt.Sprintf("event-%d", i)
		var wg sync.WaitGroup
		for n := 0; n < 3; n++ { // customer key, owner key, one participant key
			wg.Add(1)
			go func() {
				defer wg.Done()
				h.processEvent(dedupEvent("call_created", eventID, rid, nil))
			}()
		}
		wg.Wait()
		dedupSentinel(t, h)

		for name, c := range map[string]*dedupConn{"customer": customerConn, "agent": agentConn, "both": bothConn} {
			if got := c.count(t, `"id":"`+rid+`"`); got != 1 {
				t.Fatalf("Wrong frame count. connection: %s, round: %d, expect: 1, got: %d", name, i, got)
			}
		}
	}
}

// AC6: events that are not the same logical event are never suppressed.
func Test_frames_differentEventsAreNotSuppressed(t *testing.T) {
	tests := []struct {
		name string

		eventIDs []string
		payloads []string // "id" of each event, same when it is the same content
		expect   int
	}{
		{"same content, different event ids", []string{"e1", "e2"}, []string{dedupResourceID, dedupResourceID}, 2},
		{"same content, no event ids", []string{"", ""}, []string{dedupResourceID, dedupResourceID}, 2},
		{"same event id", []string{"e1", "e1"}, []string{dedupResourceID, dedupResourceID}, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := pubsubhandler.NewBrokerHandler()
			h, _ := newDedupHandler(t, b)
			conn := newDedupConn(t, b, "customer_id:"+dedupCustomerID+":call", dedupSentinelPrefix)

			for i, id := range tt.eventIDs {
				ev := dedupEvent("call_updated", id, tt.payloads[i], map[string]any{"status": fmt.Sprintf("s%d", i)})
				if err := h.processEventWebhookManagerRoutingKeyedEvent(context.Background(), ev); err != nil {
					t.Fatalf("Wrong match. expect: ok, got: %v", err)
				}
			}
			dedupSentinel(t, h)

			if got := conn.count(t, `"id":"`+dedupResourceID+`"`); got != tt.expect {
				t.Errorf("Wrong frame count. expect: %d, got: %d", tt.expect, got)
			}
		})
	}
}

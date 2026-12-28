package dbhandler

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/utilhandler"

	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/message"
	"monorepo/bin-conversation-manager/models/poppy"
	"monorepo/bin-conversation-manager/pkg/cachehandler"
)

func poppyTestHandler(t *testing.T) (*handler, *cachehandler.MockCacheHandler) {
	mc := gomock.NewController(t)
	t.Cleanup(mc.Finish)

	mockCache := cachehandler.NewMockCacheHandler(mc)
	return &handler{
		utilHandler: utilhandler.NewUtilHandler(),
		db:          dbTest,
		cache:       mockCache,
	}, mockCache
}

func poppyNewState(id, parent uuid.UUID, userID string, pending int) *poppy.State {
	var tm *time.Time
	if pending > 0 {
		now := time.Now().UTC()
		tm = &now
	}
	return &poppy.State{
		ConversationID:       id,
		CustomerID:           uuid.FromStringOrNil("11111111-0000-0000-0000-000000000001"),
		PoppyID:              uuid.FromStringOrNil("22222222-0000-0000-0000-000000000001"),
		ClientID:             "client-a",
		UserID:               userID,
		ParentConversationID: parent,
		Handoff:              poppy.HandoffNone,
		Responder:            poppy.ResponderAgent,
		PendingRequests:      pending,
		TMPending:            tm,
	}
}

func poppyMessageEvent(id string) *poppy.Event {
	return &poppy.Event{Type: poppy.EventTypeMessage, Message: &poppy.Message{ID: id, Role: poppy.RoleUser, Text: "hello"}}
}

// poppyCreate writes a new conversation with its first message.
func poppyCreate(t *testing.T, h *handler, mockCache *cachehandler.MockCacheHandler, id uuid.UUID, requestID string, parent *poppy.StateChange, parentID uuid.UUID) error {
	cv := &conversation.Conversation{
		Identity: commonidentity.Identity{ID: id, CustomerID: uuid.FromStringOrNil("11111111-0000-0000-0000-000000000001")},
		Type:     conversation.TypePoppy,
	}
	msgID := h.utilHandler.UUIDCreate()
	w := &poppy.Write{
		Request:         &poppy.Request{OwnerHash: t.Name(), RequestID: requestID, RequestHash: "h1", ConversationID: id},
		Parent:          parent,
		NewConversation: cv,
		NewState:        poppyNewState(id, parentID, "user-"+id.String(), 1),
		Self:            &poppy.StateChange{ConversationID: id, RequireOpen: true, Events: []*poppy.Event{poppyMessageEvent(requestID)}},
		Message: &message.Message{
			Identity:       commonidentity.Identity{ID: msgID, CustomerID: cv.CustomerID},
			ConversationID: id,
			Direction:      message.DirectionIncoming,
			Status:         message.StatusDone,
			ReferenceType:  message.ReferenceTypePoppy,
			ReferenceID:    msgID,
			Text:           "hello",
		},
	}
	mockCache.EXPECT().ConversationSet(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	return h.PoppyWrite(context.Background(), w)
}

func Test_PoppyWrite_CreateAndSequence(t *testing.T) {
	h, mockCache := poppyTestHandler(t)
	ctx := context.Background()
	id := uuid.FromStringOrNil("aaaaaaaa-0000-0000-0000-000000000001")

	if err := poppyCreate(t, h, mockCache, id, "req1", nil, uuid.Nil); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	st, err := h.PoppyStateGet(ctx, id)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if st.EventSeq != 1 || st.PendingRequests != 1 || st.Closed || st.Handoff != poppy.HandoffNone || st.Responder != poppy.ResponderAgent {
		t.Errorf("Wrong state. got: %+v", st)
	}
	if !st.Working(time.Now()) {
		t.Errorf("Wrong match. expect: working, got: not working")
	}

	// second write: a message plus two state events in one change, numbered 2, 3, 4
	pending := poppy.HandoffPending
	none := poppy.HandoffNone
	w := &poppy.Write{
		Request: &poppy.Request{OwnerHash: t.Name(), RequestID: "req2", RequestHash: "h2", ConversationID: id},
		Self: &poppy.StateChange{
			ConversationID: id, RequireOpen: true, SetHandoff: &none, Pending: poppy.PendingDec,
			Events: []*poppy.Event{
				poppy.NewStateEvent(pending, poppy.ResponderAgent, false),
				poppy.NewStateEvent(none, poppy.ResponderAgent, false),
				poppyMessageEvent("req2"),
			},
		},
	}
	if err := h.PoppyWrite(ctx, w); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	events, err := h.PoppyEventList(ctx, id, 0, 10)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if len(events) != 4 {
		t.Fatalf("Wrong match. expect: 4, got: %d", len(events))
	}
	for i, ev := range events {
		if ev.ID == "" || ev.CreatedAt == "" {
			t.Errorf("Wrong event. index: %d, got: %+v", i, ev)
		}
	}
	if events[1].Type != poppy.EventTypeState || events[1].Closed == nil || *events[1].Closed {
		t.Errorf("Wrong state event. got: %+v", events[1])
	}

	st, _ = h.PoppyStateGet(ctx, id)
	if st.EventSeq != 4 || st.PendingRequests != 0 {
		t.Errorf("Wrong state. got: %+v", st)
	}
	if st.Working(time.Now()) {
		t.Errorf("Wrong match. expect: not working")
	}

	// paging by sequence
	page, _ := h.PoppyEventList(ctx, id, 2, 10)
	if len(page) != 2 || page[0].ID != events[2].ID {
		t.Errorf("Wrong page. got: %d", len(page))
	}
	convID, seq, ev, err := h.PoppyEventGetByID(ctx, events[2].ID)
	if err != nil || convID != id || seq != 3 || ev.ID != events[2].ID {
		t.Errorf("Wrong match. got: %v, %d, %v, %v", convID, seq, ev, err)
	}
	if _, _, _, err := h.PoppyEventGetByID(ctx, "evt_unknown"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Wrong match. expect: ErrNotFound, got: %v", err)
	}
}

func Test_PoppyWrite_RequestRecord(t *testing.T) {
	h, mockCache := poppyTestHandler(t)
	ctx := context.Background()
	id := uuid.FromStringOrNil("aaaaaaaa-0000-0000-0000-000000000002")

	if err := poppyCreate(t, h, mockCache, id, "req1", nil, uuid.Nil); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	// the same request id is a duplicate and writes nothing
	err := h.PoppyWrite(ctx, &poppy.Write{
		Request: &poppy.Request{OwnerHash: t.Name(), RequestID: "req1", RequestHash: "h1", ConversationID: id},
		Self:    &poppy.StateChange{ConversationID: id, Events: []*poppy.Event{poppyMessageEvent("req1")}},
	})
	if !errors.Is(err, ErrDuplicateRequest) {
		t.Fatalf("Wrong match. expect: ErrDuplicateRequest, got: %v", err)
	}
	st, _ := h.PoppyStateGet(ctx, id)
	if st.EventSeq != 1 {
		t.Errorf("Wrong match. expect: 1, got: %d", st.EventSeq)
	}

	// the request ids are case sensitive
	if err := h.PoppyWrite(ctx, &poppy.Write{
		Request: &poppy.Request{OwnerHash: t.Name(), RequestID: "REQ1", RequestHash: "h3", ConversationID: id},
	}); err != nil {
		t.Errorf("Wrong match. expect: ok (request only write), got: %v", err)
	}

	got, err := h.PoppyRequestGet(ctx, t.Name(), "req1")
	if err != nil || got.RequestHash != "h1" || got.ConversationID != id {
		t.Errorf("Wrong match. got: %+v, %v", got, err)
	}
	got, err = h.PoppyRequestGet(ctx, t.Name(), "REQ1")
	if err != nil || got.RequestHash != "h3" {
		t.Errorf("Wrong match. got: %+v, %v", got, err)
	}
	if _, err := h.PoppyRequestGet(ctx, t.Name(), "missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Wrong match. expect: ErrNotFound, got: %v", err)
	}
}

func Test_PoppyWrite_ConditionFailedRollsBack(t *testing.T) {
	h, mockCache := poppyTestHandler(t)
	ctx := context.Background()
	id := uuid.FromStringOrNil("aaaaaaaa-0000-0000-0000-000000000003")

	if err := poppyCreate(t, h, mockCache, id, "req1", nil, uuid.Nil); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	pending := poppy.HandoffPending
	err := h.PoppyWrite(ctx, &poppy.Write{
		Request: &poppy.Request{OwnerHash: t.Name(), RequestID: "req2", RequestHash: "h2", ConversationID: id},
		Self: &poppy.StateChange{
			ConversationID: id, RequireOpen: true, ExpectHandoff: &pending,
			Events: []*poppy.Event{poppyMessageEvent("req2")},
		},
	})
	if !errors.Is(err, ErrConditionFailed) {
		t.Fatalf("Wrong match. expect: ErrConditionFailed, got: %v", err)
	}

	// neither the request record nor the sequence was consumed
	if _, err := h.PoppyRequestGet(ctx, t.Name(), "req2"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Wrong match. expect: ErrNotFound, got: %v", err)
	}
	st, _ := h.PoppyStateGet(ctx, id)
	if st.EventSeq != 1 {
		t.Errorf("Wrong match. expect: 1, got: %d", st.EventSeq)
	}

	// a closed conversation does not accept a write that requires it open
	closed := true
	if err := h.PoppyWrite(ctx, &poppy.Write{
		Request: &poppy.Request{OwnerHash: t.Name(), RequestID: "req3", RequestHash: "h", ConversationID: id},
		Self:    &poppy.StateChange{ConversationID: id, RequireOpen: true, SetClosed: &closed, Pending: poppy.PendingReset, Events: []*poppy.Event{poppy.NewStateEvent(poppy.HandoffNone, poppy.ResponderAgent, true)}},
	}); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	err = h.PoppyWrite(ctx, &poppy.Write{
		Request: &poppy.Request{OwnerHash: t.Name(), RequestID: "req4", RequestHash: "h", ConversationID: id},
		Self:    &poppy.StateChange{ConversationID: id, RequireOpen: true, Events: []*poppy.Event{poppyMessageEvent("req4")}},
	})
	if !errors.Is(err, ErrConditionFailed) {
		t.Errorf("Wrong match. expect: ErrConditionFailed, got: %v", err)
	}
}

func Test_PoppyWrite_Direct(t *testing.T) {
	h, mockCache := poppyTestHandler(t)
	ctx := context.Background()
	parentID := uuid.FromStringOrNil("aaaaaaaa-0000-0000-0000-000000000004")
	directID := uuid.FromStringOrNil("aaaaaaaa-0000-0000-0000-000000000005")
	other := uuid.FromStringOrNil("aaaaaaaa-0000-0000-0000-000000000006")

	if err := poppyCreate(t, h, mockCache, parentID, "p1", nil, uuid.Nil); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	nilID := uuid.Nil
	open := func(directID uuid.UUID) *poppy.StateChange {
		return &poppy.StateChange{
			ConversationID: parentID, RequireOpen: true, ExpectOpenDirectID: &nilID, SetOpenDirectID: &directID,
			Events: []*poppy.Event{{Type: poppy.EventTypeDirectOpened, ConversationID: directID.String()}},
		}
	}

	if err := poppyCreate(t, h, mockCache, directID, "d1", open(directID), parentID); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	st, _ := h.PoppyStateGet(ctx, parentID)
	if st.OpenDirectID != directID || st.EventSeq != 2 {
		t.Errorf("Wrong parent state. got: %+v", st)
	}
	dst, _ := h.PoppyStateGet(ctx, directID)
	if dst.ParentConversationID != parentID || !dst.IsDirect() {
		t.Errorf("Wrong direct state. got: %+v", dst)
	}

	// a second Direct cannot be opened and nothing of it is written
	err := poppyCreate(t, h, mockCache, other, "d2", open(other), parentID)
	if !errors.Is(err, ErrConditionFailed) {
		t.Fatalf("Wrong match. expect: ErrConditionFailed, got: %v", err)
	}
	if _, err := h.PoppyStateGet(ctx, other); !errors.Is(err, ErrNotFound) {
		t.Errorf("Wrong match. expect: ErrNotFound, got: %v", err)
	}

	// closing the parent closes the open Direct in the same write: the parent gets the state
	// and the direct_closed events (2 and 3 after the earlier ones), the Direct gets its state event.
	closed := true
	none := poppy.HandoffNone
	err = h.PoppyWrite(ctx, &poppy.Write{
		Request: &poppy.Request{OwnerHash: t.Name(), RequestID: "pc", RequestHash: "h", ConversationID: parentID},
		Self: &poppy.StateChange{
			ConversationID: parentID, RequireOpen: true, ExpectOpenDirectID: &directID,
			SetClosed: &closed, SetHandoff: &none, SetOpenDirectID: &nilID, Pending: poppy.PendingReset,
			Events: []*poppy.Event{
				poppy.NewStateEvent(none, poppy.ResponderAgent, true),
				{Type: poppy.EventTypeDirectClosed, ConversationID: directID.String()},
			},
		},
		Child: &poppy.StateChange{
			ConversationID: directID, RequireOpen: true, SetClosed: &closed, SetHandoff: &none, Pending: poppy.PendingReset,
			Events: []*poppy.Event{poppy.NewStateEvent(none, poppy.ResponderAgent, true)},
		},
	})
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	st, _ = h.PoppyStateGet(ctx, parentID)
	if !st.Closed || st.OpenDirectID != uuid.Nil || st.EventSeq != 4 {
		t.Errorf("Wrong parent state. got: %+v", st)
	}
	dst, _ = h.PoppyStateGet(ctx, directID)
	if !dst.Closed || dst.EventSeq != 2 {
		t.Errorf("Wrong direct state. got: %+v", dst)
	}
	events, _ := h.PoppyEventList(ctx, parentID, 0, 10)
	if len(events) != 4 || events[2].Type != poppy.EventTypeState || events[3].Type != poppy.EventTypeDirectClosed {
		t.Errorf("Wrong parent events. got: %d", len(events))
	}
}

func Test_PoppyWrite_Pending(t *testing.T) {
	h, mockCache := poppyTestHandler(t)
	ctx := context.Background()
	id := uuid.FromStringOrNil("aaaaaaaa-0000-0000-0000-000000000007")

	if err := poppyCreate(t, h, mockCache, id, "r0", nil, uuid.Nil); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	write := func(requestID string, op poppy.PendingOp) {
		t.Helper()
		if err := h.PoppyWrite(ctx, &poppy.Write{
			Request: &poppy.Request{OwnerHash: t.Name(), RequestID: requestID, RequestHash: "h", ConversationID: id},
			Self:    &poppy.StateChange{ConversationID: id, RequireOpen: true, Pending: op, Events: []*poppy.Event{poppyMessageEvent(requestID)}},
		}); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
	}

	write("r1", poppy.PendingInc)
	st, _ := h.PoppyStateGet(ctx, id)
	if st.PendingRequests != 2 {
		t.Errorf("Wrong match. expect: 2, got: %d", st.PendingRequests)
	}

	write("r2", poppy.PendingDec)
	write("r3", poppy.PendingDec)
	write("r4", poppy.PendingDec) // never below zero
	st, _ = h.PoppyStateGet(ctx, id)
	if st.PendingRequests != 0 {
		t.Errorf("Wrong match. expect: 0, got: %d", st.PendingRequests)
	}

	// an expired pending counter restarts from one
	write("r5", poppy.PendingInc)
	write("r6", poppy.PendingInc)
	old := time.Now().UTC().Add(-2 * poppy.WorkingTimeout)
	if _, err := dbTest.ExecContext(ctx, "UPDATE conversation_poppy_conversations SET tm_pending = ? WHERE conversation_id = ?", old, id.Bytes()); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	st, _ = h.PoppyStateGet(ctx, id)
	if st.Working(time.Now()) {
		t.Errorf("Wrong match. expect: not working after the safety limit")
	}
	write("r7", poppy.PendingInc)
	st, _ = h.PoppyStateGet(ctx, id)
	if st.PendingRequests != 1 || !st.Working(time.Now()) {
		t.Errorf("Wrong match. expect: pending 1 and working, got: %+v", st)
	}
}

func Test_PoppyWrite_Invalid(t *testing.T) {
	h, _ := poppyTestHandler(t)
	ctx := context.Background()
	id := uuid.FromStringOrNil("aaaaaaaa-0000-0000-0000-000000000008")

	// a state change without an event is rejected and rolled back
	err := h.PoppyWrite(ctx, &poppy.Write{
		Request: &poppy.Request{OwnerHash: t.Name(), RequestID: "x", RequestHash: "h", ConversationID: id},
		Self:    &poppy.StateChange{ConversationID: id},
	})
	if err == nil {
		t.Errorf("Wrong match. expect: error without events")
	}
	if _, err := h.PoppyRequestGet(ctx, t.Name(), "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Wrong match. expect: ErrNotFound, got: %v", err)
	}
}

func Test_PoppyWrite_CloseResetsPending(t *testing.T) {
	h, mockCache := poppyTestHandler(t)
	ctx := context.Background()
	id := uuid.FromStringOrNil("aaaaaaaa-0000-0000-0000-000000000010")

	if err := poppyCreate(t, h, mockCache, id, "req1", nil, uuid.Nil); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	st, _ := h.PoppyStateGet(ctx, id)
	if st.PendingRequests != 1 || !st.Working(time.Now().UTC()) {
		t.Fatalf("Wrong match. expect: a working conversation, got: %+v", st)
	}

	closed := true
	if err := h.PoppyWrite(ctx, &poppy.Write{
		Request: &poppy.Request{OwnerHash: t.Name(), RequestID: "req2", RequestHash: "h", ConversationID: id},
		Self: &poppy.StateChange{
			ConversationID: id, RequireOpen: true, SetClosed: &closed, Pending: poppy.PendingReset,
			Events: []*poppy.Event{poppy.NewStateEvent(poppy.HandoffNone, poppy.ResponderAgent, true)},
		},
	}); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	st, _ = h.PoppyStateGet(ctx, id)
	if !st.Closed || st.PendingRequests != 0 || st.Working(time.Now().UTC()) {
		t.Errorf("Wrong match. expect: closed and not working, got: %+v", st)
	}
}

func Test_PoppyWrite_ExpectResponder(t *testing.T) {
	h, mockCache := poppyTestHandler(t)
	ctx := context.Background()
	id := uuid.FromStringOrNil("aaaaaaaa-0000-0000-0000-000000000011")

	if err := poppyCreate(t, h, mockCache, id, "req1", nil, uuid.Nil); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	write := func(requestID string, expect poppy.Responder) error {
		return h.PoppyWrite(ctx, &poppy.Write{
			Request: &poppy.Request{OwnerHash: t.Name(), RequestID: requestID, RequestHash: "h", ConversationID: id},
			Self: &poppy.StateChange{
				ConversationID: id, RequireOpen: true, ExpectResponder: &expect,
				Events: []*poppy.Event{poppyMessageEvent(requestID)},
			},
		})
	}

	if err := write("req2", poppy.ResponderHuman); !errors.Is(err, ErrConditionFailed) {
		t.Errorf("Wrong match. expect: ErrConditionFailed, got: %v", err)
	}
	if err := write("req3", poppy.ResponderAgent); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

func Test_PoppyWrite_CacheSet(t *testing.T) {
	h, mockCache := poppyTestHandler(t)
	id := uuid.FromStringOrNil("aaaaaaaa-0000-0000-0000-000000000012")

	// the first expectation is the one the new conversation must use: it is registered before poppyCreate
	// registers its catch-all, and gomock finishes with an error if it is not called exactly once.
	mockCache.EXPECT().ConversationSet(gomock.Any(), gomock.Any()).Return(nil).Times(1)

	if err := poppyCreate(t, h, mockCache, id, "req1", nil, uuid.Nil); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
}

func Test_PoppyWrite_HandoffAndOwner(t *testing.T) {
	h, mockCache := poppyTestHandler(t)
	ctx := context.Background()
	id := uuid.FromStringOrNil("aaaaaaaa-0000-0000-0000-0000000000f1")
	agentID := uuid.FromStringOrNil("bbbbbbbb-0000-0000-0000-0000000000f1")
	if err := poppyCreate(t, h, mockCache, id, "hreq", nil, uuid.Nil); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	pending := poppy.HandoffPending
	none := poppy.HandoffNone
	agent := poppy.ResponderAgent
	human := poppy.ResponderHuman

	// request: the time of the request is recorded
	if err := h.PoppyWrite(ctx, &poppy.Write{Self: &poppy.StateChange{
		ConversationID: id, RequireOpen: true, ExpectHandoff: &none, ExpectResponder: &agent,
		SetHandoff: &pending, SetHandoffTime: true,
		Events: []*poppy.Event{poppy.NewStateEvent(pending, agent, false)},
	}}); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	list, err := h.PoppyHandoffExpiredList(ctx, time.Now().UTC().Add(-time.Hour), 10)
	if err != nil || poppyContains(list, id) {
		t.Errorf("Wrong match. a fresh request is not expired. list: %v, err: %v", list, err)
	}
	list, err = h.PoppyHandoffExpiredList(ctx, time.Now().UTC().Add(time.Hour), 10)
	if err != nil || !poppyContains(list, id) {
		t.Errorf("Wrong match. expect: the conversation in the list. list: %v, err: %v", list, err)
	}

	// a cutoff older than the request does not match
	old := time.Now().UTC().Add(-time.Hour)
	err = h.PoppyWrite(ctx, &poppy.Write{Self: &poppy.StateChange{
		ConversationID: id, ExpectHandoffBefore: &old, SetHandoff: &none,
		Events: []*poppy.Event{poppy.NewStateEvent(none, agent, false)},
	}})
	if !errors.Is(err, ErrConditionFailed) {
		t.Errorf("Wrong match. expect: %v, got: %v", ErrConditionFailed, err)
	}

	// a failed state condition leaves the conversation row as it was
	ownerFields := func() map[conversation.Field]any {
		return map[conversation.Field]any{
			conversation.FieldOwnerType: commonidentity.OwnerTypeAgent,
			conversation.FieldOwnerID:   agentID,
		}
	}
	err = h.PoppyWrite(ctx, &poppy.Write{
		Self: &poppy.StateChange{
			ConversationID: id, ExpectResponder: &human, LockOnly: true,
		},
		ConversationUpdate: &poppy.ConversationUpdate{ID: id, Fields: ownerFields()},
	})
	if !errors.Is(err, ErrConditionFailed) {
		t.Errorf("Wrong match. expect: %v, got: %v", ErrConditionFailed, err)
	}
	var ownerType string
	if errScan := dbTest.QueryRow("SELECT COALESCE(owner_type, '') FROM conversation_conversations WHERE id = ?", id.Bytes()).Scan(&ownerType); errScan != nil || ownerType != "" {
		t.Errorf("Wrong match. expect: no owner, got: %q, err: %v", ownerType, errScan)
	}

	// assignment: state and owner are written together and the cache is refreshed
	cached := 0
	h, mockCache = poppyTestHandler(t)
	mockCache.EXPECT().ConversationSet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, cv *conversation.Conversation) error {
		cached++
		if cv.OwnerID != agentID {
			t.Errorf("Wrong match. expect: %s, got: %s", agentID, cv.OwnerID)
		}
		return nil
	}).Times(1)
	if err := h.PoppyWrite(ctx, &poppy.Write{
		Self: &poppy.StateChange{
			ConversationID: id, RequireOpen: true, ExpectHandoff: &pending, ExpectResponder: &agent,
			SetHandoff: &none, SetResponder: &human,
			Events: []*poppy.Event{poppy.NewStateEvent(none, human, false)},
		},
		ConversationUpdate: &poppy.ConversationUpdate{ID: id, Fields: ownerFields()},
	}); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if cached != 1 {
		t.Errorf("Wrong match. expect: the cache refreshed once, got: %d", cached)
	}
	st, err := h.PoppyStateGet(ctx, id)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if st.Handoff != none || st.Responder != human {
		t.Errorf("Wrong state. got: %+v", st)
	}
	seq := st.EventSeq

	// a lock only change writes no event
	if err := h.PoppyWrite(ctx, &poppy.Write{Self: &poppy.StateChange{ConversationID: id, ExpectResponder: &human, LockOnly: true}}); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	st, _ = h.PoppyStateGet(ctx, id)
	if st.EventSeq != seq {
		t.Errorf("Wrong match. expect: %d, got: %d", seq, st.EventSeq)
	}
}

func poppyContains(list []uuid.UUID, id uuid.UUID) bool {
	for _, v := range list {
		if v == id {
			return true
		}
	}
	return false
}

func Test_PoppyHandoffExpiredList(t *testing.T) {
	h, mockCache := poppyTestHandler(t)
	ctx := context.Background()
	older := uuid.FromStringOrNil("aaaaaaaa-0000-0000-0000-0000000000e1")
	newer := uuid.FromStringOrNil("aaaaaaaa-0000-0000-0000-0000000000e2")
	done := uuid.FromStringOrNil("aaaaaaaa-0000-0000-0000-0000000000e3")
	base := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

	// the ended request keeps its time and is the oldest row.
	rows := []struct {
		id      uuid.UUID
		request string
		handoff poppy.Handoff
		at      time.Time
	}{
		{newer, "ereq1", poppy.HandoffPending, base.Add(2 * time.Minute)},
		{older, "ereq2", poppy.HandoffPending, base.Add(time.Minute)},
		{done, "ereq3", poppy.HandoffNone, base},
	}
	for _, r := range rows {
		if err := poppyCreate(t, h, mockCache, r.id, r.request, nil, uuid.Nil); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if _, err := dbTest.Exec("UPDATE conversation_poppy_conversations SET handoff = ?, tm_handoff = ? WHERE conversation_id = ?", string(r.handoff), r.at, r.id.Bytes()); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
	}

	got, err := h.PoppyHandoffExpiredList(ctx, base.Add(time.Hour), 2)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if len(got) != 2 || got[0] != older || got[1] != newer {
		t.Errorf("Wrong match. expect: [%s %s], got: %v", older, newer, got)
	}
}

func Test_PoppyAccountBind_and_HistoryList(t *testing.T) {
	h, mockCache := poppyTestHandler(t)
	ctx := context.Background()
	customerID := uuid.FromStringOrNil("11111111-0000-0000-0000-000000000001")
	poppyID := uuid.FromStringOrNil("22222222-0000-0000-0000-000000000001")
	parentID := uuid.FromStringOrNil("bbbbbbbb-0000-0000-0000-000000000001")
	directID := uuid.FromStringOrNil("bbbbbbbb-0000-0000-0000-000000000002")
	otherID := uuid.FromStringOrNil("bbbbbbbb-0000-0000-0000-000000000003")
	const phone = "+15550000001"

	for i, id := range []uuid.UUID{parentID, directID, otherID} {
		parent := uuid.Nil
		if id == directID {
			parent = parentID
		}
		if err := poppyCreate(t, h, mockCache, id, fmt.Sprintf("bind%d", i), nil, parent); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
	}

	if err := h.PoppyAccountBind(ctx, parentID, poppy.Account{PhoneNumber: phone}, "a b"); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	// a later account does not replace the bound one, also not on a Direct conversation.
	if err := h.PoppyAccountBind(ctx, parentID, poppy.Account{PhoneNumber: "+15550000002"}, "c"); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	for _, id := range []uuid.UUID{parentID, directID} {
		st, err := h.PoppyStateGet(ctx, id)
		if err != nil || st.AccountPhoneNumber != phone || st.AccountScope != "a b" {
			t.Errorf("Wrong state. got: %+v, %v", st, err)
		}
	}

	// the condition of a write follows the account.
	empty := poppy.Account{}
	err := h.PoppyWrite(ctx, &poppy.Write{Self: &poppy.StateChange{ConversationID: parentID, ExpectAccount: &empty, LockOnly: true}})
	if !errors.Is(err, ErrConditionFailed) {
		t.Errorf("Wrong match. expect: condition failed, got: %v", err)
	}

	count := func(customer, config uuid.UUID, number string, exclude uuid.UUID, limit int) int {
		res, err := h.PoppyHistoryList(ctx, customer, config, poppy.Account{PhoneNumber: number}, exclude, limit)
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		return len(res)
	}
	// parent and Direct messages, the unbound conversation is not part of the account.
	if got := count(customerID, poppyID, phone, uuid.Nil, 20); got != 2 {
		t.Errorf("Wrong count. expect: 2, got: %d", got)
	}
	if got := count(customerID, poppyID, phone, directID, 20); got != 1 {
		t.Errorf("Wrong count. expect: 1, got: %d", got)
	}
	if got := count(customerID, poppyID, phone, uuid.Nil, 1); got != 1 {
		t.Errorf("Wrong count. expect: 1, got: %d", got)
	}
	// another configuration, another customer and another account see nothing.
	other := uuid.FromStringOrNil("22222222-0000-0000-0000-000000000009")
	for name, got := range map[string]int{
		"configuration": count(customerID, other, phone, uuid.Nil, 20),
		"customer":      count(other, poppyID, phone, uuid.Nil, 20),
		"account":       count(customerID, poppyID, "+15550000002", uuid.Nil, 20),
		"empty account": count(customerID, poppyID, "", uuid.Nil, 20),
	} {
		if got != 0 {
			t.Errorf("Wrong count of another %s. expect: 0, got: %d", name, got)
		}
	}

	// a deleted conversation is left out.
	if _, err := dbTest.Exec("UPDATE conversation_conversations SET tm_delete = ? WHERE id = ?", time.Now().UTC(), directID.Bytes()); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if got := count(customerID, poppyID, phone, uuid.Nil, 20); got != 1 {
		t.Errorf("Wrong count. expect: 1, got: %d", got)
	}
}

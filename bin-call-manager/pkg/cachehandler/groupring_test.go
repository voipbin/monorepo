package cachehandler

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofrs/uuid"

	"monorepo/bin-call-manager/models/pushring"
)

func newGroupRing(master uuid.UUID) *pushring.GroupRing {
	return &pushring.GroupRing{
		ID:           uuid.Must(uuid.NewV4()),
		CustomerID:   uuid.Must(uuid.NewV4()),
		GroupcallID:  uuid.Must(uuid.NewV4()),
		AgentID:      uuid.Must(uuid.NewV4()),
		MasterCallID: master,
		ExpiresAt:    time.Now().Add(time.Minute),
		Tickets:      map[string]uuid.UUID{"hash-" + uuid.Must(uuid.NewV4()).String(): uuid.Must(uuid.NewV4())},
	}
}

func ticketOf(r *pushring.GroupRing) string {
	for hash := range r.Tickets {
		return hash
	}
	return ""
}

func Test_GroupRing(t *testing.T) {
	ctx := context.Background()
	mr := miniredis.RunT(t)
	h := NewHandler(mr.Addr(), "", 0)
	master := uuid.Must(uuid.NewV4())
	r := newGroupRing(master)

	if _, err := h.GroupRingGet(ctx, r.ID); err != pushring.ErrSessionNotFound {
		t.Errorf("expected not found. err: %v", err)
	}
	if _, err := h.GroupRingGetByGroupcallID(ctx, r.GroupcallID); err != pushring.ErrSessionNotFound {
		t.Errorf("expected not found. err: %v", err)
	}
	if busy, err := h.GroupRingAgentBusy(ctx, r.AgentID); err != nil || busy {
		t.Errorf("expected free. busy: %v, err: %v", busy, err)
	}

	if ok, err := h.GroupRingCreate(ctx, r); err != nil || !ok {
		t.Fatalf("could not create. ok: %v, err: %v", ok, err)
	}
	second := newGroupRing(master)
	second.AgentID = r.AgentID
	if ok, err := h.GroupRingCreate(ctx, second); err != nil || ok {
		t.Errorf("one ring per agent. ok: %v, err: %v", ok, err)
	}
	if busy, err := h.GroupRingAgentBusy(ctx, r.AgentID); err != nil || !busy {
		t.Errorf("expected busy. busy: %v, err: %v", busy, err)
	}
	res, err := h.GroupRingGetByGroupcallID(ctx, r.GroupcallID)
	if err != nil || res.ID != r.ID || res.State != pushring.GroupStateOpen || res.Refused {
		t.Fatalf("wrong ring. res: %+v, err: %v", res, err)
	}
	if ids, errIDs := h.GroupRingIDsByMasterCallID(ctx, master); errIDs != nil || len(ids) != 1 || ids[0] != r.ID {
		t.Errorf("wrong master index. ids: %v, err: %v", ids, errIDs)
	}

	if errMark := h.GroupRingMarkRefused(ctx, r.ID); errMark != nil {
		t.Fatalf("could not mark. err: %v", errMark)
	}

	callID := uuid.Must(uuid.NewV4())
	if _, errClaim := h.GroupRingClaim(ctx, "unknown", callID, time.Now()); errClaim != pushring.ErrTicketNotFound {
		t.Errorf("expected not found. err: %v", errClaim)
	}
	if _, errClaim := h.GroupRingClaim(ctx, ticketOf(r), callID, time.Now().Add(2*time.Minute)); errClaim != pushring.ErrTicketRefused {
		t.Errorf("a claim after the window must be refused. err: %v", errClaim)
	}
	claimed, err := h.GroupRingClaim(ctx, ticketOf(r), callID, time.Now())
	if err != nil || claimed.ClaimCallID != callID || !claimed.Refused {
		t.Fatalf("could not claim. res: %+v, err: %v", claimed, err)
	}
	if _, errClaim := h.GroupRingClaim(ctx, ticketOf(r), uuid.Must(uuid.NewV4()), time.Now()); errClaim != pushring.ErrTicketRefused {
		t.Errorf("a ring takes one claim. err: %v", errClaim)
	}

	// a claimed ring is closed only by the accept or when the claim is stale.
	if closed, errClose := h.GroupRingClose(ctx, r.ID, false); errClose != nil || closed != nil {
		t.Errorf("a claimed ring must stay. res: %v, err: %v", closed, errClose)
	}
	closed, err := h.GroupRingClose(ctx, r.ID, true)
	if err != nil || closed == nil || closed.ClaimCallID != callID {
		t.Fatalf("could not close. res: %v, err: %v", closed, err)
	}
	if again, errClose := h.GroupRingClose(ctx, r.ID, true); errClose != nil || again != nil {
		t.Errorf("a ring closes once. res: %v, err: %v", again, errClose)
	}
	if busy, _ := h.GroupRingAgentBusy(ctx, r.AgentID); busy {
		t.Errorf("the agent must be free")
	}
	if _, errClaim := h.GroupRingClaim(ctx, ticketOf(r), callID, time.Now()); errClaim != pushring.ErrTicketNotFound {
		t.Errorf("the ticket must be gone. err: %v", errClaim)
	}

	// a ticket whose ring expired from the cache is refused.
	third := newGroupRing(uuid.Nil)
	if ok, errCreate := h.GroupRingCreate(ctx, third); errCreate != nil || !ok {
		t.Fatalf("could not create. err: %v", errCreate)
	}
	mr.Del(groupRingKey(third.ID))
	if _, errClaim := h.GroupRingClaim(ctx, ticketOf(third), callID, time.Now()); errClaim != pushring.ErrTicketRefused {
		t.Errorf("expected refused. err: %v", errClaim)
	}

	// data which cannot be read is an error, not an empty ring.
	broken := newGroupRing(uuid.Nil)
	mr.HSet(groupRingKey(broken.ID), "data", "{", "state", "open")
	if _, errGet := h.GroupRingGet(ctx, broken.ID); errGet == nil {
		t.Errorf("expected an error")
	}
	if _, errClose := h.GroupRingClose(ctx, broken.ID, true); errClose == nil {
		t.Errorf("expected an error")
	}
	if errSet := mr.Set(groupRingTicketKey("broken"), "{"); errSet != nil {
		t.Fatalf("could not set. err: %v", errSet)
	}
	if _, errClaim := h.GroupRingClaim(ctx, "broken", callID, time.Now()); errClaim == nil {
		t.Errorf("expected an error")
	}
	// a ring of another type makes every script on it fail.
	if errSet := mr.Set(groupRingKey(broken.ID), "x"); errSet != nil {
		t.Logf("replace the hash. err: %v", errSet)
	}
	if errSet := mr.Set(groupRingTicketKey("wrongtype"), `{"ring_id":"`+broken.ID.String()+`"}`); errSet != nil {
		t.Fatalf("could not set. err: %v", errSet)
	}
	if _, errClaim := h.GroupRingClaim(ctx, "wrongtype", callID, time.Now()); errClaim == nil {
		t.Errorf("expected an error")
	}
	// the agent key of another type cannot be released: the ring is closed and returned with the error.
	half := newGroupRing(uuid.Nil)
	if ok, errCreate := h.GroupRingCreate(ctx, half); errCreate != nil || !ok {
		t.Fatalf("could not create. err: %v", errCreate)
	}
	mr.Del(groupRingAgentKey(half.AgentID))
	mr.HSet(groupRingAgentKey(half.AgentID), "a", "b")
	if res, errClose := h.GroupRingClose(ctx, half.ID, false); errClose == nil || res == nil {
		t.Errorf("expected the ring and an error. res: %v, err: %v", res, errClose)
	}

	mr.Close()
	if _, errGet := h.GroupRingGet(ctx, r.ID); errGet == nil {
		t.Errorf("expected an error")
	}
	if _, errGet := h.GroupRingGetByGroupcallID(ctx, r.GroupcallID); errGet == nil {
		t.Errorf("expected an error")
	}
	if _, errIDs := h.GroupRingIDsByMasterCallID(ctx, master); errIDs == nil {
		t.Errorf("expected an error")
	}
	if _, errBusy := h.GroupRingAgentBusy(ctx, r.AgentID); errBusy == nil {
		t.Errorf("expected an error")
	}
	if _, errCreate := h.GroupRingCreate(ctx, newGroupRing(master)); errCreate == nil {
		t.Errorf("expected an error")
	}
	if _, errClaim := h.GroupRingClaim(ctx, "x", callID, time.Now()); errClaim == nil {
		t.Errorf("expected an error")
	}
	if _, errClose := h.GroupRingClose(ctx, r.ID, true); errClose == nil {
		t.Errorf("expected an error")
	}
}

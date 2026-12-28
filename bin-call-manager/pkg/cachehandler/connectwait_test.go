package cachehandler

import (
	"context"
	"reflect"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/gofrs/uuid"

	"monorepo/bin-call-manager/models/connectwait"
)

func Test_ConnectWait(t *testing.T) {
	ctx := context.Background()
	mr := miniredis.RunT(t)
	h := NewHandler(mr.Addr(), "", 0)

	wait := &connectwait.Wait{
		FlowID:         uuid.Must(uuid.NewV4()),
		MasterCallID:   uuid.Must(uuid.NewV4()),
		MasterActionID: uuid.Must(uuid.NewV4()),
		ConfbridgeID:   uuid.Must(uuid.NewV4()),
		CallIDs:        []uuid.UUID{uuid.Must(uuid.NewV4())},
		GroupcallIDs:   []uuid.UUID{uuid.Must(uuid.NewV4())},
	}

	if res, err := h.ConnectWaitGet(ctx, wait.FlowID); err != nil || res != nil {
		t.Errorf("Wrong match. expect: nil, got: %v, err: %v", res, err)
	}
	if err := h.ConnectWaitSet(ctx, wait); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	res, err := h.ConnectWaitGet(ctx, wait.FlowID)
	if err != nil || !reflect.DeepEqual(res, wait) {
		t.Errorf("Wrong match.\nexpect: %v\ngot: %v, err: %v", wait, res, err)
	}

	mr.Close()
	if _, err := h.ConnectWaitGet(ctx, wait.FlowID); err == nil {
		t.Errorf("Wrong match. expect: error, got: ok")
	}
}

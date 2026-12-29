package transferhandler

import (
	"context"
	stderrors "errors"
	"testing"
	"time"

	cmcall "monorepo/bin-call-manager/models/call"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	cmgroupcall "monorepo/bin-call-manager/models/groupcall"

	commonidentity "monorepo/bin-common-handler/models/identity"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-transfer-manager/models/transfer"
	"monorepo/bin-transfer-manager/pkg/dbhandler"
)

var (
	kpOldGroupcallID = uuid.FromStringOrNil("c0a80002-0001-11ee-9d01-000000000001")
	kpOldTransferID  = uuid.FromStringOrNil("c0a80002-0002-11ee-9d01-000000000002")
	kpMasterID       = uuid.FromStringOrNil("c0a80002-0003-11ee-9d01-000000000003")
	kpOldFlowID      = uuid.FromStringOrNil("c0a80002-0004-11ee-9d01-000000000004")
)

func kpConnect(otherIDs ...uuid.UUID) *cmconfbridge.Confbridge {
	res := epConfbridge(otherIDs...)
	res.Type = cmconfbridge.TypeConnect
	return res
}

func kpCall(id uuid.UUID, status cmcall.Status, created int) *cmcall.Call {
	tm := time.Date(2026, 1, 1, 0, 0, created, 0, time.UTC)
	return &cmcall.Call{
		Identity: commonidentity.Identity{ID: id},
		Status:   status,
		TMCreate: &tm,
	}
}

func Test_transfereeMasterCallID(t *testing.T) {
	original := kpCall(epOtherCallID, cmcall.StatusProgressing, 1)
	added := kpCall(epOtherCallID2, cmcall.StatusProgressing, 2)
	master := kpCall(kpMasterID, cmcall.StatusProgressing, 3)

	tests := []struct {
		name string

		masterCallID uuid.UUID
		confbridge   *cmconfbridge.Confbridge
		calls        []*cmcall.Call
		errCall      uuid.UUID

		expect uuid.UUID
	}{
		{name: "no confbridge", masterCallID: kpMasterID, expect: kpMasterID},
		{name: "conference confbridge", masterCallID: kpMasterID, confbridge: &cmconfbridge.Confbridge{Type: cmconfbridge.TypeConference}, expect: kpMasterID},
		{name: "outbound call takes the other party", confbridge: kpConnect(epOtherCallID), calls: []*cmcall.Call{original}, expect: epOtherCallID},
		{name: "inbound call keeps its master", masterCallID: kpMasterID, confbridge: kpConnect(epOtherCallID, kpMasterID), calls: []*cmcall.Call{original, master}, expect: kpMasterID},
		{name: "the oldest of the others", confbridge: kpConnect(epOtherCallID2, epOtherCallID), calls: []*cmcall.Call{original, added}, expect: epOtherCallID},
		{name: "a master which has left is not taken", masterCallID: kpMasterID, confbridge: kpConnect(epOtherCallID), calls: []*cmcall.Call{original}, expect: epOtherCallID},
		{name: "an ending call is skipped", confbridge: kpConnect(epOtherCallID, epOtherCallID2), calls: []*cmcall.Call{kpCall(epOtherCallID, cmcall.StatusTerminating, 1), added}, expect: epOtherCallID2},
		{name: "nobody else", masterCallID: kpMasterID, confbridge: kpConnect(), expect: kpMasterID},
		{name: "a participant can not be read", masterCallID: kpMasterID, confbridge: kpConnect(epOtherCallID), errCall: epOtherCallID, expect: kpMasterID},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEPEnv(t)
			ctx := context.Background()

			transfererCall := epTransfererCall()
			transfererCall.MasterCallID = tt.masterCallID
			for _, c := range tt.calls {
				e.mockReq.EXPECT().CallV1CallGet(ctx, c.ID).Return(c, nil).MaxTimes(1)
			}
			if tt.errCall != uuid.Nil {
				e.mockReq.EXPECT().CallV1CallGet(ctx, tt.errCall).Return(nil, errEP)
			}

			if res := e.h.transfereeMasterCallID(ctx, tt.confbridge, transfererCall); res != tt.expect {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.expect, res)
			}
		})
	}
}

func Test_BlindTransfer_order(t *testing.T) {
	e := newEPEnv(t)
	ctx := context.Background()

	cb := kpConnect(epOtherCallID)
	e.mockReq.EXPECT().CallV1ConfbridgeGet(ctx, epConfbridgeID).Return(cb, nil)
	e.mockReq.EXPECT().CallV1CallGet(ctx, epOtherCallID).Return(kpCall(epOtherCallID, cmcall.StatusProgressing, 1), nil)
	e.mockDB.EXPECT().TransferGetByTransfererCallID(ctx, epTransfererCallID).Return(nil, dbhandler.ErrNotFound)
	gomock.InOrder(
		e.mockUtl.EXPECT().UUIDCreate().Return(epGroupcallID),
		e.mockUtl.EXPECT().UUIDCreate().Return(epTransferID),
	)
	gomock.InOrder(
		e.mockReq.EXPECT().CallV1ConfbridgeFlagAdd(ctx, epConfbridgeID, cmconfbridge.FlagNoAutoLeave).Return(cb, nil),
		e.mockReq.EXPECT().CallV1CallUpdateTransfer(ctx, epTransfererCallID, cmcall.TransferTypeBlind, epConfbridgeID, epFlowID).Return(&cmcall.Call{}, nil),
		e.mockDB.EXPECT().TransferCreate(ctx, gomock.Cond(func(tr *transfer.Transfer) bool {
			return tr.ID == epTransferID && tr.GroupcallID == epGroupcallID && tr.ConfbridgeID == epConfbridgeID
		})).Return(nil),
		e.mockReq.EXPECT().CallV1CallHangup(ctx, epTransfererCallID).Return(&cmcall.Call{}, nil),
		e.mockReq.EXPECT().CallV1ConfbridgeRing(ctx, epConfbridgeID).Return(nil),
		e.mockReq.EXPECT().CallV1GroupcallCreate(ctx, epGroupcallID, epCustomerID, epFlowID, gomock.Any(), epAddresses(), epOtherCallID, uuid.Nil, cmgroupcall.RingMethodRingAll, cmgroupcall.AnswerMethodHangupOthers, "no", nil, 0).Return(&cmgroupcall.Groupcall{}, nil),
	)

	if _, err := e.h.BlindTransfer(ctx, epTransfererCall(), epFlow(), epAddresses()); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

func Test_BlindTransfer_noParty(t *testing.T) {
	e := newEPEnv(t)
	ctx := context.Background()

	// nothing but the lookup: no flag, no mark, no hangup.
	e.mockReq.EXPECT().CallV1ConfbridgeGet(ctx, epConfbridgeID).Return(kpConnect(), nil)

	_, err := e.h.BlindTransfer(ctx, epTransfererCall(), epFlow(), epAddresses())
	if !stderrors.Is(err, ErrNoParty) {
		t.Errorf("Wrong match. expect: %v, got: %v", ErrNoParty, err)
	}
}

// an old call-manager does not know the mark request. the transfer goes on as before.
func Test_BlindTransfer_markFails(t *testing.T) {
	e := newEPEnv(t)
	ctx := context.Background()

	// the confbridge can not be read either: no refusal, the master of the transferer.
	e.mockReq.EXPECT().CallV1ConfbridgeGet(ctx, epConfbridgeID).Return(nil, errEP)
	e.mockDB.EXPECT().TransferGetByTransfererCallID(ctx, epTransfererCallID).Return(nil, dbhandler.ErrNotFound)
	e.mockReq.EXPECT().CallV1ConfbridgeFlagAdd(ctx, epConfbridgeID, cmconfbridge.FlagNoAutoLeave).Return(&cmconfbridge.Confbridge{}, nil)
	e.mockReq.EXPECT().CallV1CallUpdateTransfer(ctx, epTransfererCallID, cmcall.TransferTypeBlind, epConfbridgeID, epFlowID).Return(nil, errEP)
	e.expectRecord(ctx, nil)
	e.mockReq.EXPECT().CallV1CallHangup(ctx, epTransfererCallID).Return(&cmcall.Call{}, nil)
	e.mockReq.EXPECT().CallV1ConfbridgeRing(ctx, epConfbridgeID).Return(nil)
	e.expectGroupcallCreate(ctx, &cmgroupcall.Groupcall{}, nil)

	if _, err := e.h.BlindTransfer(ctx, epTransfererCall(), epFlow(), epAddresses()); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

func Test_blindRollback(t *testing.T) {
	markedCall := epTransfererCall()
	markedCall.Data = map[cmcall.DataType]string{
		cmcall.DataTypeTransferType:         "attended",
		cmcall.DataTypeTransferConfbridgeID: epConfbridgeID.String(),
		cmcall.DataTypeTransferFlowID:       kpOldFlowID.String(),
	}
	previous := &transfer.Transfer{Identity: commonidentity.Identity{ID: kpOldTransferID}, Type: transfer.TypeAttended}

	tests := []struct {
		name string

		previous   *transfer.Transfer
		hungUp     bool
		confbridge *cmconfbridge.Confbridge

		expectTerminate bool
	}{
		{name: "transferer stays with the other party", previous: previous, confbridge: kpConnect(epOtherCallID)},
		{name: "transferer stays alone", confbridge: kpConnect(), expectTerminate: true},
		{name: "transferer left, one party left", previous: previous, hungUp: true, confbridge: kpConnect(epOtherCallID), expectTerminate: true},
		{name: "transferer left, two parties left", hungUp: true, confbridge: kpConnect(epOtherCallID, epOtherCallID2)},
		{name: "conference confbridge", hungUp: true, confbridge: &cmconfbridge.Confbridge{Type: cmconfbridge.TypeConference}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEPEnv(t)
			ctx := context.Background()

			// the record and the mark are restored only while the transferer stays.
			if !tt.hungUp {
				if tt.previous != nil {
					e.mockDB.EXPECT().TransferUpdate(ctx, tt.previous).Return(nil)
				}
				e.mockReq.EXPECT().CallV1CallUpdateTransfer(ctx, epTransfererCallID, cmcall.TransferTypeAttended, epConfbridgeID, kpOldFlowID).Return(markedCall, nil)
			}
			e.mockReq.EXPECT().CallV1ConfbridgeFlagRemove(ctx, epConfbridgeID, cmconfbridge.FlagNoAutoLeave).Return(&cmconfbridge.Confbridge{}, nil)
			e.mockReq.EXPECT().CallV1ConfbridgeGet(ctx, epConfbridgeID).Return(tt.confbridge, nil)
			if tt.expectTerminate {
				e.mockReq.EXPECT().CallV1ConfbridgeTerminate(ctx, epConfbridgeID).Return(nil, errEP)
			}

			e.h.blindRollback(ctx, markedCall, tt.previous, tt.hungUp)
		})
	}
}

func Test_attendedSupersede(t *testing.T) {
	previous := &transfer.Transfer{
		Identity:         commonidentity.Identity{ID: kpOldTransferID},
		Type:             transfer.TypeAttended,
		TransfererCallID: epTransfererCallID,
		GroupcallID:      kpOldGroupcallID,
		ConfbridgeID:     epConfbridgeID,
	}

	tests := []struct {
		name string

		groupcall    *cmgroupcall.Groupcall
		errGroupcall error
		errUnblock   error

		expectHangup bool
	}{
		{name: "ringing", groupcall: &cmgroupcall.Groupcall{Identity: commonidentity.Identity{ID: kpOldGroupcallID}, Status: cmgroupcall.StatusProgressing}, expectHangup: true},
		{name: "answered", groupcall: &cmgroupcall.Groupcall{Identity: commonidentity.Identity{ID: kpOldGroupcallID}, AnswerCallID: epOtherCallID2}},
		{name: "ended", groupcall: &cmgroupcall.Groupcall{Identity: commonidentity.Identity{ID: kpOldGroupcallID}, Status: cmgroupcall.StatusHangup}},
		{name: "can not be read", errGroupcall: errEP},
		{name: "the unblock fails", groupcall: &cmgroupcall.Groupcall{AnswerCallID: epOtherCallID2}, errUnblock: errEP},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newEPEnv(t)
			ctx := context.Background()

			e.mockReq.EXPECT().CallV1GroupcallGet(ctx, kpOldGroupcallID).Return(tt.groupcall, tt.errGroupcall)
			if tt.expectHangup {
				e.mockReq.EXPECT().CallV1GroupcallHangup(ctx, kpOldGroupcallID).Return(nil, errEP)
			}
			// hold and mute are removed in every case: the transferer who could do it leaves.
			if tt.errUnblock != nil {
				e.mockReq.EXPECT().CallV1ConfbridgeGet(ctx, epConfbridgeID).Return(nil, tt.errUnblock)
			} else {
				e.mockReq.EXPECT().CallV1ConfbridgeGet(ctx, epConfbridgeID).Return(epConfbridge(epOtherCallID), nil)
				e.mockReq.EXPECT().CallV1CallMusicOnHoldOff(ctx, epOtherCallID).Return(nil)
				e.mockReq.EXPECT().CallV1CallMuteOff(ctx, epOtherCallID, cmcall.MuteDirectionIn).Return(nil)
			}

			e.h.attendedSupersede(ctx, previous)
		})
	}
}

// a blind transfer after an attended one ends the earlier consultation.
func Test_BlindTransfer_afterAttended(t *testing.T) {
	e := newEPEnv(t)
	ctx := context.Background()

	previous := &transfer.Transfer{Type: transfer.TypeAttended, TransfererCallID: epTransfererCallID, GroupcallID: kpOldGroupcallID, ConfbridgeID: epConfbridgeID}
	e.mockReq.EXPECT().CallV1ConfbridgeGet(ctx, epConfbridgeID).Return(nil, errEP)
	e.mockDB.EXPECT().TransferGetByTransfererCallID(ctx, epTransfererCallID).Return(previous, nil)
	e.mockReq.EXPECT().CallV1ConfbridgeFlagAdd(ctx, epConfbridgeID, cmconfbridge.FlagNoAutoLeave).Return(&cmconfbridge.Confbridge{}, nil)
	hangup := e.mockReq.EXPECT().CallV1CallHangup(ctx, epTransfererCallID).Return(&cmcall.Call{}, nil)
	e.mockReq.EXPECT().CallV1GroupcallGet(ctx, kpOldGroupcallID).Return(&cmgroupcall.Groupcall{AnswerCallID: epOtherCallID}, nil).After(hangup)
	e.mockReq.EXPECT().CallV1ConfbridgeGet(ctx, epConfbridgeID).Return(epConfbridge(), nil)
	e.mockReq.EXPECT().CallV1CallUpdateTransfer(ctx, epTransfererCallID, cmcall.TransferTypeBlind, epConfbridgeID, epFlowID).Return(&cmcall.Call{}, nil)
	e.expectRecord(ctx, nil)
	e.mockReq.EXPECT().CallV1ConfbridgeRing(ctx, epConfbridgeID).Return(nil)
	e.expectGroupcallCreate(ctx, &cmgroupcall.Groupcall{}, nil)

	if _, err := e.h.BlindTransfer(ctx, epTransfererCall(), epFlow(), epAddresses()); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
}

// an earlier consultation is left as it is when the transferer could not be hung up.
func Test_BlindTransfer_afterAttended_hangupFails(t *testing.T) {
	e := newEPEnv(t)
	ctx := context.Background()

	previous := &transfer.Transfer{Type: transfer.TypeAttended, TransfererCallID: epTransfererCallID, GroupcallID: kpOldGroupcallID, ConfbridgeID: epConfbridgeID}
	e.mockReq.EXPECT().CallV1ConfbridgeGet(ctx, epConfbridgeID).Return(nil, errEP).Times(2)
	e.mockDB.EXPECT().TransferGetByTransfererCallID(ctx, epTransfererCallID).Return(previous, nil)
	e.mockReq.EXPECT().CallV1ConfbridgeFlagAdd(ctx, epConfbridgeID, cmconfbridge.FlagNoAutoLeave).Return(&cmconfbridge.Confbridge{}, nil)
	e.mockReq.EXPECT().CallV1CallUpdateTransfer(ctx, epTransfererCallID, cmcall.TransferTypeBlind, epConfbridgeID, epFlowID).Return(&cmcall.Call{}, nil)
	e.expectRecord(ctx, nil)
	e.mockReq.EXPECT().CallV1CallHangup(ctx, epTransfererCallID).Return(nil, errEP)
	// no request for the earlier consultation: its groupcall, hold and mute stay.
	e.mockDB.EXPECT().TransferUpdate(ctx, previous).Return(nil)
	e.mockReq.EXPECT().CallV1CallUpdateTransfer(ctx, epTransfererCallID, cmcall.TransferTypeNone, uuid.Nil, uuid.Nil).Return(&cmcall.Call{}, nil)
	e.mockReq.EXPECT().CallV1ConfbridgeFlagRemove(ctx, epConfbridgeID, cmconfbridge.FlagNoAutoLeave).Return(&cmconfbridge.Confbridge{}, nil)

	if _, err := e.h.BlindTransfer(ctx, epTransfererCall(), epFlow(), epAddresses()); !stderrors.Is(err, errEP) {
		t.Errorf("Wrong match. expect: wrapped %v, got: %v", errEP, err)
	}
}

// a failed attended transfer gives the earlier one back its record and mark.
func Test_AttendedTransfer_failureRestores(t *testing.T) {
	e := newEPEnv(t)
	ctx := context.Background()

	transfererCall := epTransfererCall()
	transfererCall.Data = map[cmcall.DataType]string{
		cmcall.DataTypeTransferType:         "attended",
		cmcall.DataTypeTransferConfbridgeID: epConfbridgeID.String(),
		cmcall.DataTypeTransferFlowID:       kpOldFlowID.String(),
	}
	previous := &transfer.Transfer{Identity: commonidentity.Identity{ID: kpOldTransferID}, Type: transfer.TypeAttended}

	e.mockDB.EXPECT().TransferGetByTransfererCallID(ctx, epTransfererCallID).Return(previous, nil)
	e.mockReq.EXPECT().CallV1ConfbridgeGet(ctx, epConfbridgeID).Return(epConfbridge(), nil).Times(2)
	e.expectRecord(ctx, nil)
	e.expectGroupcallCreate(ctx, nil, errEP)
	gomock.InOrder(
		e.mockReq.EXPECT().CallV1CallUpdateTransfer(ctx, epTransfererCallID, cmcall.TransferTypeAttended, epConfbridgeID, epFlowID).Return(&cmcall.Call{}, nil),
		e.mockDB.EXPECT().TransferUpdate(ctx, previous).Return(errEP),
		e.mockReq.EXPECT().CallV1CallUpdateTransfer(ctx, epTransfererCallID, cmcall.TransferTypeAttended, epConfbridgeID, kpOldFlowID).Return(&cmcall.Call{}, nil),
	)

	if _, err := e.h.AttendedTransfer(ctx, transfererCall, epFlow(), epAddresses()); !stderrors.Is(err, errEP) {
		t.Errorf("Wrong match. expect: wrapped %v, got: %v", errEP, err)
	}
}

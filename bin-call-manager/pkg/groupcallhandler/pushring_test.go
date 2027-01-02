package groupcallhandler

import (
	"context"
	"testing"

	amagent "monorepo/bin-agent-manager/models/agent"
	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	rmastcontact "monorepo/bin-registrar-manager/models/astcontact"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/groupcall"
	"monorepo/bin-call-manager/models/pushring"
	"monorepo/bin-call-manager/pkg/dbhandler"
	"monorepo/bin-call-manager/pkg/pushringhandler"
)

func newPushHandler(t *testing.T) (*groupcallHandler, *covMocks, *pushringhandler.MockPushRingHandler) {
	h, m := newCovHandler(t)
	push := pushringhandler.NewMockPushRingHandler(gomock.NewController(t))
	h.SetPushRingHandler(push)
	return h, m, push
}

var pushAgentDest = commonaddress.Address{Type: commonaddress.TypeAgent, Target: covAgentID.String()}

func pushGroupcall() *groupcall.Groupcall {
	return &groupcall.Groupcall{
		Identity:     commonidentity.Identity{ID: covID, CustomerID: covCustomer},
		Status:       groupcall.StatusProgressing,
		Source:       &covTel,
		Destinations: []commonaddress.Address{pushAgentDest},
	}
}

func Test_ringPrepare(t *testing.T) {
	ctx := context.Background()
	flowID := uuid.Must(uuid.NewV4())
	cand := &pushring.GroupCandidate{AgentID: covAgentID}

	t.Run("no push handler", func(t *testing.T) {
		h, _ := newCovHandler(t)
		if h.ringPrepare(ctx, covCustomer, flowID, &pushAgentDest, uuid.Nil) != nil || h.ringEnd(ctx, covID) {
			t.Errorf("expected nothing")
		}
		if h.ringHolds(ctx, pushGroupcall()) {
			t.Errorf("expected no hold")
		}
	})

	t.Run("not an agent destination", func(t *testing.T) {
		h, _, _ := newPushHandler(t)
		if h.ringPrepare(ctx, covCustomer, flowID, &covTel, uuid.Nil) != nil {
			t.Errorf("expected nothing")
		}
	})

	t.Run("connect session", func(t *testing.T) {
		h, _, push := newPushHandler(t)
		push.EXPECT().HasSession(ctx, flowID).Return(true)
		if h.ringPrepare(ctx, covCustomer, flowID, &pushAgentDest, uuid.Nil) != nil {
			t.Errorf("expected nothing")
		}
	})

	t.Run("a master has a ring", func(t *testing.T) {
		h, _, push := newPushHandler(t)
		push.EXPECT().HasSession(ctx, flowID).Return(false)
		push.EXPECT().GroupGet(ctx, covMasterGC).Return(&pushring.GroupRing{})
		if h.ringPrepare(ctx, covCustomer, flowID, &pushAgentDest, covMasterGC) != nil {
			t.Errorf("expected nothing")
		}
	})

	t.Run("master can not be read", func(t *testing.T) {
		h, m, push := newPushHandler(t)
		push.EXPECT().HasSession(ctx, flowID).Return(false)
		push.EXPECT().GroupGet(ctx, covMasterGC).Return(nil)
		m.db.EXPECT().GroupcallGet(ctx, covMasterGC).Return(nil, errCov)
		if h.ringPrepare(ctx, covCustomer, flowID, &pushAgentDest, covMasterGC) != nil {
			t.Errorf("expected nothing")
		}
	})

	t.Run("no ring above", func(t *testing.T) {
		h, m, push := newPushHandler(t)
		push.EXPECT().HasSession(ctx, flowID).Return(false)
		push.EXPECT().GroupGet(ctx, covMasterGC).Return(nil)
		m.db.EXPECT().GroupcallGet(ctx, covMasterGC).Return(&groupcall.Groupcall{}, nil)
		push.EXPECT().GroupPrepare(ctx, covCustomer, pushAgentDest).Return(cand)
		if h.ringPrepare(ctx, covCustomer, flowID, &pushAgentDest, covMasterGC) != cand {
			t.Errorf("expected the candidate")
		}
	})
}

func Test_ringStart(t *testing.T) {
	ctx := context.Background()
	cand := &pushring.GroupCandidate{AgentID: covAgentID, Devices: []uuid.UUID{covNewID}}

	t.Run("not started", func(t *testing.T) {
		h, _, push := newPushHandler(t)
		push.EXPECT().GroupStart(ctx, gomock.Any(), cand.Devices, gomock.Any()).Return(false)
		if h.ringStart(ctx, pushGroupcall(), &pushAgentDest, cand, nil) {
			t.Errorf("expected false")
		}
	})

	tests := []struct {
		name   string
		cur    *groupcall.Groupcall
		curErr error
		master *call.Call
		expect bool
	}{
		{name: "running", cur: &groupcall.Groupcall{Status: groupcall.StatusProgressing}, expect: true},
		{name: "unreadable groupcall keeps the ring", curErr: errCov, expect: true},
		{name: "hanging up", cur: &groupcall.Groupcall{Status: groupcall.StatusHangingup}},
		{name: "answered", cur: &groupcall.Groupcall{Status: groupcall.StatusProgressing, AnswerCallID: covNewID}},
		{name: "master call running", cur: &groupcall.Groupcall{Status: groupcall.StatusProgressing, MasterCallID: covMasterCL}, master: &call.Call{Status: call.StatusProgressing}, expect: true},
		{name: "master call ended", cur: &groupcall.Groupcall{Status: groupcall.StatusProgressing, MasterCallID: covMasterCL}, master: &call.Call{Status: call.StatusHangup}},
		{name: "master call unreadable", cur: &groupcall.Groupcall{Status: groupcall.StatusProgressing, MasterCallID: covMasterCL}, expect: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m, push := newPushHandler(t)
			push.EXPECT().GroupStart(ctx, gomock.Any(), cand.Devices, gomock.Any()).Return(true)
			m.db.EXPECT().GroupcallGet(ctx, covID).Return(tt.cur, tt.curErr)
			if tt.cur != nil && tt.cur.MasterCallID != uuid.Nil {
				if tt.master == nil {
					m.req.EXPECT().CallV1CallGet(ctx, covMasterCL).Return(nil, errCov)
				} else {
					m.req.EXPECT().CallV1CallGet(ctx, covMasterCL).Return(tt.master, nil)
				}
			}
			if !tt.expect {
				push.EXPECT().GroupEnd(ctx, covID).Return(true)
			}
			if res := h.ringStart(ctx, pushGroupcall(), &pushAgentDest, cand, nil); res != tt.expect {
				t.Errorf("wrong result: %v", res)
			}
		})
	}
}

func Test_ringHolds(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name   string
		ring   *pushring.GroupRing
		ended  bool
		reread *groupcall.Groupcall // the groupcall as it is read again when no ring holds it
		err    error
		expect bool
	}{
		{name: "none", reread: &groupcall.Groupcall{}},
		{name: "none, a call was added meanwhile", reread: &groupcall.Groupcall{CallCount: 1}, expect: true},
		{name: "none, a groupcall was added meanwhile", reread: &groupcall.Groupcall{GroupcallCount: 1}, expect: true},
		{name: "claimed", ring: &pushring.GroupRing{State: pushring.GroupStateClaimed}, expect: true},
		{name: "open", ring: &pushring.GroupRing{State: pushring.GroupStateOpen}, expect: true},
		{name: "refused", ring: &pushring.GroupRing{State: pushring.GroupStateOpen, Refused: true}, ended: true},
		{name: "refused but claimed meanwhile", ring: &pushring.GroupRing{State: pushring.GroupStateOpen, Refused: true}, expect: true},
		{name: "closed", ring: &pushring.GroupRing{State: pushring.GroupStateClosed}, reread: &groupcall.Groupcall{}},
		{name: "closed by an accept", ring: &pushring.GroupRing{State: pushring.GroupStateClosed}, reread: &groupcall.Groupcall{CallCount: 1}, expect: true},
		{name: "not read again", ring: &pushring.GroupRing{State: pushring.GroupStateClosed}, err: errCov},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m, push := newPushHandler(t)
			push.EXPECT().GroupGet(ctx, covID).Return(tt.ring)
			if tt.reread != nil || tt.err != nil {
				m.db.EXPECT().GroupcallGet(ctx, covID).Return(tt.reread, tt.err)
			}
			if tt.ring != nil && tt.ring.Refused {
				push.EXPECT().GroupEnd(ctx, covID).Return(tt.ended)
			}
			if res := h.ringHolds(ctx, pushGroupcall()); res != tt.expect {
				t.Errorf("wrong result: %v", res)
			}
		})
	}

	t.Run("held groupcall is not ended", func(t *testing.T) {
		h, _, push := newPushHandler(t)
		push.EXPECT().GroupGet(ctx, covID).Return(&pushring.GroupRing{State: pushring.GroupStateOpen})
		res, err := h.hangupCommon(ctx, pushGroupcall())
		if err != nil || res == nil {
			t.Errorf("wrong result: %v", err)
		}
	})
}

func Test_PushRingEnded(t *testing.T) {
	ctx := context.Background()
	ring := &pushring.GroupRing{GroupcallID: covID, ClaimCallID: covNewID}

	t.Run("unreadable", func(t *testing.T) {
		h, m, _ := newPushHandler(t)
		m.db.EXPECT().GroupcallGet(ctx, covID).Return(nil, errCov)
		h.PushRingEnded(ctx, ring, false)
	})

	t.Run("hung up already", func(t *testing.T) {
		h, m, _ := newPushHandler(t)
		m.db.EXPECT().GroupcallGet(ctx, covID).Return(&groupcall.Groupcall{Status: groupcall.StatusHangup}, nil)
		h.PushRingEnded(ctx, ring, false)
	})

	t.Run("legs left", func(t *testing.T) {
		h, m, _ := newPushHandler(t)
		gc := pushGroupcall()
		gc.CallCount = 1
		m.db.EXPECT().GroupcallGet(ctx, covID).Return(gc, nil)
		h.PushRingEnded(ctx, ring, false)
	})

	t.Run("evaluation failure is logged", func(t *testing.T) {
		h, m, push := newPushHandler(t)
		// the second read is the one made when no ring holds the groupcall.
		m.db.EXPECT().GroupcallGet(ctx, covID).Return(pushGroupcall(), nil).Times(2)
		push.EXPECT().GroupGet(ctx, covID).Return(nil)
		h.PushRingEnded(ctx, ring, false)
	})

	for _, failed := range []bool{false, true} {
		t.Run("forced, the leg was never created", func(t *testing.T) {
			h, m, _ := newPushHandler(t)
			gc := pushGroupcall()
			gc.CallIDs = []uuid.UUID{covNewID}
			gc.CallCount = 1
			m.db.EXPECT().GroupcallGet(ctx, covID).Return(gc, nil)
			m.req.EXPECT().CallV1CallGet(ctx, covNewID).Return(nil, requesthandler.ErrNotFound)
			if failed {
				m.db.EXPECT().GroupcallDecreaseCallCount(ctx, covID).Return(errCov)
			} else {
				m.db.EXPECT().GroupcallDecreaseCallCount(ctx, covID).Return(nil)
				m.db.EXPECT().GroupcallGet(ctx, covID).Return(&groupcall.Groupcall{CallCount: 1}, nil)
			}
			h.PushRingEnded(ctx, ring, true)
		})
	}
}

func Test_PushRingAddCall(t *testing.T) {
	ctx := context.Background()
	gc := pushGroupcall()
	gc.AnswerMethod = groupcall.AnswerMethodHangupOthers

	tests := []struct {
		name    string
		results []error
		expect  bool
	}{
		{"added", []error{nil}, true},
		{"changed once", []error{dbhandler.ErrGroupcallNotUpdated, nil}, true},
		{"refused", []error{dbhandler.ErrGroupcallNotUpdated, dbhandler.ErrGroupcallNotUpdated}, false},
		{"database error", []error{errCov}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m, _ := newPushHandler(t)
			m.db.EXPECT().GroupcallGet(ctx, covID).AnyTimes().Return(gc, nil)
			for _, result := range tt.results {
				m.db.EXPECT().GroupcallAddCallID(ctx, covID, []uuid.UUID{covNewID}, 0, true).Return(result)
			}
			_, err := h.PushRingAddCall(ctx, covID, covNewID)
			if (err == nil) != tt.expect {
				t.Errorf("wrong result. err: %v", err)
			}
		})
	}

	t.Run("unreadable", func(t *testing.T) {
		h, m, _ := newPushHandler(t)
		m.db.EXPECT().GroupcallGet(ctx, covID).Return(nil, errCov)
		if _, err := h.PushRingAddCall(ctx, covID, covNewID); err == nil {
			t.Errorf("expected an error")
		}
	})
}

func Test_dialNextDestinationPush(t *testing.T) {
	ctx := context.Background()
	cand := &pushring.GroupCandidate{AgentID: covAgentID, Devices: []uuid.UUID{covNewID}}
	contacts := []rmastcontact.AstContact{{URI: "sip:ext1@203.0.113.1"}}
	ext := commonaddress.Address{Type: commonaddress.TypeExtension, Target: covNewID.String(), TargetName: "1000"}

	linear := func() *groupcall.Groupcall {
		return &groupcall.Groupcall{
			Identity:     commonidentity.Identity{ID: covID, CustomerID: covCustomer},
			Source:       &covTel,
			Destinations: []commonaddress.Address{covTel, ext},
		}
	}

	t.Run("record failure", func(t *testing.T) {
		h, m, _ := newPushHandler(t)
		m.req.EXPECT().RegistrarV1ContactList(ctx, gomock.Any()).Return(contacts, nil)
		m.util.EXPECT().UUIDCreate().Return(covNewID).Times(2)
		m.db.EXPECT().GroupcallSetGroupcallIDsAndGroupcallCountAndDialIndex(ctx, covID, gomock.Any(), 1, 1).Return(errCov)
		if _, err := h.dialNextDestinationPush(ctx, linear(), &ext, cand); err == nil {
			t.Errorf("expected an error")
		}
	})

	tests := []struct {
		name      string
		createErr error
		contacts  []rmastcontact.AstContact
		ringing   bool
	}{
		{name: "intermediate not created", createErr: errCov, contacts: contacts},
		{name: "push only", ringing: true},
		{name: "nothing to dial and no ring"},
		{name: "child created", contacts: contacts, ringing: true},
		{name: "child failed", contacts: contacts},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m, push := newPushHandler(t)
			done := make(chan struct{})
			m.req.EXPECT().RegistrarV1ContactList(ctx, gomock.Any()).Return(tt.contacts, nil)
			m.util.EXPECT().UUIDCreate().Return(covNewID).AnyTimes()
			m.db.EXPECT().GroupcallSetGroupcallIDsAndGroupcallCountAndDialIndex(ctx, covID, gomock.Any(), 1, 1).Return(nil)
			m.db.EXPECT().GroupcallGet(ctx, covID).AnyTimes().Return(linear(), nil)

			m.db.EXPECT().GroupcallCreate(ctx, gomock.Any()).Return(tt.createErr)
			inter := &groupcall.Groupcall{
				Identity:          commonidentity.Identity{ID: covNewID, CustomerID: covCustomer},
				Status:            groupcall.StatusProgressing,
				Source:            &covTel,
				Destinations:      []commonaddress.Address{ext},
				MasterGroupcallID: covID,
			}
			if tt.createErr != nil {
				// the linear groupcall is told, so it goes to its next step.
				m.db.EXPECT().GroupcallDecreaseGroupcallCount(ctx, covID).Return(errCov)
			} else {
				m.db.EXPECT().GroupcallGet(ctx, covNewID).AnyTimes().Return(inter, nil)
				m.notify.EXPECT().PublishWebhookEvent(ctx, gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
				push.EXPECT().GroupStart(ctx, gomock.Any(), cand.Devices, gomock.Any()).Return(tt.ringing)
				if tt.ringing {
					// the check after the registration reads the masters.
					m.req.EXPECT().CallV1CallGet(ctx, gomock.Any()).AnyTimes()
				}
			}
			switch tt.name {
			case "nothing to dial and no ring":
				m.db.EXPECT().GroupcallSetStatus(ctx, covNewID, groupcall.StatusHangup).Return(errCov)
			case "child created":
				m.req.EXPECT().CallV1GroupcallCreate(ctx, covNewID, covCustomer, gomock.Any(), covTel, gomock.Any(), gomock.Any(), covNewID, groupcall.RingMethodRingAll, groupcall.AnswerMethodHangupOthers, gomock.Any(), nil, gomock.Any()).DoAndReturn(
					func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, commonaddress.Address, []commonaddress.Address, uuid.UUID, uuid.UUID, groupcall.RingMethod, groupcall.AnswerMethod, string, map[string]string, int) (*groupcall.Groupcall, error) {
						close(done)
						return &groupcall.Groupcall{}, nil
					})
			case "child failed":
				m.req.EXPECT().CallV1GroupcallCreate(ctx, covNewID, covCustomer, gomock.Any(), covTel, gomock.Any(), gomock.Any(), covNewID, groupcall.RingMethodRingAll, groupcall.AnswerMethodHangupOthers, gomock.Any(), nil, gomock.Any()).Return(nil, errCov)
				m.db.EXPECT().GroupcallDecreaseGroupcallCount(ctx, covNewID).DoAndReturn(func(context.Context, uuid.UUID) error {
					close(done)
					return errors.New("stop")
				})
			}

			if _, err := h.dialNextDestinationPush(ctx, linear(), &ext, cand); err != nil {
				t.Errorf("unexpected error: %v", err)
			}
			if tt.name == "child created" || tt.name == "child failed" {
				<-done
			}
		})
	}

	t.Run("agent which can not be resolved", func(t *testing.T) {
		h, m, _ := newPushHandler(t)
		dest := pushAgentDest
		m.req.EXPECT().AgentV1AgentGet(ctx, covAgentID).Return((*amagent.Agent)(nil), errCov)
		m.util.EXPECT().UUIDCreate().Return(covNewID)
		m.db.EXPECT().GroupcallSetGroupcallIDsAndGroupcallCountAndDialIndex(ctx, covID, gomock.Any(), 1, 1).Return(errCov)
		if _, err := h.dialNextDestinationPush(ctx, linear(), &dest, cand); err == nil {
			t.Errorf("expected an error")
		}
	})

	t.Run("used by the linear dial", func(t *testing.T) {
		h, m, push := newPushHandler(t)
		gc := linear()
		push.EXPECT().HasSession(ctx, gc.FlowID).Return(false)
		push.EXPECT().GroupGet(ctx, covID).Return(nil)
		m.db.EXPECT().GroupcallGet(ctx, covID).Return(gc, nil)
		push.EXPECT().GroupPrepare(ctx, covCustomer, ext).Return(cand)
		m.req.EXPECT().RegistrarV1ContactList(ctx, gomock.Any()).Return(nil, errCov)
		m.util.EXPECT().UUIDCreate().Return(covNewID)
		m.db.EXPECT().GroupcallSetGroupcallIDsAndGroupcallCountAndDialIndex(ctx, covID, gomock.Any(), 1, 1).Return(errCov)
		if _, err := h.dialNextDestinationGroupcall(ctx, gc, &ext); err == nil {
			t.Errorf("expected an error")
		}
	})
}

func Test_Hangingup_ring(t *testing.T) {
	ctx := context.Background()
	h, m, push := newPushHandler(t)

	gc := pushGroupcall()
	gc.Status = groupcall.StatusHangingup
	m.db.EXPECT().GroupcallSetStatus(ctx, covID, groupcall.StatusHangingup).Return(nil)
	m.db.EXPECT().GroupcallGet(ctx, covID).Return(gc, nil)
	push.EXPECT().GroupEnd(ctx, covID).Return(true)
	m.db.EXPECT().GroupcallSetStatus(ctx, covID, groupcall.StatusHangup).Return(errCov)

	if _, err := h.Hangingup(ctx, covID); err == nil {
		t.Errorf("expected the error of the hangup")
	}
}

func Test_startWithDestination_push(t *testing.T) {
	ctx := context.Background()
	cand := &pushring.GroupCandidate{AgentID: covAgentID, Devices: []uuid.UUID{covNewID}}
	ext := commonaddress.Address{Type: commonaddress.TypeExtension, Target: covNewID.String(), TargetName: "1000"}

	tests := []struct {
		name      string
		master    uuid.UUID
		ringing   bool
		expectErr bool
	}{
		{name: "rings by push only", ringing: true},
		{name: "not ringing returns the original error", expectErr: true},
		{name: "not ringing below a master ends without an error", master: covMasterGC},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m, push := newPushHandler(t)
			push.EXPECT().HasSession(ctx, gomock.Any()).Return(false)
			push.EXPECT().GroupGet(ctx, covMasterGC).AnyTimes().Return(nil)
			push.EXPECT().GroupPrepare(ctx, covCustomer, ext).Return(cand)
			m.req.EXPECT().RegistrarV1ContactList(ctx, gomock.Any()).Return(nil, nil)
			m.req.EXPECT().AgentV1AgentGetByCustomerIDAndAddress(ctx, gomock.Any(), covCustomer, gomock.Any()).Return(nil, errCov)

			gc := &groupcall.Groupcall{
				Identity:     commonidentity.Identity{ID: covID, CustomerID: covCustomer},
				Status:       groupcall.StatusProgressing,
				Destinations: []commonaddress.Address{ext},
			}
			m.db.EXPECT().GroupcallCreate(ctx, gomock.Any()).Return(nil)
			m.db.EXPECT().GroupcallGet(ctx, covID).AnyTimes().Return(gc, nil)
			m.db.EXPECT().GroupcallGet(ctx, covMasterGC).AnyTimes().Return(&groupcall.Groupcall{Status: groupcall.StatusProgressing}, nil)
			m.notify.EXPECT().PublishWebhookEvent(ctx, gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
			push.EXPECT().GroupStart(ctx, gomock.Any(), cand.Devices, gomock.Any()).Return(tt.ringing)
			if !tt.ringing {
				m.db.EXPECT().GroupcallSetStatus(ctx, covID, groupcall.StatusHangup).Return(nil)
				push.EXPECT().GroupEnd(ctx, covID).Return(false)
			}

			res, err := h.startWithDestination(ctx, covID, covCustomer, uuid.Nil, &covTel, &ext, uuid.Nil, tt.master, groupcall.RingMethodRingAll, groupcall.AnswerMethodHangupOthers, "", nil, 0)
			if (err != nil) != tt.expectErr {
				t.Errorf("wrong error: %v", err)
			}
			if !tt.expectErr && res == nil {
				t.Errorf("expected a groupcall")
			}
		})
	}
}

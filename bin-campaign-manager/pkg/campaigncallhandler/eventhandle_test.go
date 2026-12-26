package campaigncallhandler

import (
	"context"
	"errors"
	"reflect"
	"testing"

	cmcall "monorepo/bin-call-manager/models/call"
	commonidentity "monorepo/bin-common-handler/models/identity"

	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"

	omoutdialtarget "monorepo/bin-outdial-manager/models/outdialtarget"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-campaign-manager/models/campaigncall"
	"monorepo/bin-campaign-manager/pkg/dbhandler"
)

// Test_activeflowEvents checks the side effects of the two activeflow events: only the caller whose conditional
// update changed the campaigncall touches the outdial target, counts and publishes.
func Test_activeflowEvents(t *testing.T) {
	errDB := errors.New("database error")
	errRead := errors.New("read error")
	errTarget := errors.New("target error")

	cc := &campaigncall.Campaigncall{
		Identity: commonidentity.Identity{
			ID:         uuid.FromStringOrNil("3fe521fa-1c8e-412d-a57f-24f9a7d255be"),
			CustomerID: uuid.FromStringOrNil("3fe521fa-1c8e-412d-a57f-24f9a7d255bf"),
		},
		OutdialTargetID: uuid.FromStringOrNil("3fe521fa-1c8e-412d-a57f-24f9a7d255c0"),
	}

	type mocks struct {
		db     *dbhandler.MockDBHandler
		req    *requesthandler.MockRequestHandler
		notify *notifyhandler.MockNotifyHandler
	}
	// the winner updates the target, marks the campaigncall done and then reads it again.
	sideEffects := func(m mocks, targetErr error, readErr error, mark bool) []any {
		calls := []any{
			m.req.EXPECT().OutdialV1OutdialtargetUpdateStatus(gomock.Any(), cc.OutdialTargetID, omoutdialtarget.StatusDone).
				Return(&omoutdialtarget.OutdialTarget{}, targetErr),
		}
		if mark {
			calls = append(calls, m.db.EXPECT().CampaigncallUpdateStatusDone(gomock.Any(), cc.ID, campaigncall.ResultSuccess).Return(true, nil))
		}
		if readErr != nil {
			return append(calls, m.db.EXPECT().CampaigncallGet(gomock.Any(), cc.ID).Return(nil, readErr))
		}
		return append(calls,
			m.db.EXPECT().CampaigncallGet(gomock.Any(), cc.ID).Return(cc, nil),
			m.notify.EXPECT().PublishWebhookEvent(gomock.Any(), cc.CustomerID, campaigncall.EventTypeCampaigncallUpdated, cc),
		)
	}
	claim := func(m mocks, changed bool, err error) *gomock.Call {
		return m.db.EXPECT().CampaigncallClaimResult(gomock.Any(), cc.ID, campaigncall.ResultSuccess).Return(changed, err)
	}
	// correct expects the correction of a row which is still being finished (done false) or done (done true).
	correct := func(m mocks, done, changed bool, err error) *gomock.Call {
		return m.db.EXPECT().CampaigncallUpdateResultSuccess(gomock.Any(), cc.ID, done).Return(changed, err)
	}
	won := func(targetErr, readErr error) func(m mocks) {
		return func(m mocks) {
			gomock.InOrder(append([]any{claim(m, true, nil)}, sideEffects(m, targetErr, readErr, true)...)...)
		}
	}
	deleted := func(h *campaigncallHandler) error { return h.EventHandleActiveflowDeleted(context.Background(), cc) }
	ended := func(executed bool) func(h *campaigncallHandler) error {
		return func(h *campaigncallHandler) error {
			return h.EventHandleActiveflowEnded(context.Background(), cc, executed)
		}
	}

	tests := []struct {
		name  string
		setup func(m mocks)
		call  func(h *campaigncallHandler) error

		expectErrs []error
	}{
		{name: "deleted finishes an open campaigncall", setup: won(nil, nil), call: deleted},
		{name: "deleted does nothing to a done campaigncall and never corrects", setup: func(m mocks) { claim(m, false, nil) }, call: deleted},
		{name: "ended finishes an open campaigncall", setup: won(nil, nil), call: ended(true)},
		{name: "ended finishes an open campaigncall of a flow which ran no action", setup: won(nil, nil), call: ended(false)},
		{
			name: "ended corrects a recorded failure",
			setup: func(m mocks) {
				gomock.InOrder(append([]any{claim(m, false, nil), correct(m, false, false, nil), correct(m, true, true, nil)}, sideEffects(m, nil, nil, false)...)...)
			},
			call: ended(true),
		},
		{
			name: "ended corrects a failure which is still being finished",
			setup: func(m mocks) {
				gomock.InOrder(
					claim(m, false, nil),
					correct(m, false, true, nil),
					m.req.EXPECT().OutdialV1OutdialtargetUpdateStatus(gomock.Any(), cc.OutdialTargetID, omoutdialtarget.StatusDone).
						Return(&omoutdialtarget.OutdialTarget{}, nil),
				)
			},
			call: ended(true),
		},
		{
			name: "ended for a done campaigncall with nothing to correct",
			setup: func(m mocks) {
				gomock.InOrder(claim(m, false, nil), correct(m, false, false, nil), correct(m, true, false, nil))
			},
			call: ended(true),
		},
		{name: "ended keeps the failure of a flow which never ran", setup: func(m mocks) { claim(m, false, nil) }, call: ended(false)},
		{name: "claim error has no side effect and no correction", setup: func(m mocks) { claim(m, false, errDB) }, call: ended(true), expectErrs: []error{errDB}},
		{
			name:       "correction error has no side effect",
			setup:      func(m mocks) { gomock.InOrder(claim(m, false, nil), correct(m, false, false, errDB)) },
			call:       ended(true),
			expectErrs: []error{errDB},
		},
		{name: "target error still publishes", setup: won(errTarget, nil), call: ended(true), expectErrs: []error{errTarget}},
		{name: "failed read still updates the target and returns both errors", setup: won(errTarget, errRead), call: ended(true), expectErrs: []error{errTarget, errRead}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)

			m := mocks{
				db:     dbhandler.NewMockDBHandler(mc),
				req:    requesthandler.NewMockRequestHandler(mc),
				notify: notifyhandler.NewMockNotifyHandler(mc),
			}
			h := &campaigncallHandler{db: m.db, reqHandler: m.req, notifyHandler: m.notify}
			tt.setup(m)

			err := tt.call(h)
			if len(tt.expectErrs) == 0 && err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
			for _, expected := range tt.expectErrs {
				if !errors.Is(err, expected) {
					t.Errorf("Wrong match. expect: %v, got: %v", expected, err)
				}
			}
		})
	}
}

func Test_EventHandleReferenceCallHungup(t *testing.T) {

	tests := []struct {
		name string

		call         *cmcall.Call
		campaigncall *campaigncall.Campaigncall
		response     *campaigncall.Campaigncall

		expectResult campaigncall.Result
		expectStatus omoutdialtarget.Status
	}{
		{
			"hangup reason normal",

			&cmcall.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("f6b87eb3-f79f-4b3d-a970-7ac4bc39fa31"),
				},
				HangupReason: cmcall.HangupReasonNormal,
			},
			&campaigncall.Campaigncall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("bdbed625-6203-4ab5-9c1f-4854089552e1"),
				},
			},
			&campaigncall.Campaigncall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("bdbed625-6203-4ab5-9c1f-4854089552e1"),
				},
			},

			campaigncall.ResultSuccess,
			omoutdialtarget.StatusDone,
		},
		{
			"hangup reason amd",

			&cmcall.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("f6b87eb3-f79f-4b3d-a970-7ac4bc39fa31"),
				},
				HangupReason: cmcall.HangupReasonAMD,
			},
			&campaigncall.Campaigncall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("bdbed625-6203-4ab5-9c1f-4854089552e1"),
				},
			},
			&campaigncall.Campaigncall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("bdbed625-6203-4ab5-9c1f-4854089552e1"),
				},
			},

			campaigncall.ResultFail,
			omoutdialtarget.StatusIdle,
		},
		{
			"hangup reason busy",

			&cmcall.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("f6b87eb3-f79f-4b3d-a970-7ac4bc39fa31"),
				},
				HangupReason: cmcall.HangupReasonBusy,
			},
			&campaigncall.Campaigncall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("bdbed625-6203-4ab5-9c1f-4854089552e1"),
				},
			},
			&campaigncall.Campaigncall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("bdbed625-6203-4ab5-9c1f-4854089552e1"),
				},
			},

			campaigncall.ResultFail,
			omoutdialtarget.StatusIdle,
		},
		{
			"hangup reason canceled",

			&cmcall.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("f6b87eb3-f79f-4b3d-a970-7ac4bc39fa31"),
				},
				HangupReason: cmcall.HangupReasonCanceled,
			},
			&campaigncall.Campaigncall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("bdbed625-6203-4ab5-9c1f-4854089552e1"),
				},
			},
			&campaigncall.Campaigncall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("bdbed625-6203-4ab5-9c1f-4854089552e1"),
				},
			},

			campaigncall.ResultFail,
			omoutdialtarget.StatusIdle,
		},
		{
			"hangup reason dialout",

			&cmcall.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("f6b87eb3-f79f-4b3d-a970-7ac4bc39fa31"),
				},
				HangupReason: cmcall.HangupReasonDialout,
			},
			&campaigncall.Campaigncall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("bdbed625-6203-4ab5-9c1f-4854089552e1"),
				},
			},
			&campaigncall.Campaigncall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("bdbed625-6203-4ab5-9c1f-4854089552e1"),
				},
			},

			campaigncall.ResultFail,
			omoutdialtarget.StatusIdle,
		},
		{
			"hangup reason failed",

			&cmcall.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("f6b87eb3-f79f-4b3d-a970-7ac4bc39fa31"),
				},
				HangupReason: cmcall.HangupReasonFailed,
			},
			&campaigncall.Campaigncall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("bdbed625-6203-4ab5-9c1f-4854089552e1"),
				},
			},
			&campaigncall.Campaigncall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("bdbed625-6203-4ab5-9c1f-4854089552e1"),
				},
			},

			campaigncall.ResultFail,
			omoutdialtarget.StatusIdle,
		},
		{
			"hangup reason noanswer",

			&cmcall.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("f6b87eb3-f79f-4b3d-a970-7ac4bc39fa31"),
				},
				HangupReason: cmcall.HangupReasonNoanswer,
			},
			&campaigncall.Campaigncall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("bdbed625-6203-4ab5-9c1f-4854089552e1"),
				},
			},
			&campaigncall.Campaigncall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("bdbed625-6203-4ab5-9c1f-4854089552e1"),
				},
			},

			campaigncall.ResultFail,
			omoutdialtarget.StatusIdle,
		},
		{
			"hangup reason timeout",

			&cmcall.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("f6b87eb3-f79f-4b3d-a970-7ac4bc39fa31"),
				},
				HangupReason: cmcall.HangupReasonTimeout,
			},
			&campaigncall.Campaigncall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("bdbed625-6203-4ab5-9c1f-4854089552e1"),
				},
			},
			&campaigncall.Campaigncall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("bdbed625-6203-4ab5-9c1f-4854089552e1"),
				},
			},

			campaigncall.ResultFail,
			omoutdialtarget.StatusIdle,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockDB := dbhandler.NewMockDBHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &campaigncallHandler{
				db:            mockDB,
				notifyHandler: mockNotify,
				reqHandler:    mockReq,
			}

			ctx := context.Background()

			mockDB.EXPECT().CampaigncallClaimResult(ctx, tt.campaigncall.ID, tt.expectResult).Return(true, nil)
			mockDB.EXPECT().CampaigncallUpdateStatusDone(ctx, tt.campaigncall.ID, tt.expectResult).Return(true, nil)
			mockDB.EXPECT().CampaigncallGet(ctx, tt.campaigncall.ID).Return(tt.response, nil).Times(2)
			if tt.expectResult == campaigncall.ResultSuccess {
				// nothing to correct
				mockDB.EXPECT().CampaigncallUpdateResultSuccess(ctx, tt.campaigncall.ID, false).Return(false, nil)
				mockDB.EXPECT().CampaigncallUpdateResultSuccess(ctx, tt.campaigncall.ID, true).Return(false, nil)
			}
			mockReq.EXPECT().OutdialV1OutdialtargetUpdateStatus(ctx, tt.response.OutdialTargetID, tt.expectStatus).Return(&omoutdialtarget.OutdialTarget{}, nil)
			mockNotify.EXPECT().PublishWebhookEvent(ctx, tt.response.CustomerID, campaigncall.EventTypeCampaigncallUpdated, tt.response)

			_, err := h.EventHandleReferenceCallHungup(ctx, tt.call, tt.campaigncall)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_EventHandleReferenceCallHungup_alreadyDone(t *testing.T) {

	campaigncallID := uuid.FromStringOrNil("bdbed625-6203-4ab5-9c1f-4854089552e1")

	tests := []struct {
		name string

		storedStatus campaigncall.Status
		storedResult campaigncall.Result
		hangupReason cmcall.HangupReason

		// when expectDone is true, Done runs with expectResult and the outdial target gets expectTargetStatus.
		expectDone         bool
		expectResult       campaigncall.Result
		expectTargetStatus omoutdialtarget.Status
		expectErr          bool
	}{
		{
			name:               "stored dialing, normal hangup completes the campaigncall",
			storedStatus:       campaigncall.StatusDialing,
			hangupReason:       cmcall.HangupReasonNormal,
			expectDone:         true,
			expectResult:       campaigncall.ResultSuccess,
			expectTargetStatus: omoutdialtarget.StatusDone,
		},
		{
			name:               "stored progressing, normal hangup completes the campaigncall",
			storedStatus:       campaigncall.StatusProgressing,
			hangupReason:       cmcall.HangupReasonNormal,
			expectDone:         true,
			expectResult:       campaigncall.ResultSuccess,
			expectTargetStatus: omoutdialtarget.StatusDone,
		},
		{
			name:               "stored dialing, failed hangup completes the campaigncall",
			storedStatus:       campaigncall.StatusDialing,
			hangupReason:       cmcall.HangupReasonFailed,
			expectDone:         true,
			expectResult:       campaigncall.ResultFail,
			expectTargetStatus: omoutdialtarget.StatusIdle,
		},
		{
			name:         "done with fail, failed hangup is skipped",
			storedStatus: campaigncall.StatusDone,
			storedResult: campaigncall.ResultFail,
			hangupReason: cmcall.HangupReasonFailed,
		},
		{
			name:         "done with fail, busy hangup is skipped",
			storedStatus: campaigncall.StatusDone,
			storedResult: campaigncall.ResultFail,
			hangupReason: cmcall.HangupReasonBusy,
		},
		{
			name:         "done with success, normal hangup is skipped",
			storedStatus: campaigncall.StatusDone,
			storedResult: campaigncall.ResultSuccess,
			hangupReason: cmcall.HangupReasonNormal,
		},
		{
			name:         "done with success, failed hangup is skipped",
			storedStatus: campaigncall.StatusDone,
			storedResult: campaigncall.ResultSuccess,
			hangupReason: cmcall.HangupReasonFailed,
		},
		{
			name:               "done with fail, late normal hangup corrects the result",
			storedStatus:       campaigncall.StatusDone,
			storedResult:       campaigncall.ResultFail,
			hangupReason:       cmcall.HangupReasonNormal,
			expectDone:         true,
			expectResult:       campaigncall.ResultSuccess,
			expectTargetStatus: omoutdialtarget.StatusDone,
		},
		{
			name:         "done without a result, normal hangup is skipped",
			storedStatus: campaigncall.StatusDone,
			hangupReason: cmcall.HangupReasonNormal,
		},
		{
			name:         "done without a result, failed hangup is skipped",
			storedStatus: campaigncall.StatusDone,
			hangupReason: cmcall.HangupReasonFailed,
		},
		{
			name:         "done with success, unknown hangup reason is skipped",
			storedStatus: campaigncall.StatusDone,
			storedResult: campaigncall.ResultSuccess,
			hangupReason: cmcall.HangupReason("unknown"),
		},
		{
			name:               "stored dialing, unknown hangup reason fails the campaigncall",
			storedStatus:       campaigncall.StatusDialing,
			hangupReason:       cmcall.HangupReason("unknown"),
			expectDone:         true,
			expectResult:       campaigncall.ResultFail,
			expectTargetStatus: omoutdialtarget.StatusIdle,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockDB := dbhandler.NewMockDBHandler(mc)
			mockNotify := notifyhandler.NewMockNotifyHandler(mc)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &campaigncallHandler{
				db:            mockDB,
				notifyHandler: mockNotify,
				reqHandler:    mockReq,
			}

			ctx := context.Background()

			stored := &campaigncall.Campaigncall{
				Identity: commonidentity.Identity{
					ID: campaigncallID,
				},
				Status: tt.storedStatus,
				Result: tt.storedResult,
			}
			call := &cmcall.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("f6b87eb3-f79f-4b3d-a970-7ac4bc39fa31"),
				},
				HangupReason: tt.hangupReason,
			}

			// the gomock expectations are strict: a skipped campaigncall must not reach the database, the webhook or the outdial request.
			var expectRes *campaigncall.Campaigncall
			if tt.expectDone {
				expectRes = &campaigncall.Campaigncall{
					Identity: commonidentity.Identity{
						ID: campaigncallID,
					},
					Status: campaigncall.StatusDone,
					Result: tt.expectResult,
				}
				switch tt.storedStatus {
				case campaigncall.StatusDone:
					// a late success: the claim is refused and the done row is corrected
					mockDB.EXPECT().CampaigncallClaimResult(ctx, campaigncallID, tt.expectResult).Return(false, nil)
					mockDB.EXPECT().CampaigncallUpdateResultSuccess(ctx, campaigncallID, false).Return(false, nil)
					mockDB.EXPECT().CampaigncallUpdateResultSuccess(ctx, campaigncallID, true).Return(true, nil)

				default:
					mockDB.EXPECT().CampaigncallClaimResult(ctx, campaigncallID, tt.expectResult).Return(true, nil)
					mockDB.EXPECT().CampaigncallUpdateStatusDone(ctx, campaigncallID, tt.expectResult).Return(true, nil)
					if tt.expectResult == campaigncall.ResultSuccess {
						mockDB.EXPECT().CampaigncallUpdateResultSuccess(ctx, campaigncallID, false).Return(false, nil)
						mockDB.EXPECT().CampaigncallUpdateResultSuccess(ctx, campaigncallID, true).Return(false, nil)
					}
				}
				mockDB.EXPECT().CampaigncallGet(ctx, campaigncallID).Return(expectRes, nil).Times(2)
				mockReq.EXPECT().OutdialV1OutdialtargetUpdateStatus(ctx, expectRes.OutdialTargetID, tt.expectTargetStatus).Return(&omoutdialtarget.OutdialTarget{}, nil)
				mockNotify.EXPECT().PublishWebhookEvent(ctx, expectRes.CustomerID, campaigncall.EventTypeCampaigncallUpdated, expectRes)
			}

			// the stored campaigncall is used by the caller afterwards, so a skip must not change it.
			snapshot := *stored

			res, err := h.EventHandleReferenceCallHungup(ctx, call, stored)
			if tt.expectErr {
				if err == nil || res != nil {
					t.Errorf("Wrong match. expect: error and nil result, got: %v, %v", res, err)
				}
				return
			}
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
				return
			}

			if tt.expectDone {
				if !reflect.DeepEqual(res, expectRes) {
					t.Errorf("Wrong match. expect: %v, got: %v", expectRes, res)
				}
				return
			}

			// a skipped campaigncall returns the stored one, unchanged.
			if res != stored {
				t.Errorf("Wrong match. expect: the stored campaigncall, got: %v", res)
			}
			if !reflect.DeepEqual(*stored, snapshot) {
				t.Errorf("Wrong match. expect: the stored campaigncall is not changed, got: %v, before: %v", *stored, snapshot)
			}
		})
	}
}

package servicehandler

import (
	"context"
	"errors"
	"testing"

	amagent "monorepo/bin-agent-manager/models/agent"
	cmcall "monorepo/bin-call-manager/models/call"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"
	cfconference "monorepo/bin-conference-manager/models/conference"
	cucustomer "monorepo/bin-customer-manager/models/customer"
	fmactiveflow "monorepo/bin-flow-manager/models/activeflow"
	tkchat "monorepo/bin-talk-manager/models/chat"
	tkparticipant "monorepo/bin-talk-manager/models/participant"
	tmspeaking "monorepo/bin-tts-manager/models/speaking"
	tmstreaming "monorepo/bin-tts-manager/models/streaming"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/serviceerrors"
)

var (
	refOwnerCustomerID = uuid.FromStringOrNil("e1e1e1e1-0001-4000-8000-000000000001")
	refOwnerOtherID    = uuid.FromStringOrNil("e1e1e1e1-0001-4000-8000-000000000002")
	refOwnerAgentID    = uuid.FromStringOrNil("e1e1e1e1-0001-4000-8000-000000000003")
	refOwnerResourceID = uuid.FromStringOrNil("e1e1e1e1-0001-4000-8000-000000000004")
	refOwnerFlowID     = uuid.FromStringOrNil("e1e1e1e1-0001-4000-8000-000000000005")
	refOwnerChatID     = uuid.FromStringOrNil("e1e1e1e1-0001-4000-8000-000000000006")
)

func refOwnerAgent(permission amagent.Permission) *auth.AuthIdentity {
	return auth.NewAgentIdentity(&amagent.Agent{
		Identity:   commonidentity.Identity{ID: refOwnerAgentID, CustomerID: refOwnerCustomerID},
		Permission: permission,
	})
}

func refOwnerIdentity(customerID uuid.UUID) commonidentity.Identity {
	return commonidentity.Identity{ID: refOwnerResourceID, CustomerID: customerID}
}

func Test_SpeakingCreate_referenceOwner(t *testing.T) {
	errBoom := errors.New("boom")
	ctx := context.Background()

	expectConfbridge := func(customerID, activeflowID uuid.UUID) func(*requesthandler.MockRequestHandler) {
		return func(req *requesthandler.MockRequestHandler) {
			req.EXPECT().CallV1ConfbridgeGet(ctx, refOwnerResourceID).Return(&cmconfbridge.Confbridge{Identity: refOwnerIdentity(customerID), ActiveflowID: activeflowID}, nil)
		}
	}
	// expectLegacyConfbridge is a confbridge of an old conference: neither a customer, an activeflow nor a reference type.
	expectLegacyConfbridge := func(conferences []cfconference.Conference, err error) func(*requesthandler.MockRequestHandler) {
		return func(req *requesthandler.MockRequestHandler) {
			expectConfbridge(uuid.Nil, uuid.Nil)(req)
			req.EXPECT().ConferenceV1ConferenceList(ctx, "", uint64(1), map[cfconference.Field]any{cfconference.FieldConfbridgeID: refOwnerResourceID}).Return(conferences, err)
		}
	}
	conferences := func(customerID, confbridgeID uuid.UUID) []cfconference.Conference {
		return []cfconference.Conference{{Identity: commonidentity.Identity{CustomerID: customerID}, ConfbridgeID: confbridgeID}}
	}
	expectCall := func(customerID uuid.UUID, err error) func(*requesthandler.MockRequestHandler) {
		return func(req *requesthandler.MockRequestHandler) {
			req.EXPECT().CallV1CallGet(ctx, refOwnerResourceID).Return(&cmcall.Call{Identity: refOwnerIdentity(customerID)}, err)
		}
	}
	expectAIConfbridge := func(customerID uuid.UUID, err error) func(*requesthandler.MockRequestHandler) {
		return func(req *requesthandler.MockRequestHandler) {
			expectConfbridge(cucustomer.IDAIManager, refOwnerFlowID)(req)
			req.EXPECT().FlowV1ActiveflowGet(ctx, refOwnerFlowID).Return(&fmactiveflow.Activeflow{Identity: commonidentity.Identity{CustomerID: customerID}}, err)
		}
	}

	expectAIConfbridgeWithoutActiveflow := func(req *requesthandler.MockRequestHandler) {
		req.EXPECT().CallV1ConfbridgeGet(ctx, refOwnerResourceID).Return(&cmconfbridge.Confbridge{Identity: refOwnerIdentity(cucustomer.IDAIManager), ReferenceType: cmconfbridge.ReferenceTypeAI}, nil)
	}

	tests := []struct {
		name          string
		permission    amagent.Permission
		referenceType tmstreaming.ReferenceType
		lookup        func(*requesthandler.MockRequestHandler)
		expectCreate  bool
		expectErr     error
	}{
		{"own call", amagent.PermissionCustomerAdmin, tmstreaming.ReferenceTypeCall, expectCall(refOwnerCustomerID, nil), true, nil},
		{"own confbridge", amagent.PermissionCustomerManager, tmstreaming.ReferenceTypeConfbridge, expectConfbridge(refOwnerCustomerID, uuid.Nil), true, nil},
		{"own AI confbridge", amagent.PermissionCustomerAdmin, tmstreaming.ReferenceTypeConfbridge, expectAIConfbridge(refOwnerCustomerID, nil), true, nil},
		{"project super admin on any call", amagent.PermissionProjectSuperAdmin, tmstreaming.ReferenceTypeCall, nil, true, nil},
		{"call of another customer", amagent.PermissionCustomerAdmin, tmstreaming.ReferenceTypeCall, expectCall(refOwnerOtherID, nil), false, serviceerrors.ErrPermissionDenied},
		{"confbridge of another customer", amagent.PermissionCustomerAdmin, tmstreaming.ReferenceTypeConfbridge, expectConfbridge(refOwnerOtherID, uuid.Nil), false, serviceerrors.ErrPermissionDenied},
		{"AI confbridge of another customer", amagent.PermissionCustomerAdmin, tmstreaming.ReferenceTypeConfbridge, expectAIConfbridge(refOwnerOtherID, nil), false, serviceerrors.ErrPermissionDenied},
		{"AI confbridge without activeflow", amagent.PermissionCustomerAdmin, tmstreaming.ReferenceTypeConfbridge, expectAIConfbridgeWithoutActiveflow, false, serviceerrors.ErrPermissionDenied},
		{"own confbridge of an old conference", amagent.PermissionCustomerAdmin, tmstreaming.ReferenceTypeConfbridge, expectLegacyConfbridge(conferences(refOwnerCustomerID, refOwnerResourceID), nil), true, nil},
		{"confbridge of an old conference of another customer", amagent.PermissionCustomerAdmin, tmstreaming.ReferenceTypeConfbridge, expectLegacyConfbridge(conferences(refOwnerOtherID, refOwnerResourceID), nil), false, serviceerrors.ErrPermissionDenied},
		{"old confbridge without a conference", amagent.PermissionCustomerAdmin, tmstreaming.ReferenceTypeConfbridge, expectLegacyConfbridge([]cfconference.Conference{}, nil), false, serviceerrors.ErrPermissionDenied},
		{"old confbridge and a conference of another confbridge", amagent.PermissionCustomerAdmin, tmstreaming.ReferenceTypeConfbridge, expectLegacyConfbridge(conferences(refOwnerCustomerID, refOwnerChatID), nil), false, serviceerrors.ErrPermissionDenied},
		{"old confbridge of a conference without a customer", amagent.PermissionCustomerAdmin, tmstreaming.ReferenceTypeConfbridge, expectLegacyConfbridge(conferences(uuid.Nil, refOwnerResourceID), nil), false, serviceerrors.ErrPermissionDenied},
		{"old confbridge conference lookup failure", amagent.PermissionCustomerAdmin, tmstreaming.ReferenceTypeConfbridge, expectLegacyConfbridge(nil, errBoom), false, errBoom},
		{"AI confbridge activeflow lookup failure", amagent.PermissionCustomerAdmin, tmstreaming.ReferenceTypeConfbridge, expectAIConfbridge(refOwnerCustomerID, errBoom), false, errBoom},
		{"call lookup failure", amagent.PermissionCustomerAdmin, tmstreaming.ReferenceTypeCall, expectCall(refOwnerCustomerID, errBoom), false, errBoom},
		{"unsupported reference type", amagent.PermissionCustomerAdmin, tmstreaming.ReferenceTypeNone, nil, false, serviceerrors.ErrInvalidArgument},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &serviceHandler{reqHandler: mockReq}
			if tt.lookup != nil {
				tt.lookup(mockReq)
			}
			if tt.expectCreate {
				mockReq.EXPECT().TTSV1SpeakingCreate(ctx, refOwnerCustomerID, tt.referenceType, refOwnerResourceID, "en-US", "gcp", "voice", tmstreaming.DirectionOutgoing).Return(&tmspeaking.Speaking{}, nil)
			}

			_, err := h.SpeakingCreate(ctx, refOwnerAgent(tt.permission), tt.referenceType, refOwnerResourceID, "en-US", "gcp", "voice", tmstreaming.DirectionOutgoing)
			if !errors.Is(err, tt.expectErr) {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
			}
		})
	}
}

func Test_ServiceAgentTalkChatCreate_ownerCustomer(t *testing.T) {
	errBoom := errors.New("boom")
	ctx := context.Background()

	tests := []struct {
		name         string
		agent        *amagent.Agent
		agentErr     error
		expectCreate bool
		expectErr    error
	}{
		{"agent of the same customer", &amagent.Agent{Identity: refOwnerIdentity(refOwnerCustomerID)}, nil, true, nil},
		{"agent of another customer", &amagent.Agent{Identity: refOwnerIdentity(refOwnerOtherID)}, nil, false, serviceerrors.ErrPermissionDenied},
		{"unknown owner id", nil, requesthandler.ErrNotFound, true, nil},
		{"agent lookup failure", nil, errBoom, false, errBoom},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &serviceHandler{reqHandler: mockReq}

			// the owner type does not limit the check
			participants := []tkparticipant.ParticipantInput{
				{OwnerType: "agent", OwnerID: refOwnerAgentID},
				{OwnerType: "other", OwnerID: refOwnerResourceID},
			}
			mockReq.EXPECT().AgentV1AgentGet(ctx, refOwnerResourceID).Return(tt.agent, tt.agentErr)
			if tt.expectCreate {
				mockReq.EXPECT().TalkV1ChatCreate(ctx, refOwnerCustomerID, tkchat.TypeGroup, "name", "detail", "agent", refOwnerAgentID, participants).Return(&tkchat.Chat{}, nil)
			}

			_, err := h.ServiceAgentTalkChatCreate(ctx, refOwnerAgent(0), tkchat.TypeGroup, "name", "detail", participants)
			if !errors.Is(err, tt.expectErr) {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
			}
		})
	}
}

func Test_ServiceAgentTalkParticipantCreate_ownerCustomer(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name           string
		chatCustomerID uuid.UUID
		member         bool
		agentCustomer  uuid.UUID
		expectLookup   bool
		expectCreate   bool
	}{
		{"agent of the chat's customer", refOwnerCustomerID, true, refOwnerCustomerID, true, true},
		{"agent of another customer", refOwnerCustomerID, true, refOwnerOtherID, true, false},
		{"chat of another customer", refOwnerOtherID, true, refOwnerCustomerID, true, false},
		{"caller without permission", refOwnerCustomerID, false, refOwnerCustomerID, false, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &serviceHandler{reqHandler: mockReq}

			participants := []*tkparticipant.Participant{}
			if tt.member {
				participants = append(participants, &tkparticipant.Participant{Owner: commonidentity.Owner{OwnerType: "agent", OwnerID: refOwnerAgentID}})
			}
			mockReq.EXPECT().TalkV1ChatGet(ctx, refOwnerChatID).Return(&tkchat.Chat{Identity: commonidentity.Identity{ID: refOwnerChatID, CustomerID: tt.chatCustomerID}, Type: tkchat.TypeGroup}, nil)
			mockReq.EXPECT().TalkV1ParticipantList(ctx, refOwnerChatID).Return(participants, nil)
			if tt.expectLookup {
				mockReq.EXPECT().AgentV1AgentGet(ctx, refOwnerResourceID).Return(&amagent.Agent{Identity: refOwnerIdentity(tt.agentCustomer)}, nil)
			}
			if tt.expectCreate {
				mockReq.EXPECT().TalkV1ParticipantCreate(ctx, refOwnerChatID, "agent", refOwnerResourceID).Return(&tkparticipant.Participant{}, nil)
			}

			_, err := h.ServiceAgentTalkParticipantCreate(ctx, refOwnerAgent(0), refOwnerChatID, "agent", refOwnerResourceID)
			if tt.expectCreate && err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
			if !tt.expectCreate && !errors.Is(err, serviceerrors.ErrPermissionDenied) {
				t.Errorf("Wrong match. expect: permission denied, got: %v", err)
			}
		})
	}
}

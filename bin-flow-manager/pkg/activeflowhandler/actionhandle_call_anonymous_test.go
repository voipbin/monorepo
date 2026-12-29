package activeflowhandler

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	cmcall "monorepo/bin-call-manager/models/call"
	cmgroupcall "monorepo/bin-call-manager/models/groupcall"
	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-flow-manager/models/action"
	"monorepo/bin-flow-manager/models/activeflow"
)

func Test_actionHandleCall_anonymous(t *testing.T) {
	customerID := uuid.FromStringOrNil("18770000-0000-4000-8000-0000000000a1")
	flowID := uuid.FromStringOrNil("18770000-0000-4000-8000-0000000000a2")
	referenceID := uuid.FromStringOrNil("18770000-0000-4000-8000-0000000000a3")

	tel := commonaddress.Address{Type: commonaddress.TypeTel, Target: "+821100000001"}
	agent := commonaddress.Address{Type: commonaddress.TypeAgent, Target: "18770000-0000-4000-8000-0000000000a4"}
	extension := commonaddress.Address{Type: commonaddress.TypeExtension, Target: "18770000-0000-4000-8000-0000000000a5"}
	sip := commonaddress.Address{Type: commonaddress.TypeSIP, Target: "user@example.com"}

	privacyCall := &cmcall.Call{
		Direction: cmcall.DirectionIncoming,
		Data:      map[cmcall.DataType]string{cmcall.DataTypeCallerIDPrivacyRequested: "true"},
	}
	plainCall := &cmcall.Call{Direction: cmcall.DirectionIncoming}
	outgoingCall := &cmcall.Call{Direction: cmcall.DirectionOutgoing, Data: privacyCall.Data}

	errTypedNotFound := cerrors.NotFound(commonoutline.ServiceNameCallManager, "CALL_NOT_FOUND", "The call was not found.")
	errLookup := errors.New("rpc timeout")

	tests := []struct {
		name string

		anonymous     string
		chained       bool
		referenceType activeflow.ReferenceType
		destinations  []commonaddress.Address

		lookup    bool
		call      *cmcall.Call
		lookupErr error

		expectMasterCallID uuid.UUID
		expectAnonymous    string
		expectDestinations []commonaddress.Address
		expectErr          bool
	}{
		{name: "privacy call, default option", destinations: []commonaddress.Address{tel}, lookup: true, call: privacyCall,
			expectAnonymous: "yes_tel", expectDestinations: []commonaddress.Address{tel}},
		{name: "privacy call, auto, agent destination", anonymous: "auto", destinations: []commonaddress.Address{agent, extension}, lookup: true, call: privacyCall,
			expectAnonymous: "yes_tel", expectDestinations: []commonaddress.Address{agent, extension}},
		{name: "unknown value is auto", anonymous: "bogus", destinations: []commonaddress.Address{tel}, lookup: true, call: privacyCall,
			expectAnonymous: "yes_tel", expectDestinations: []commonaddress.Address{tel}},
		{name: "plain call", destinations: []commonaddress.Address{tel}, lookup: true, call: plainCall,
			expectAnonymous: "no", expectDestinations: []commonaddress.Address{tel}},
		{name: "outgoing call is not inherited", destinations: []commonaddress.Address{tel}, lookup: true, call: outgoingCall,
			expectAnonymous: "no", expectDestinations: []commonaddress.Address{tel}},
		{name: "yes needs no lookup", anonymous: "yes", destinations: []commonaddress.Address{tel},
			expectAnonymous: "yes", expectDestinations: []commonaddress.Address{tel}},
		{name: "no needs no lookup", anonymous: "no", destinations: []commonaddress.Address{tel},
			expectAnonymous: "no", expectDestinations: []commonaddress.Address{tel}},
		{name: "extension and sip need no lookup", destinations: []commonaddress.Address{extension, sip},
			expectDestinations: []commonaddress.Address{extension, sip}},
		{name: "chained leaves it to call-manager", chained: true, destinations: []commonaddress.Address{tel},
			expectMasterCallID: referenceID, expectDestinations: []commonaddress.Address{tel}},
		{name: "reference is not a call", referenceType: activeflow.ReferenceTypeAI, destinations: []commonaddress.Address{tel},
			expectDestinations: []commonaddress.Address{tel}},
		{name: "call not found, rpc form", destinations: []commonaddress.Address{tel}, lookup: true, lookupErr: requesthandler.ErrNotFound,
			expectAnonymous: "no", expectDestinations: []commonaddress.Address{tel}},
		{name: "call not found, typed form", destinations: []commonaddress.Address{tel}, lookup: true, lookupErr: fmt.Errorf("wrapped: %w", errTypedNotFound),
			expectAnonymous: "no", expectDestinations: []commonaddress.Address{tel}},
		{name: "lookup failure keeps only extension and sip", destinations: []commonaddress.Address{tel, extension, agent, sip}, lookup: true, lookupErr: errLookup,
			expectDestinations: []commonaddress.Address{extension, sip}},
		{name: "lookup failure with nothing left", destinations: []commonaddress.Address{tel, agent}, lookup: true, lookupErr: errLookup,
			expectErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &activeflowHandler{reqHandler: mockReq}
			ctx := context.Background()

			referenceType := tt.referenceType
			if referenceType == "" {
				referenceType = activeflow.ReferenceTypeCall
			}
			af := &activeflow.Activeflow{
				Identity:      commonidentity.Identity{CustomerID: customerID},
				ReferenceType: referenceType,
				ReferenceID:   referenceID,
				CurrentAction: action.Action{
					Type: action.TypeCall,
					Option: action.ConvertOption(action.OptionCall{
						Destinations: tt.destinations,
						FlowID:       flowID,
						Chained:      tt.chained,
						Anonymous:    tt.anonymous,
					}),
				},
			}

			if tt.lookup {
				mockReq.EXPECT().CallV1CallGet(ctx, referenceID).Return(tt.call, tt.lookupErr)
			}
			if !tt.expectErr {
				mockReq.EXPECT().CallV1CallsCreate(ctx, customerID, flowID, tt.expectMasterCallID, gomock.Any(), tt.expectDestinations, false, false, tt.expectAnonymous, nil, nil, 0).
					Return([]*cmcall.Call{}, []*cmgroupcall.Groupcall{}, nil)
			}

			err := h.actionHandleCall(ctx, af)
			if (err != nil) != tt.expectErr {
				t.Errorf("Wrong error. expect error: %v, got: %v", tt.expectErr, err)
			}
			// the lookup error stays opaque.
			if errors.Is(err, errLookup) {
				t.Errorf("The error wraps the upstream error: %v", err)
			}
		})
	}
}

// the option and destinations are returned unchanged when the rule does not apply.
func Test_resolveCallActionAnonymous_unchanged(t *testing.T) {
	h := &activeflowHandler{}
	opt := &action.OptionCall{Anonymous: "", Destinations: []commonaddress.Address{{Type: commonaddress.TypeSIP, Target: "user@example.com"}}}

	anonymous, destinations, err := h.resolveCallActionAnonymous(context.Background(), &activeflow.Activeflow{ReferenceType: activeflow.ReferenceTypeCall}, opt)
	if err != nil {
		t.Fatalf("Wrong error. expect: nil, got: %v", err)
	}
	if anonymous != "" || !reflect.DeepEqual(destinations, opt.Destinations) {
		t.Errorf("Wrong match. got: %q, %v", anonymous, destinations)
	}
}

// a failed lookup with nothing left to call must not leave a temporary flow behind: no flow create is expected.
func Test_actionHandleCall_anonymous_noTemporaryFlowOnFailure(t *testing.T) {
	referenceID := uuid.FromStringOrNil("18770000-0000-4000-8000-0000000000a3")

	mc := gomock.NewController(t)
	mockReq := requesthandler.NewMockRequestHandler(mc)
	h := &activeflowHandler{reqHandler: mockReq}
	ctx := context.Background()

	af := &activeflow.Activeflow{
		ReferenceType: activeflow.ReferenceTypeCall,
		ReferenceID:   referenceID,
		CurrentAction: action.Action{
			Type: action.TypeCall,
			Option: action.ConvertOption(action.OptionCall{
				Destinations: []commonaddress.Address{{Type: commonaddress.TypeTel, Target: "+821100000001"}},
				Actions:      []action.Action{{Type: action.TypeHangup}},
			}),
		},
	}
	mockReq.EXPECT().CallV1CallGet(ctx, referenceID).Return(nil, errors.New("rpc timeout"))

	if err := h.actionHandleCall(ctx, af); err == nil {
		t.Errorf("Wrong match. expect: error, got: nil")
	}
}

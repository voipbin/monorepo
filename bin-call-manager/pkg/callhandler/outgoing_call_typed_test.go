package callhandler

import (
	"context"
	stderrors "errors"
	"fmt"
	"testing"

	bmbilling "monorepo/bin-billing-manager/models/billing"
	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"
	cucustomer "monorepo/bin-customer-manager/models/customer"
	rmroute "monorepo/bin-route-manager/models/route"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/groupcall"
	"monorepo/bin-call-manager/models/outboundconfig"
	"monorepo/bin-call-manager/pkg/groupcallhandler"
	"monorepo/bin-call-manager/pkg/outboundconfighandler"
)

// typedCallTestEnv is the common fixture of the typed error tests of the outgoing call.
type typedCallTestEnv struct {
	mc *gomock.Controller

	mockUtil           *utilhandler.MockUtilHandler
	mockReq            *requesthandler.MockRequestHandler
	mockNotify         *notifyhandler.MockNotifyHandler
	mockOutboundConfig *outboundconfighandler.MockOutboundConfigHandler

	h *callHandler
}

func newTypedCallTestEnv(t *testing.T) *typedCallTestEnv {
	mc := gomock.NewController(t)
	t.Cleanup(mc.Finish)

	e := &typedCallTestEnv{
		mc:                 mc,
		mockUtil:           utilhandler.NewMockUtilHandler(mc),
		mockReq:            requesthandler.NewMockRequestHandler(mc),
		mockNotify:         notifyhandler.NewMockNotifyHandler(mc),
		mockOutboundConfig: outboundconfighandler.NewMockOutboundConfigHandler(mc),
	}
	e.h = &callHandler{
		utilHandler:           e.mockUtil,
		reqHandler:            e.mockReq,
		notifyHandler:         e.mockNotify,
		outboundConfigHandler: e.mockOutboundConfig,
	}

	return e
}

const (
	typedTestCustomerID = "c7d1f1a0-0000-4000-8000-000000000001"
	typedTestCallID     = "c7d1f1a0-0000-4000-8000-000000000002"
	typedTestDestTel    = "+14155550123" // fictional number, the US country code
	typedTestSourceTel  = "+14155550100"
)

func typedTestCustomer(status cucustomer.Status, identity cucustomer.IdentityVerificationStatus) *cucustomer.Customer {
	return &cucustomer.Customer{
		ID:                         uuid.FromStringOrNil(typedTestCustomerID),
		Status:                     status,
		IdentityVerificationStatus: identity,
	}
}

func assertTypedReason(t *testing.T, err error, expectStatus cerrors.Status, expectReason string) {
	t.Helper()

	var ve *cerrors.VoipbinError
	if !stderrors.As(err, &ve) {
		t.Fatalf("Wrong match. expect: typed error %s, got: %v", expectReason, err)
	}
	if ve.Domain != string(commonoutline.ServiceNameCallManager) {
		t.Errorf("Wrong domain. expect: %s, got: %s", commonoutline.ServiceNameCallManager, ve.Domain)
	}
	if ve.Reason != expectReason {
		t.Errorf("Wrong reason. expect: %s, got: %s", expectReason, ve.Reason)
	}
	if ve.Status != expectStatus {
		t.Errorf("Wrong status. expect: %s, got: %s", expectStatus, ve.Status)
	}
}

// Test_CreateCallOutgoing_NoRoute is the RED/GREEN pin of the route 0 case: an empty dialroute list with a nil
// error used to return (nil, nil), which the caller dereferenced.
func Test_CreateCallOutgoing_NoRoute(t *testing.T) {
	tests := []struct {
		name string

		customerID uuid.UUID
		internal   bool
	}{
		{
			name:       "customer with a whitelist that passes",
			customerID: uuid.FromStringOrNil(typedTestCustomerID),
		},
		{
			name:       "internal system customer reaches the dialroute without an outbound config",
			customerID: cucustomer.IDAIManager,
			internal:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTypedCallTestEnv(t)
			ctx := context.Background()

			e.mockUtil.EXPECT().UUIDCreate().Return(uuid.FromStringOrNil(typedTestCallID)).AnyTimes()
			cu := typedTestCustomer(cucustomer.StatusActive, cucustomer.IdentityVerificationStatusVerified)
			cu.ID = tt.customerID
			e.mockReq.EXPECT().CustomerV1CustomerGet(ctx, tt.customerID).Return(cu, nil)
			e.mockReq.EXPECT().BillingV1AccountIsValidBalanceByCustomerID(ctx, tt.customerID, bmbilling.ReferenceTypeCall, "us", 1).Return(true, nil)
			if !tt.internal {
				e.mockOutboundConfig.EXPECT().GetByCustomerID(ctx, tt.customerID).Return(&outboundconfig.OutboundConfig{DestinationWhitelist: []string{"us"}}, nil)
			}
			e.mockReq.EXPECT().RouteV1DialrouteList(ctx, gomock.Any(), gomock.Any()).Return([]rmroute.Route{}, nil)

			res, err := e.h.CreateCallOutgoing(ctx, uuid.Nil, tt.customerID, uuid.Nil, uuid.Nil, uuid.Nil, uuid.Nil,
				commonaddress.Address{Type: commonaddress.TypeTel, Target: typedTestSourceTel},
				commonaddress.Address{Type: commonaddress.TypeTel, Target: typedTestDestTel},
				false, false, "", nil, nil, 0)
			if res != nil {
				t.Errorf("Wrong match. expect: nil call, got: %v", res)
			}
			if err == nil {
				t.Fatalf("Wrong match. expect: error, got: nil (the call manager used to return (nil, nil) here)")
			}
			assertTypedReason(t, err, cerrors.StatusFailedPrecondition, call.ReasonNoRouteAvailable)
		})
	}
}

// Test_CreateCallOutgoing_RouteLookupError keeps the error of the route lookup itself as it was: a plain error.
func Test_CreateCallOutgoing_RouteLookupError(t *testing.T) {
	e := newTypedCallTestEnv(t)
	ctx := context.Background()
	customerID := uuid.FromStringOrNil(typedTestCustomerID)

	e.mockUtil.EXPECT().UUIDCreate().Return(uuid.FromStringOrNil(typedTestCallID)).AnyTimes()
	e.mockReq.EXPECT().CustomerV1CustomerGet(ctx, customerID).Return(typedTestCustomer(cucustomer.StatusActive, cucustomer.IdentityVerificationStatusVerified), nil)
	e.mockReq.EXPECT().BillingV1AccountIsValidBalanceByCustomerID(ctx, customerID, bmbilling.ReferenceTypeCall, "us", 1).Return(true, nil)
	e.mockOutboundConfig.EXPECT().GetByCustomerID(ctx, customerID).Return(&outboundconfig.OutboundConfig{DestinationWhitelist: []string{"us"}}, nil)
	e.mockReq.EXPECT().RouteV1DialrouteList(ctx, gomock.Any(), gomock.Any()).Return(nil, fmt.Errorf("route manager down"))

	res, err := e.h.CreateCallOutgoing(ctx, uuid.Nil, customerID, uuid.Nil, uuid.Nil, uuid.Nil, uuid.Nil,
		commonaddress.Address{Type: commonaddress.TypeTel, Target: typedTestSourceTel},
		commonaddress.Address{Type: commonaddress.TypeTel, Target: typedTestDestTel},
		false, false, "", nil, nil, 0)
	if res != nil || err == nil {
		t.Fatalf("Wrong match. expect: error, got: %v, %v", res, err)
	}
	var ve *cerrors.VoipbinError
	if stderrors.As(err, &ve) {
		t.Errorf("Wrong match. expect: plain error, got typed: %v", err)
	}
}

// Test_CreateCallOutgoing_Refusals checks the reason and the status of each refusal before the dialroute.
func Test_CreateCallOutgoing_Refusals(t *testing.T) {
	type stage int
	const (
		stageCustomer  stage = iota // the refusal comes from the customer checks
		stageBalance                // the refusal comes from the balance check
		stageWhitelist              // the refusal comes from the whitelist
	)

	tests := []struct {
		name string

		customer     *cucustomer.Customer
		stage        stage
		balanceValid bool
		balanceErr   error
		cfg          *outboundconfig.OutboundConfig

		expectStatus cerrors.Status
		expectReason string
	}{
		{
			name:         "identity is not verified",
			customer:     typedTestCustomer(cucustomer.StatusActive, cucustomer.IdentityVerificationStatusNone),
			stage:        stageCustomer,
			expectStatus: cerrors.StatusPermissionDenied,
			expectReason: call.ReasonIdentityVerificationRequired,
		},
		{
			name:         "customer is not active",
			customer:     typedTestCustomer(cucustomer.StatusDeleted, cucustomer.IdentityVerificationStatusVerified),
			stage:        stageCustomer,
			expectStatus: cerrors.StatusPermissionDenied,
			expectReason: call.ReasonCustomerNotActive,
		},
		{
			name:         "balance is not enough",
			customer:     typedTestCustomer(cucustomer.StatusActive, cucustomer.IdentityVerificationStatusVerified),
			stage:        stageBalance,
			balanceValid: false,
			expectStatus: cerrors.StatusPaymentRequired,
			expectReason: call.ReasonInsufficientBalance,
		},
		{
			name:         "balance check failed",
			customer:     typedTestCustomer(cucustomer.StatusActive, cucustomer.IdentityVerificationStatusVerified),
			stage:        stageBalance,
			balanceErr:   fmt.Errorf("billing down"),
			expectStatus: cerrors.StatusUnavailable,
			expectReason: call.ReasonBillingUnavailable,
		},
		{
			name:         "destination country is not whitelisted",
			customer:     typedTestCustomer(cucustomer.StatusActive, cucustomer.IdentityVerificationStatusVerified),
			stage:        stageWhitelist,
			balanceValid: true,
			cfg:          &outboundconfig.OutboundConfig{DestinationWhitelist: []string{"kr"}},
			expectStatus: cerrors.StatusPermissionDenied,
			expectReason: call.ReasonDestinationNotWhitelisted,
		},
		{
			name:         "no outbound config row",
			customer:     typedTestCustomer(cucustomer.StatusActive, cucustomer.IdentityVerificationStatusVerified),
			stage:        stageWhitelist,
			balanceValid: true,
			cfg:          nil,
			expectStatus: cerrors.StatusPermissionDenied,
			expectReason: call.ReasonDestinationNotWhitelisted,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTypedCallTestEnv(t)
			ctx := context.Background()
			customerID := uuid.FromStringOrNil(typedTestCustomerID)

			e.mockUtil.EXPECT().UUIDCreate().Return(uuid.FromStringOrNil(typedTestCallID)).AnyTimes()
			e.mockReq.EXPECT().CustomerV1CustomerGet(ctx, customerID).Return(tt.customer, nil)
			if tt.stage >= stageBalance {
				e.mockReq.EXPECT().BillingV1AccountIsValidBalanceByCustomerID(ctx, customerID, bmbilling.ReferenceTypeCall, "us", 1).Return(tt.balanceValid, tt.balanceErr)
			}
			if tt.stage >= stageWhitelist {
				e.mockOutboundConfig.EXPECT().GetByCustomerID(ctx, customerID).Return(tt.cfg, nil)
				e.mockNotify.EXPECT().PublishEvent(ctx, call.EventTypeCallOutboundWhitelistRejected, gomock.Any())
			}

			res, err := e.h.CreateCallOutgoing(ctx, uuid.Nil, customerID, uuid.Nil, uuid.Nil, uuid.Nil, uuid.Nil,
				commonaddress.Address{Type: commonaddress.TypeTel, Target: typedTestSourceTel},
				commonaddress.Address{Type: commonaddress.TypeTel, Target: typedTestDestTel},
				false, false, "", nil, nil, 0)
			if res != nil {
				t.Errorf("Wrong match. expect: nil call, got: %v", res)
			}
			assertTypedReason(t, err, tt.expectStatus, tt.expectReason)
		})
	}
}

// Test_CreateCallsOutgoing_typedPropagation checks which typed error CreateCallsOutgoing hands to its caller.
func Test_CreateCallsOutgoing_typedPropagation(t *testing.T) {
	extErr := cerrors.FailedPrecondition(commonoutline.ServiceNameCallManager, groupcallhandler.ReasonExtensionNotRegistered, "not registered")

	tests := []struct {
		name string

		telFirst bool

		expectReason string
	}{
		{
			name:         "a tel refusal before an unregistered extension wins",
			telFirst:     true,
			expectReason: call.ReasonIdentityVerificationRequired,
		},
		{
			name:         "an unregistered extension before a tel refusal wins",
			telFirst:     false,
			expectReason: groupcallhandler.ReasonExtensionNotRegistered,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTypedCallTestEnv(t)
			mockGroupcall := groupcallhandler.NewMockGroupcallHandler(e.mc)
			e.h.groupcallHandler = mockGroupcall
			ctx := context.Background()
			customerID := uuid.FromStringOrNil(typedTestCustomerID)

			tel := commonaddress.Address{Type: commonaddress.TypeTel, Target: typedTestDestTel}
			ext := commonaddress.Address{Type: commonaddress.TypeExtension, Target: "test-exten"}
			destinations := []commonaddress.Address{ext, tel}
			if tt.telFirst {
				destinations = []commonaddress.Address{tel, ext}
			}

			e.mockUtil.EXPECT().UUIDCreate().Return(uuid.FromStringOrNil(typedTestCallID)).AnyTimes()
			e.mockReq.EXPECT().CustomerV1CustomerGet(ctx, customerID).Return(typedTestCustomer(cucustomer.StatusActive, cucustomer.IdentityVerificationStatusNone), nil)
			mockGroupcall.EXPECT().IsGroupcallTypeAddress(gomock.Any()).Return(true).AnyTimes()
			mockGroupcall.EXPECT().Start(ctx, uuid.Nil, customerID, uuid.Nil, gomock.Any(), gomock.Any(), uuid.Nil, uuid.Nil, groupcall.RingMethodRingAll, groupcall.AnswerMethodHangupOthers, "", gomock.Any(), 0).Return(nil, extErr)

			_, _, err := e.h.CreateCallsOutgoing(ctx, customerID, uuid.Nil, uuid.Nil,
				commonaddress.Address{Type: commonaddress.TypeTel, Target: typedTestSourceTel},
				destinations, false, false, "", nil, nil, 0)
			var ve *cerrors.VoipbinError
			if !stderrors.As(err, &ve) || ve.Reason != tt.expectReason {
				t.Errorf("Wrong match. expect reason: %s, got: %v", tt.expectReason, err)
			}
		})
	}
}

// Test_checkCustomerBalance separates a missing balance from a failed check, and keeps the old bool contract.
func Test_checkCustomerBalance(t *testing.T) {
	tests := []struct {
		name string

		valid bool
		err   error

		expectValid bool
		expectErr   bool
	}{
		{name: "valid", valid: true, expectValid: true},
		{name: "not enough", valid: false, expectValid: false},
		{name: "check failed", err: fmt.Errorf("billing down"), expectValid: false, expectErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := newTypedCallTestEnv(t)
			ctx := context.Background()
			customerID := uuid.FromStringOrNil(typedTestCustomerID)
			dest := commonaddress.Address{Type: commonaddress.TypeTel, Target: typedTestDestTel}

			e.mockReq.EXPECT().BillingV1AccountIsValidBalanceByCustomerID(ctx, customerID, bmbilling.ReferenceTypeCall, "us", 1).Return(tt.valid, tt.err).Times(2)

			valid, err := e.h.checkCustomerBalance(ctx, uuid.Nil, customerID, call.DirectionOutgoing, commonaddress.Address{}, dest)
			if valid != tt.expectValid || (err != nil) != tt.expectErr {
				t.Errorf("Wrong match. expect: %v %v, got: %v %v", tt.expectValid, tt.expectErr, valid, err)
			}
			if got := e.h.ValidateCustomerBalance(ctx, uuid.Nil, customerID, call.DirectionOutgoing, commonaddress.Address{}, dest); got != tt.expectValid {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectValid, got)
			}
		})
	}
}

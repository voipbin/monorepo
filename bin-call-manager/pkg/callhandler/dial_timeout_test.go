package callhandler

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	cucustomer "monorepo/bin-customer-manager/models/customer"
	fmactiveflow "monorepo/bin-flow-manager/models/activeflow"
	rmroute "monorepo/bin-route-manager/models/route"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/models/groupcall"
)

// Test_getDialTimeoutSeconds: the value given to the ARI dial must never be 0, which would ring without a limit.
func Test_getDialTimeoutSeconds(t *testing.T) {
	tests := []struct {
		name  string
		value map[channel.StasisDataType]string
		want  int
	}{
		{"no stasis data", nil, 60},
		{"absent", map[channel.StasisDataType]string{}, 60},
		{"zero", map[channel.StasisDataType]string{channel.StasisDataTypeDialTimeout: "0"}, 60},
		{"not a number", map[channel.StasisDataType]string{channel.StasisDataTypeDialTimeout: "abc"}, 60},
		{"negative", map[channel.StasisDataType]string{channel.StasisDataTypeDialTimeout: "-5000"}, 60},
		{"below minimum", map[channel.StasisDataType]string{channel.StasisDataTypeDialTimeout: "30"}, 60},
		{"above maximum", map[channel.StasisDataType]string{channel.StasisDataTypeDialTimeout: "120001"}, 60},
		{"minimum", map[channel.StasisDataType]string{channel.StasisDataTypeDialTimeout: "5000"}, 5},
		{"maximum", map[channel.StasisDataType]string{channel.StasisDataTypeDialTimeout: "120000"}, 120},
		{"rounded up", map[channel.StasisDataType]string{channel.StasisDataTypeDialTimeout: "5001"}, 6},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := getDialTimeoutSeconds(&channel.Channel{StasisData: tt.value}); got != tt.want {
				t.Errorf("Wrong match. expect: %d, got: %d", tt.want, got)
			}
		})
	}
}

func Test_CreateCallOutgoing_invalidDialTimeout(t *testing.T) {
	source := commonaddress.Address{Type: commonaddress.TypeTel, Target: "+821100000001"}
	destination := commonaddress.Address{Type: commonaddress.TypeTel, Target: "+821100000002"}

	check := func(t *testing.T, err error) {
		var ve *cerrors.VoipbinError
		if !errors.As(err, &ve) || ve.Reason != call.ReasonInvalidDialTimeout || ve.Status != cerrors.StatusInvalidArgument {
			t.Errorf("Wrong error: %v", err)
		}
	}

	for _, v := range []int{-1, 30, 4999, 120001} {
		t.Run(fmt.Sprintf("%d", v), func(t *testing.T) {
			// no mock expectation: nothing must be created.
			h, _ := newCov2bHandler(t)
			ctx := context.Background()

			_, err := h.CreateCallOutgoing(ctx, uuid.Nil, uuid.Nil, uuid.Nil, uuid.Nil, uuid.Nil, uuid.Nil, source, destination, false, false, "", nil, nil, v)
			check(t, err)

			_, _, err = h.CreateCallsOutgoing(ctx, uuid.Nil, uuid.Nil, uuid.Nil, source, []commonaddress.Address{destination}, false, false, "", nil, nil, v)
			check(t, err)
		})
	}
}

// Test_CreateCallsOutgoing_dialTimeout: both the groupcall and the call destinations get the override.
func Test_CreateCallsOutgoing_dialTimeout(t *testing.T) {
	h, m := newCov2bHandler(t)
	ctx := context.Background()

	customerID := uuid.FromStringOrNil(cov2bCustomerID)
	source := commonaddress.Address{Type: commonaddress.TypeSIP, Target: "alice@example.com"}
	destinations := []commonaddress.Address{
		{Type: commonaddress.TypeExtension, Target: "ext"},
		{Type: commonaddress.TypeSIP, Target: "bob@example.com"},
	}

	m.groupcall.EXPECT().IsGroupcallTypeAddress(gomock.Any()).DoAndReturn(func(a *commonaddress.Address) bool {
		return a.Type == commonaddress.TypeExtension
	}).AnyTimes()
	m.groupcall.EXPECT().Start(ctx, uuid.Nil, customerID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), uuid.Nil, gomock.Any(), gomock.Any(), "", gomock.Any(), 30500).Return(&groupcall.Groupcall{}, nil)

	m.util.EXPECT().UUIDCreate().Return(uuid.FromStringOrNil(cov2bCallID)).AnyTimes()
	m.req.EXPECT().FlowV1ActiveflowCreate(ctx, gomock.Any(), customerID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(&fmactiveflow.Activeflow{}, nil)
	m.req.EXPECT().CustomerV1CustomerGet(ctx, customerID).Return(&cucustomer.Customer{
		ID:                         customerID,
		Status:                     cucustomer.StatusActive,
		IdentityVerificationStatus: cucustomer.IdentityVerificationStatusVerified,
	}, nil)
	m.req.EXPECT().BillingV1AccountIsValidBalanceByCustomerID(ctx, customerID, gomock.Any(), gomock.Any(), 1).Return(true, nil)
	m.outbound.EXPECT().GetByCustomerID(ctx, customerID).Return(nil, nil)
	m.req.EXPECT().AgentV1AgentGetByCustomerIDAndAddress(ctx, gomock.Any(), customerID, gomock.Any()).Return(nil, fmt.Errorf("no agent"))

	// stop right after the stored data is checked.
	m.db.EXPECT().CallCreate(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, c *call.Call) error {
		if c.Data[call.DataTypeDialTimeout] != "30500" {
			t.Errorf("Wrong stored dial timeout. data: %v", c.Data)
		}
		return fmt.Errorf("stop here")
	})

	if _, _, err := h.CreateCallsOutgoing(ctx, customerID, uuid.Nil, uuid.Nil, source, destinations, false, false, "", nil, nil, 30500); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
}

// Test_createFailoverChannel_dialTimeout: the next route dials with the same override.
func Test_createFailoverChannel_dialTimeout(t *testing.T) {
	h, m := newCov2bHandler(t)
	ctx := context.Background()

	callID := uuid.FromStringOrNil(cov2bCallID)
	route1 := uuid.FromStringOrNil("9a1b2c3d-0000-4000-8000-00000000c2be")
	route2 := uuid.FromStringOrNil("9a1b2c3d-0000-4000-8000-00000000c2bf")
	c := &call.Call{
		Identity:    commonidentity.Identity{ID: callID},
		ChannelID:   cov2bChannelID,
		Source:      commonaddress.Address{Type: commonaddress.TypeSIP, Target: "alice@example.com"},
		Destination: commonaddress.Address{Type: commonaddress.TypeSIP, Target: "bob@example.com"},
		DialrouteID: route1,
		Dialroutes:  []rmroute.Route{{ID: route1}, {ID: route2}},
		Data:        map[call.DataType]string{call.DataTypeDialTimeout: "30500"},
	}

	m.util.EXPECT().UUIDCreate().Return(uuid.FromStringOrNil(cov2bChannelID))
	m.db.EXPECT().CallSetForRouteFailover(ctx, callID, cov2bChannelID, route2).Return(nil)
	m.db.EXPECT().CallGet(ctx, callID).Return(c, nil)
	m.notify.EXPECT().PublishWebhookEvent(ctx, c.CustomerID, call.EventTypeCallUpdated, c)
	m.channel.EXPECT().StartChannel(ctx, gomock.Any(), cov2bChannelID, gomock.Any(), gomock.Any(), "", "", "", gomock.Any()).DoAndReturn(
		func(_ context.Context, _, _, appArgs, _, _, _, _ string, _ map[string]string) (*channel.Channel, error) {
			if !strings.HasSuffix(appArgs, ",dial_timeout=30500") {
				t.Errorf("Wrong app args. got: %s", appArgs)
			}
			return &channel.Channel{}, nil
		})

	if _, err := h.createFailoverChannel(ctx, c); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
}

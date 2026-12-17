package messagehandler

import (
	"context"
	"reflect"
	"testing"

	cmoutboundconfig "monorepo/bin-call-manager/models/outboundconfig"
	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	cucustomer "monorepo/bin-customer-manager/models/customer"
	nmnumber "monorepo/bin-number-manager/models/number"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"
)

const (
	destKR = "+821012345678"
	destGB = "+442071838750"
	destUS = "+14155552671"
)

func Test_getCountry(t *testing.T) {
	tests := []struct {
		name   string
		number string
		expect string
	}{
		{"korea", destKR, "kr"},
		{"united kingdom", destGB, "gb"},
		{"north america", destUS, "us"},
		{"unassigned country code", "+999123456789", ""},
		{"leading zero", "+0123456789", ""},
		{"only the plus and a one", "+1", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := getCountry(tt.number); got != tt.expect {
				t.Errorf("Wrong match. expect: %q, got: %q", tt.expect, got)
			}
		})
	}
}

func Test_prepareDestinations(t *testing.T) {
	tests := []struct {
		name string

		destinations []commonaddress.Address

		expectRes    []commonaddress.Address
		expectReason string
		expectMetric string
	}{
		{
			name: "empty type is read as tel and the target is normalized",
			destinations: []commonaddress.Address{
				{Target: " +82 10-1234-5678 ", TargetName: "a"},
				{Type: commonaddress.TypeTel, Target: destGB},
			},
			expectRes: []commonaddress.Address{
				{Type: commonaddress.TypeTel, Target: destKR, TargetName: "a"},
				{Type: commonaddress.TypeTel, Target: destGB},
			},
		},
		{
			name:         "sip type is refused",
			destinations: []commonaddress.Address{{Type: commonaddress.TypeSIP, Target: "bob@example.invalid"}},
			expectReason: "DESTINATION_TYPE_INVALID",
			expectMetric: "invalid_type",
		},
		{
			name:         "extension type is refused",
			destinations: []commonaddress.Address{{Type: commonaddress.TypeExtension, Target: destKR}},
			expectReason: "DESTINATION_TYPE_INVALID",
			expectMetric: "invalid_type",
		},
		{
			name:         "one bad type among good ones refuses the request",
			destinations: []commonaddress.Address{{Type: commonaddress.TypeTel, Target: destKR}, {Type: commonaddress.TypeEmail, Target: "a@example.invalid"}},
			expectReason: "DESTINATION_TYPE_INVALID",
			expectMetric: "invalid_type",
		},
		{
			name:         "letters are not turned into a number",
			destinations: []commonaddress.Address{{Type: commonaddress.TypeTel, Target: "+Acme1234567"}},
			expectReason: "DESTINATION_INVALID",
			expectMetric: "invalid_format",
		},
		{
			name:         "no plus",
			destinations: []commonaddress.Address{{Type: commonaddress.TypeTel, Target: "821012345678"}},
			expectReason: "DESTINATION_INVALID",
			expectMetric: "invalid_format",
		},
		{
			name:         "too short for E.164",
			destinations: []commonaddress.Address{{Type: commonaddress.TypeTel, Target: "+12345"}},
			expectReason: "DESTINATION_INVALID",
			expectMetric: "invalid_format",
		},
		{
			name:         "blank target",
			destinations: []commonaddress.Address{{Type: commonaddress.TypeTel, Target: "  "}},
			expectReason: "DESTINATION_INVALID",
			expectMetric: "invalid_format",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := append([]commonaddress.Address(nil), tt.destinations...)
			metricBefore := 0.0
			if tt.expectMetric != "" {
				metricBefore = promValue(t, "message_manager_destination_rejected_total", map[string]string{"reason": tt.expectMetric})
			}

			res, err := prepareDestinations(testCustomerID, tt.destinations)

			if !reflect.DeepEqual(tt.destinations, before) {
				t.Errorf("The caller's addresses were changed.\nbefore: %v\nafter: %v", before, tt.destinations)
			}

			if tt.expectReason != "" {
				if res != nil {
					t.Errorf("Wrong match. expect: nil, got: %v", res)
				}
				assertVoipbinError(t, err, cerrors.StatusInvalidArgument, tt.expectReason)

				if got := promValue(t, "message_manager_destination_rejected_total", map[string]string{"reason": tt.expectMetric}); got != metricBefore+1 {
					t.Errorf("Wrong metric. reason: %s, expect: %v, got: %v", tt.expectMetric, metricBefore+1, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_checkDestinations(t *testing.T) {
	cfg := func(countries ...string) []cmoutboundconfig.OutboundConfig {
		return []cmoutboundconfig.OutboundConfig{{DestinationWhitelist: countries}}
	}
	tel := func(targets ...string) []commonaddress.Address {
		res := []commonaddress.Address{}
		for _, target := range targets {
			res = append(res, commonaddress.Address{Type: commonaddress.TypeTel, Target: target})
		}
		return res
	}

	tests := []struct {
		name string

		customerID   uuid.UUID
		cfgs         []cmoutboundconfig.OutboundConfig
		destinations []commonaddress.Address

		expectMetric string // empty: the request is allowed
	}{
		{"country in the whitelist", testCustomerID, cfg("kr"), tel(destKR), ""},
		{"every destination in the whitelist", testCustomerID, cfg("kr", "gb"), tel(destKR, destGB), ""},
		{"country not in the whitelist", testCustomerID, cfg("gb"), tel(destKR), "mismatch"},
		{"one of many refused (the last)", testCustomerID, cfg("kr"), tel(destKR, destKR, destGB), "mismatch"},
		{"one of many refused (the first)", testCustomerID, cfg("kr"), tel(destGB, destKR), "mismatch"},
		{"empty whitelist", testCustomerID, cfg(), tel(destKR), "empty"},
		{"nil whitelist", testCustomerID, []cmoutboundconfig.OutboundConfig{{}}, tel(destKR), "empty"},
		{"no config row", testCustomerID, []cmoutboundconfig.OutboundConfig{}, tel(destKR), "no_config"},
		{"nil config rows", testCustomerID, nil, tel(destKR), "no_config"},
		{"country not determined", testCustomerID, cfg("kr", "gb"), tel("+999123456789"), "undetermined"},
		{"not determined is refused before the config is read", testCustomerID, nil, tel("+999123456789"), "undetermined"},
		{"internal customer needs no config", cucustomer.IDSystem, nil, tel(destKR), ""},
		{"internal customer needs no country", cucustomer.IDCallManager, cfg(), tel("+999123456789"), ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newSendFixture(t)

			before := map[string]float64{}
			for _, r := range []string{"mismatch", "empty", "no_config", "undetermined"} {
				before[r] = promValue(t, "message_manager_destination_rejected_total", map[string]string{"reason": r})
			}

			err := f.handler.checkDestinations(tt.customerID, tt.cfgs, tt.destinations)

			if tt.expectMetric == "" {
				if err != nil {
					t.Errorf("Wrong match. expect: ok, got: %v", err)
				}
			} else {
				assertVoipbinError(t, err, cerrors.StatusPermissionDenied, "DESTINATION_NOT_WHITELISTED")
			}

			// one refused request counts one reason, and an allowed request counts nothing.
			for r, v := range before {
				expect := v
				if r == tt.expectMetric {
					expect++
				}
				if got := promValue(t, "message_manager_destination_rejected_total", map[string]string{"reason": r}); got != expect {
					t.Errorf("Wrong metric. reason: %s, expect: %v, got: %v", r, expect, got)
				}
			}
		})
	}
}

func Test_loadOutboundConfigs(t *testing.T) {
	t.Run("not needed reads nothing", func(t *testing.T) {
		f := newSendFixture(t)
		res, err := f.handler.loadOutboundConfigs(context.Background(), testCustomerID, false)
		if res != nil || err != nil {
			t.Errorf("Wrong match. expect: nil, nil, got: %v, %v", res, err)
		}
	})

	t.Run("read once", func(t *testing.T) {
		f := newSendFixture(t)
		rows := []cmoutboundconfig.OutboundConfig{{DestinationWhitelist: []string{"kr"}}}
		f.expectOutboundConfig(rows, nil)

		res, err := f.handler.loadOutboundConfigs(context.Background(), testCustomerID, true)
		if err != nil || !reflect.DeepEqual(res, rows) {
			t.Errorf("Wrong match. expect: %v, nil, got: %v, %v", rows, res, err)
		}
	})

	t.Run("failure is a typed internal error", func(t *testing.T) {
		f := newSendFixture(t)
		f.expectOutboundConfig(nil, errTestRPC)

		res, err := f.handler.loadOutboundConfigs(context.Background(), testCustomerID, true)
		if res != nil {
			t.Errorf("Wrong match. expect: nil, got: %v", res)
		}
		assertVoipbinError(t, err, cerrors.StatusInternal, "DESTINATION_LOOKUP_FAILED")
	})
}

func Test_needsOutboundConfigs(t *testing.T) {
	src := &commonaddress.Address{Type: commonaddress.TypeTel, Target: destKR}

	tests := []struct {
		name       string
		customerID uuid.UUID
		source     *commonaddress.Address
		expect     bool
	}{
		{"customer with a source", testCustomerID, src, true},
		{"customer without a source", testCustomerID, nil, true},
		{"internal customer with a source", cucustomer.IDSystem, src, false},
		{"internal customer without a source", cucustomer.IDSystem, nil, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := needsOutboundConfigs(tt.customerID, tt.source); got != tt.expect {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, got)
			}
		})
	}
}

// Test_Send_destinationCheck checks the whole of Send: a refused destination ends the request before the source lookup,
// the balance check and the create (the mocks fail the test on any other call), and the config is read once.
func Test_Send_destinationCheck(t *testing.T) {
	source := func() *commonaddress.Address {
		return &commonaddress.Address{Type: commonaddress.TypeTel, Target: destUS}
	}
	dests := func(targets ...string) []commonaddress.Address {
		res := []commonaddress.Address{}
		for _, target := range targets {
			res = append(res, commonaddress.Address{Type: commonaddress.TypeTel, Target: target})
		}
		return res
	}
	withDefault := []cmoutboundconfig.OutboundConfig{{DefaultOutgoingSourceNumberID: testDefaultNumberID, DestinationWhitelist: []string{"kr"}}}

	tests := []struct {
		name string

		source       func() *commonaddress.Address
		destinations []commonaddress.Address
		expect       func(f *sendFixture)

		expectStatus cerrors.Status
		expectReason string
	}{
		{
			"not whitelisted, source given",
			source, dests(destGB),
			func(f *sendFixture) {
				f.expectOutboundConfig([]cmoutboundconfig.OutboundConfig{{DestinationWhitelist: []string{"kr"}}}, nil)
			},
			cerrors.StatusPermissionDenied, "DESTINATION_NOT_WHITELISTED",
		},
		{
			"not whitelisted, source not given (one config read shared with the source)",
			func() *commonaddress.Address { return nil }, dests(destGB),
			func(f *sendFixture) { f.expectOutboundConfig(withDefault, nil) },
			cerrors.StatusPermissionDenied, "DESTINATION_NOT_WHITELISTED",
		},
		{
			"one of many recipients refused",
			source, dests(destKR, destKR, destGB),
			func(f *sendFixture) {
				f.expectOutboundConfig([]cmoutboundconfig.OutboundConfig{{DestinationWhitelist: []string{"kr"}}}, nil)
			},
			cerrors.StatusPermissionDenied, "DESTINATION_NOT_WHITELISTED",
		},
		{
			"empty whitelist",
			source, dests(destKR),
			func(f *sendFixture) {
				f.expectOutboundConfig([]cmoutboundconfig.OutboundConfig{{DestinationWhitelist: []string{}}}, nil)
			},
			cerrors.StatusPermissionDenied, "DESTINATION_NOT_WHITELISTED",
		},
		{
			"no config row, source given",
			source, dests(destKR),
			func(f *sendFixture) { f.expectOutboundConfig([]cmoutboundconfig.OutboundConfig{}, nil) },
			cerrors.StatusPermissionDenied, "DESTINATION_NOT_WHITELISTED",
		},
		{
			"no config row, source not given",
			func() *commonaddress.Address { return nil }, dests(destKR),
			func(f *sendFixture) { f.expectOutboundConfig([]cmoutboundconfig.OutboundConfig{}, nil) },
			cerrors.StatusPermissionDenied, "DESTINATION_NOT_WHITELISTED",
		},
		{
			"country not determined",
			source, dests("+999123456789"),
			func(f *sendFixture) {
				f.expectOutboundConfig([]cmoutboundconfig.OutboundConfig{{DestinationWhitelist: []string{"kr"}}}, nil)
			},
			cerrors.StatusPermissionDenied, "DESTINATION_NOT_WHITELISTED",
		},
		{
			"config lookup failure fails closed",
			source, dests(destKR),
			func(f *sendFixture) { f.expectOutboundConfig(nil, errTestRPC) },
			cerrors.StatusInternal, "DESTINATION_LOOKUP_FAILED",
		},
		{
			"destination type is refused without any lookup",
			source, []commonaddress.Address{{Type: commonaddress.TypeSIP, Target: "bob@example.invalid"}},
			func(f *sendFixture) {},
			cerrors.StatusInvalidArgument, "DESTINATION_TYPE_INVALID",
		},
		{
			"destination format is refused without any lookup",
			source, dests("not-a-number"),
			func(f *sendFixture) {},
			cerrors.StatusInvalidArgument, "DESTINATION_INVALID",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newSendFixture(t)
			f.expectVerified()
			tt.expect(f)

			res, err := f.handler.Send(context.Background(), testMessageID, testCustomerID, tt.source(), tt.destinations, "hi")
			if res != nil {
				t.Errorf("Wrong match. expect: nil, got: %v", res)
			}
			assertVoipbinError(t, err, tt.expectStatus, tt.expectReason)
		})
	}
}

// Test_Send_destinationCheckBeforeBalance checks the order of an allowed request: the config read, the source lookup,
// then the balance check; and that an internal system customer is not checked and needs no config for a given source.
func Test_Send_destinationCheckBeforeBalance(t *testing.T) {
	t.Run("whitelist is judged before the balance check", func(t *testing.T) {
		f := newSendFixture(t)
		f.expectVerified()

		gomock.InOrder(
			f.expectOutboundConfig([]cmoutboundconfig.OutboundConfig{{DestinationWhitelist: []string{"kr"}}}, nil),
			f.req.EXPECT().NumberV1NumberList(gomock.Any(), "", uint64(1), gomock.Any()).Return([]nmnumber.Number{{}}, nil),
			f.req.EXPECT().BillingV1AccountIsValidBalanceByCustomerID(gomock.Any(), testCustomerID, gomock.Any(), "", 1).Return(false, nil),
		)

		source := &commonaddress.Address{Type: commonaddress.TypeTel, Target: destUS}
		dests := []commonaddress.Address{{Target: destKR}}
		res, err := f.handler.Send(context.Background(), testMessageID, testCustomerID, source, dests, "hi")
		if res != nil || err == nil {
			t.Errorf("Wrong match. expect: the balance error, got: %v, %v", res, err)
		}
		if err != nil && err.Error() != "insufficient balance for message" {
			t.Errorf("Wrong match. expect: the balance error, got: %v", err)
		}
		// the caller's slice keeps the type that the caller gave.
		if dests[0].Type != commonaddress.TypeNone {
			t.Errorf("The caller's address was changed: %v", dests[0])
		}
	})

	t.Run("internal customer with a source reads no config and is not checked", func(t *testing.T) {
		f := newSendFixture(t)

		gomock.InOrder(
			f.req.EXPECT().NumberV1NumberList(gomock.Any(), "", uint64(1), gomock.Any()).Return([]nmnumber.Number{{}}, nil),
			f.req.EXPECT().BillingV1AccountIsValidBalanceByCustomerID(gomock.Any(), cucustomer.IDSystem, gomock.Any(), "", 1).Return(false, nil),
		)

		source := &commonaddress.Address{Type: commonaddress.TypeTel, Target: destUS}
		dests := []commonaddress.Address{{Type: commonaddress.TypeTel, Target: destKR}}
		_, err := f.handler.Send(context.Background(), testMessageID, cucustomer.IDSystem, source, dests, "hi")
		if err == nil || err.Error() != "insufficient balance for message" {
			t.Errorf("Wrong match. expect: the balance error, got: %v", err)
		}
	})

	t.Run("internal customer still has its destination format checked", func(t *testing.T) {
		f := newSendFixture(t)

		source := &commonaddress.Address{Type: commonaddress.TypeTel, Target: destUS}
		dests := []commonaddress.Address{{Type: commonaddress.TypeSIP, Target: "bob@example.invalid"}}
		_, err := f.handler.Send(context.Background(), testMessageID, cucustomer.IDSystem, source, dests, "hi")
		assertVoipbinError(t, err, cerrors.StatusInvalidArgument, "DESTINATION_TYPE_INVALID")
	})
}

// Test_SendMMS_destinationCheck is the same for SendMMS: the refusal comes before the source lookup, the media check,
// the balance check and the create.
func Test_SendMMS_destinationCheck(t *testing.T) {
	source := &commonaddress.Address{Type: commonaddress.TypeTel, Target: destUS}

	tests := []struct {
		name string

		source       *commonaddress.Address
		destinations []commonaddress.Address
		expect       func(f *sendMMSFixture)

		expectStatus cerrors.Status
		expectReason string
	}{
		{
			"not whitelisted, source given",
			source, []commonaddress.Address{{Target: destGB}},
			func(f *sendMMSFixture) {
				f.req.EXPECT().CallV1OutboundConfigList(gomock.Any(), testCustomerID, uint64(1), "").Return([]cmoutboundconfig.OutboundConfig{{DestinationWhitelist: []string{"kr"}}}, nil)
			},
			cerrors.StatusPermissionDenied, "DESTINATION_NOT_WHITELISTED",
		},
		{
			"one of many recipients refused, source not given",
			nil, []commonaddress.Address{{Target: destKR}, {Target: destGB}},
			func(f *sendMMSFixture) {
				f.req.EXPECT().CallV1OutboundConfigList(gomock.Any(), testCustomerID, uint64(1), "").Return([]cmoutboundconfig.OutboundConfig{{DefaultOutgoingSourceNumberID: testDefaultNumberID, DestinationWhitelist: []string{"kr"}}}, nil)
			},
			cerrors.StatusPermissionDenied, "DESTINATION_NOT_WHITELISTED",
		},
		{
			"no config row",
			source, []commonaddress.Address{{Target: destKR}},
			func(f *sendMMSFixture) {
				f.req.EXPECT().CallV1OutboundConfigList(gomock.Any(), testCustomerID, uint64(1), "").Return([]cmoutboundconfig.OutboundConfig{}, nil)
			},
			cerrors.StatusPermissionDenied, "DESTINATION_NOT_WHITELISTED",
		},
		{
			"config lookup failure fails closed",
			source, []commonaddress.Address{{Target: destKR}},
			func(f *sendMMSFixture) {
				f.req.EXPECT().CallV1OutboundConfigList(gomock.Any(), testCustomerID, uint64(1), "").Return(nil, errTestRPC)
			},
			cerrors.StatusInternal, "DESTINATION_LOOKUP_FAILED",
		},
		{
			"destination type is refused without any lookup",
			source, []commonaddress.Address{{Type: commonaddress.TypeSIP, Target: "bob@example.invalid"}},
			func(f *sendMMSFixture) {},
			cerrors.StatusInvalidArgument, "DESTINATION_TYPE_INVALID",
		},
		{
			"destination format is refused without any lookup",
			source, []commonaddress.Address{{Target: "+Acme1234567"}},
			func(f *sendMMSFixture) {},
			cerrors.StatusInvalidArgument, "DESTINATION_INVALID",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newSendMMSFixture(t)
			f.expectVerifiedCustomer()
			tt.expect(f)

			res, err := f.handler.SendMMS(context.Background(), testMessageID, testCustomerID, tt.source, tt.destinations, "hi", []uuid.UUID{testMediaID1})
			if res != nil {
				t.Errorf("Wrong match. expect: nil, got: %v", res)
			}
			assertVoipbinError(t, err, tt.expectStatus, tt.expectReason)
		})
	}
}

// Test_SendMMS_destinationCheckBeforeBalance checks that an allowed request reads the config first and that the
// internal system customer is not checked.
func Test_SendMMS_destinationCheckBeforeBalance(t *testing.T) {
	t.Run("whitelist is judged before the media and the balance check", func(t *testing.T) {
		f := newSendMMSFixture(t)
		f.expectVerifiedCustomer()

		gomock.InOrder(
			f.req.EXPECT().CallV1OutboundConfigList(gomock.Any(), testCustomerID, uint64(1), "").Return([]cmoutboundconfig.OutboundConfig{{DestinationWhitelist: []string{"kr"}}}, nil),
			f.req.EXPECT().NumberV1NumberList(gomock.Any(), "", uint64(1), gomock.Any()).Return([]nmnumber.Number{{}}, nil),
			f.req.EXPECT().StorageV1FileGet(gomock.Any(), testMediaID1).Return(nil, errTestRPC),
		)

		source := &commonaddress.Address{Type: commonaddress.TypeTel, Target: destUS}
		dests := []commonaddress.Address{{Target: destKR}}
		res, err := f.handler.SendMMS(context.Background(), testMessageID, testCustomerID, source, dests, "hi", []uuid.UUID{testMediaID1})
		if res != nil || err == nil {
			t.Errorf("Wrong match. expect: the media error, got: %v, %v", res, err)
		}
	})

	t.Run("internal customer with a source reads no config and is not checked", func(t *testing.T) {
		f := newSendMMSFixture(t)

		gomock.InOrder(
			f.req.EXPECT().NumberV1NumberList(gomock.Any(), "", uint64(1), gomock.Any()).Return([]nmnumber.Number{{}}, nil),
			f.req.EXPECT().StorageV1FileGet(gomock.Any(), testMediaID1).Return(nil, errTestRPC),
		)

		source := &commonaddress.Address{Type: commonaddress.TypeTel, Target: destUS}
		dests := []commonaddress.Address{{Type: commonaddress.TypeTel, Target: destKR}}
		res, err := f.handler.SendMMS(context.Background(), testMessageID, cucustomer.IDSystem, source, dests, "hi", []uuid.UUID{testMediaID1})
		if res != nil || err == nil {
			t.Errorf("Wrong match. expect: the media error, got: %v, %v", res, err)
		}
	})
}

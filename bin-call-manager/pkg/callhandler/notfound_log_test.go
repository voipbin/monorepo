package callhandler

import (
	"context"
	"fmt"
	"strings"
	"testing"

	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonidentity "monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"github.com/gofrs/uuid"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	gomock "go.uber.org/mock/gomock"

	nmnumber "monorepo/bin-number-manager/models/number"

	"monorepo/bin-call-manager/models/ari"
	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/channel"
	"monorepo/bin-call-manager/pkg/dbhandler"
)

// captureLogs hooks the global logger for the test and returns the hook. The level is set to debug so that every
// entry is received. It must not be used by a parallel test.
func captureLogs(t *testing.T) *logtest.Hook {
	hook := logtest.NewGlobal()
	oldLevel := logrus.GetLevel()
	logrus.SetLevel(logrus.DebugLevel)
	t.Cleanup(func() {
		logrus.SetLevel(oldLevel)
		logrus.StandardLogger().ReplaceHooks(make(logrus.LevelHooks))
	})
	return hook
}

// countLevel returns the number of the captured entries of the given level.
func countLevel(hook *logtest.Hook, level logrus.Level) int {
	n := 0
	for _, e := range hook.AllEntries() {
		if e.Level == level {
			n++
		}
	}
	return n
}

// countMessage returns the number of the captured entries of the given level that contain the given text.
func countMessage(hook *logtest.Hook, level logrus.Level, text string) int {
	n := 0
	for _, e := range hook.AllEntries() {
		if e.Level == level && strings.Contains(e.Message, text) {
			n++
		}
	}
	return n
}

const nfChannelID = "ch-notfound"

var (
	errNFLegacy = requesthandler.ErrNotFound
	errNFTyped  = cerrors.NotFound(commonoutline.ServiceNameConferenceManager, "CONFERENCE_NOT_FOUND", "not found")
	errNFOther  = fmt.Errorf("request timeout")
)

func Test_isNotFoundErr(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		expect bool
	}{
		{"nil", nil, false},
		{"legacy sentinel", errNFLegacy, true},
		{"wrapped legacy sentinel", errors.Wrap(errNFLegacy, "wrapped"), true},
		{"typed not found", errNFTyped, true},
		{"wrapped typed not found", fmt.Errorf("wrapped: %w", errNFTyped), true},
		{"typed other status", cerrors.Internal(commonoutline.ServiceNameConferenceManager, "INTERNAL", "boom"), false},
		{"timeout", errNFOther, false},
		{"db record not found is not a request not found", dbhandler.ErrNotFound, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isNotFoundErr(tt.err); got != tt.expect {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, got)
			}
		})
	}
}

// the call rejected as no domain type matches. HangingUp is called here and nothing is returned for the upper handlers.
func Test_startContextIncomingCall_unknownDomain(t *testing.T) {
	h, m := newCovBHandler(t)
	hook := captureLogs(t)
	ctx := context.Background()

	cn := &channel.Channel{
		ID: nfChannelID,
		StasisData: map[channel.StasisDataType]string{
			channel.StasisDataTypeDomain: "unknown.example.invalid",
		},
	}
	m.channel.EXPECT().HangingUpWithDelay(ctx, cn.ID, ari.ChannelCauseCallDurationTimeout, defaultTimeoutCallDuration).Return(&channel.Channel{}, nil)
	m.channel.EXPECT().HangingUp(ctx, cn.ID, ari.ChannelCauseNoRouteDestination).Return(&channel.Channel{}, nil)

	if err := h.startContextIncomingCall(ctx, cn); err != nil {
		t.Errorf("Wrong match. expect: ok, got: %v", err)
	}
	if n := countLevel(hook, logrus.ErrorLevel); n != 0 {
		t.Errorf("Wrong error log count. expect: 0, got: %d", n)
	}
	if n := countMessage(hook, logrus.InfoLevel, "Rejecting the incoming call. no domain type handler matches"); n != 1 {
		t.Errorf("Wrong info log count. expect: 1, got: %d", n)
	}
}

func Test_startIncomingDomainTypeNumberNotFound_logLevel(t *testing.T) {
	tests := []struct {
		name string
		run  func(h *callHandler, ctx context.Context, cn *channel.Channel) error
		kind commonaddress.Type
	}{
		{"pstn", func(h *callHandler, ctx context.Context, cn *channel.Channel) error {
			return h.startIncomingDomainTypePSTN(ctx, cn)
		}, commonaddress.TypeTel},
		{"sip", func(h *callHandler, ctx context.Context, cn *channel.Channel) error {
			return h.startIncomingDomainTypeSIP(ctx, cn)
		}, commonaddress.TypeTel},
	}
	for _, tt := range tests {
		t.Run(tt.name+" no number", func(t *testing.T) {
			h, m := newCovBHandler(t)
			hook := captureLogs(t)
			ctx := context.Background()
			cn := &channel.Channel{ID: nfChannelID}

			m.channel.EXPECT().AddressGetSource(cn, tt.kind).Return(&commonaddress.Address{Type: tt.kind, Target: "+10000000001"})
			m.channel.EXPECT().AddressGetDestination(cn, tt.kind).Return(&commonaddress.Address{Type: tt.kind, Target: "+10000000002"})
			m.req.EXPECT().NumberV1NumberList(ctx, "", uint64(1), gomock.Any()).Return([]nmnumber.Number{}, nil)
			m.channel.EXPECT().HangingUp(ctx, cn.ID, ari.ChannelCauseNoRouteDestination).Return(&channel.Channel{}, nil)

			if err := tt.run(h, ctx, cn); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
			if n := countLevel(hook, logrus.ErrorLevel); n != 0 {
				t.Errorf("Wrong error log count. expect: 0, got: %d", n)
			}
			if n := countMessage(hook, logrus.InfoLevel, "No number info found"); n != 1 {
				t.Errorf("Wrong info log count. expect: 1, got: %d", n)
			}
		})

		t.Run(tt.name+" number list error", func(t *testing.T) {
			h, m := newCovBHandler(t)
			hook := captureLogs(t)
			ctx := context.Background()
			cn := &channel.Channel{ID: nfChannelID}

			m.channel.EXPECT().AddressGetSource(cn, tt.kind).Return(&commonaddress.Address{Type: tt.kind, Target: "+10000000001"})
			m.channel.EXPECT().AddressGetDestination(cn, tt.kind).Return(&commonaddress.Address{Type: tt.kind, Target: "+10000000002"})
			m.req.EXPECT().NumberV1NumberList(ctx, "", uint64(1), gomock.Any()).Return(nil, errNFOther)
			m.channel.EXPECT().HangingUp(ctx, cn.ID, ari.ChannelCauseNoRouteDestination).Return(&channel.Channel{}, nil)

			if err := tt.run(h, ctx, cn); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
			if n := countLevel(hook, logrus.ErrorLevel); n != 1 {
				t.Errorf("Wrong error log count. expect: 1, got: %d", n)
			}
		})
	}
}

// a not found lookup of the destination is an expected rejection (info), any other error stays an error log.
// the return value and the hangup do not change.
func Test_incomingDestinationLookup_logLevel(t *testing.T) {
	custID := uuid.FromStringOrNil("c0a00000-0000-4000-8000-0000000000c1")
	src := &commonaddress.Address{Type: commonaddress.TypeTel, Target: "+10000000001"}

	tests := []struct {
		name string
		// run sets the lookup mock to return the given error and runs the handler.
		run func(h *callHandler, m *covBMocks, ctx context.Context, cn *channel.Channel, lookupErr error) error
	}{
		{"conference domain", func(h *callHandler, m *covBMocks, ctx context.Context, cn *channel.Channel, lookupErr error) error {
			m.channel.EXPECT().AddressGetSource(cn, commonaddress.TypeSIP).Return(src)
			m.channel.EXPECT().AddressGetDestination(cn, commonaddress.TypeConference).Return(&commonaddress.Address{Type: commonaddress.TypeConference, Target: "c0a00000-0000-4000-8000-0000000000c2"})
			m.req.EXPECT().ConferenceV1ConferenceGet(ctx, gomock.Any()).Return(nil, lookupErr)
			return h.startIncomingDomainTypeConference(ctx, cn)
		}},
		{"registrar conference", func(h *callHandler, m *covBMocks, ctx context.Context, cn *channel.Channel, lookupErr error) error {
			m.req.EXPECT().ConferenceV1ConferenceGet(ctx, gomock.Any()).Return(nil, lookupErr)
			return h.startIncomingDomainTypeRegistrarDestinationTypeConference(ctx, cn, custID, src, &commonaddress.Address{Type: commonaddress.TypeConference, Target: "c0a00000-0000-4000-8000-0000000000c2"})
		}},
		{"registrar agent", func(h *callHandler, m *covBMocks, ctx context.Context, cn *channel.Channel, lookupErr error) error {
			m.req.EXPECT().AgentV1AgentGet(ctx, gomock.Any()).Return(nil, lookupErr)
			return h.startIncomingDomainTypeRegistrarDestinationTypeAgent(ctx, cn, custID, src, &commonaddress.Address{Type: commonaddress.TypeAgent, Target: "c0a00000-0000-4000-8000-0000000000c3"})
		}},
	}

	errs := []struct {
		name        string
		err         error
		expectError int
		expectInfo  int
	}{
		{"typed not found", errNFTyped, 0, 1},
		{"legacy not found", errNFLegacy, 0, 1},
		{"other error", errNFOther, 1, 0},
	}

	for _, tt := range tests {
		for _, e := range errs {
			t.Run(tt.name+" "+e.name, func(t *testing.T) {
				h, m := newCovBHandler(t)
				hook := captureLogs(t)
				ctx := context.Background()
				cn := &channel.Channel{ID: nfChannelID}

				m.channel.EXPECT().HangingUp(ctx, cn.ID, ari.ChannelCauseNoRouteDestination).Return(&channel.Channel{}, nil)

				if err := tt.run(h, m, ctx, cn, e.err); err != nil {
					t.Errorf("Wrong match. expect: ok, got: %v", err)
				}
				if n := countLevel(hook, logrus.ErrorLevel); n != e.expectError {
					t.Errorf("Wrong error log count. expect: %d, got: %d", e.expectError, n)
				}
				if n := countMessage(hook, logrus.InfoLevel, "Rejecting the incoming call"); n != e.expectInfo {
					t.Errorf("Wrong info log count. expect: %d, got: %d", e.expectInfo, n)
				}
			})
		}
	}
}

func Test_getAddressOwner_logLevel(t *testing.T) {
	custID := uuid.FromStringOrNil("c0a00000-0000-4000-8000-0000000000c1")
	tel := &commonaddress.Address{Type: commonaddress.TypeTel, Target: "+10000000001"}

	tests := []struct {
		name        string
		err         error
		expectError int
		expectDebug int
	}{
		{"legacy not found", errNFLegacy, 0, 1},
		{"typed not found", cerrors.NotFound(commonoutline.ServiceNameAgentManager, "AGENT_NOT_FOUND", "not found"), 0, 1},
		{"other error", errNFOther, 1, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h, m := newCovBHandler(t)
			hook := captureLogs(t)
			ctx := context.Background()

			m.req.EXPECT().AgentV1AgentGetByCustomerIDAndAddress(ctx, gomock.Any(), custID, gomock.Any()).Return(nil, tt.err)

			ot, id, err := h.getAddressOwner(ctx, custID, tel)
			if err != nil || ot != commonidentity.OwnerTypeNone || id != uuid.Nil {
				t.Errorf("Wrong match. the return value must not change. got: %v, %v, %v", ot, id, err)
			}
			if n := countLevel(hook, logrus.ErrorLevel); n != tt.expectError {
				t.Errorf("Wrong error log count. expect: %d, got: %d", tt.expectError, n)
			}
			if n := countMessage(hook, logrus.DebugLevel, "The address has no agent owner"); n != tt.expectDebug {
				t.Errorf("Wrong debug log count. expect: %d, got: %d", tt.expectDebug, n)
			}
		})
	}
}

func Test_Hangup_callNotFoundByChannel(t *testing.T) {
	id := uuid.FromStringOrNil(covBCallID)
	cn := &channel.Channel{ID: nfChannelID}

	t.Run("first lookup not found", func(t *testing.T) {
		h, m := newCovBHandler(t)
		hook := captureLogs(t)
		ctx := context.Background()
		m.db.EXPECT().CallGetByChannelID(ctx, cn.ID).Return(nil, dbhandler.ErrNotFound)

		_, err := h.Hangup(ctx, cn)
		if !errors.Is(err, ErrCallNotFoundByChannel) {
			t.Errorf("Wrong match. expect: ErrCallNotFoundByChannel, got: %v", err)
		}
		if !errors.Is(err, dbhandler.ErrNotFound) {
			t.Errorf("Wrong match. the not found of the db must stay in the chain. got: %v", err)
		}
		if !strings.Contains(err.Error(), "could not get call info from the db: record not found") {
			t.Errorf("Wrong message. got: %v", err)
		}
		if n := countLevel(hook, logrus.ErrorLevel); n != 0 {
			t.Errorf("Wrong error log count. expect: 0, got: %d", n)
		}
		if n := countMessage(hook, logrus.DebugLevel, "The channel owns no call"); n != 1 {
			t.Errorf("Wrong debug log count. expect: 1, got: %d", n)
		}
	})

	t.Run("first lookup other error", func(t *testing.T) {
		h, m := newCovBHandler(t)
		hook := captureLogs(t)
		ctx := context.Background()
		m.db.EXPECT().CallGetByChannelID(ctx, cn.ID).Return(nil, fmt.Errorf("db failure"))

		_, err := h.Hangup(ctx, cn)
		if err == nil || errors.Is(err, ErrCallNotFoundByChannel) {
			t.Errorf("Wrong match. expect: an error without the sentinel, got: %v", err)
		}
		if n := countLevel(hook, logrus.ErrorLevel); n != 1 {
			t.Errorf("Wrong error log count. expect: 1, got: %d", n)
		}
	})

	t.Run("update hangup info fails with not found", func(t *testing.T) {
		h, m := newCovBHandler(t)
		hook := captureLogs(t)
		ctx := context.Background()
		c := covBCall(covBCallID, call.StatusRinging)
		c.Direction = call.DirectionIncoming
		m.db.EXPECT().CallGetByChannelID(ctx, cn.ID).Return(c, nil)
		m.bridge.EXPECT().Destroy(ctx, c.BridgeID).Return(nil)
		m.db.EXPECT().CallSetHangup(ctx, id, call.HangupReasonNormal, call.HangupByRemote).Return(dbhandler.ErrNotFound)

		_, err := h.Hangup(ctx, cn)
		if err == nil || errors.Is(err, ErrCallNotFoundByChannel) {
			t.Errorf("Wrong match. expect: an error without the sentinel, got: %v", err)
		}
		if n := countLevel(hook, logrus.ErrorLevel); n < 1 {
			t.Errorf("Wrong error log count. expect: at least 1, got: %d", n)
		}
	})

	t.Run("moved call lookup fails with not found", func(t *testing.T) {
		h, m := newCovBHandler(t)
		ctx := context.Background()
		c := covBCall(covBCallID, call.StatusProgressing)
		c.Direction = call.DirectionIncoming
		m.db.EXPECT().CallGetByChannelID(ctx, cn.ID).Return(c, nil)
		m.bridge.EXPECT().Destroy(ctx, c.BridgeID).Return(nil)
		m.db.EXPECT().CallSetHangupIfChannel(ctx, id, cn.ID, call.HangupReasonNormal, call.HangupByRemote).Return(false, nil)
		m.db.EXPECT().CallGetFromDB(ctx, id).Return(nil, dbhandler.ErrNotFound)

		_, err := h.Hangup(ctx, cn)
		if err == nil || errors.Is(err, ErrCallNotFoundByChannel) {
			t.Errorf("Wrong match. expect: an error without the sentinel, got: %v", err)
		}
	})
}

func Test_ARIChannelDestroyed_callNotFoundByChannel(t *testing.T) {
	id := uuid.FromStringOrNil(covBCallID)
	cn := &channel.Channel{ID: nfChannelID, Type: channel.TypeCall}

	t.Run("channel owns no call returns nil and logs no error", func(t *testing.T) {
		h, m := newCovBHandler(t)
		hook := captureLogs(t)
		ctx := context.Background()
		m.db.EXPECT().CallGetByChannelID(ctx, cn.ID).Return(nil, dbhandler.ErrNotFound)

		if err := h.ARIChannelDestroyed(ctx, cn); err != nil {
			t.Errorf("Wrong match. expect: ok, got: %v", err)
		}
		if n := countLevel(hook, logrus.ErrorLevel); n != 0 {
			t.Errorf("Wrong error log count. expect: 0, got: %d", n)
		}
	})

	t.Run("lookup failure other than not found keeps the error", func(t *testing.T) {
		h, m := newCovBHandler(t)
		ctx := context.Background()
		m.db.EXPECT().CallGetByChannelID(ctx, cn.ID).Return(nil, fmt.Errorf("db failure"))

		if err := h.ARIChannelDestroyed(ctx, cn); err == nil {
			t.Errorf("Wrong match. expect: error, got: nil")
		}
	})

	t.Run("update hangup info failure with not found keeps the error", func(t *testing.T) {
		h, m := newCovBHandler(t)
		ctx := context.Background()
		c := covBCall(covBCallID, call.StatusRinging)
		c.Direction = call.DirectionIncoming
		m.db.EXPECT().CallGetByChannelID(ctx, cn.ID).Return(c, nil)
		m.bridge.EXPECT().Destroy(ctx, c.BridgeID).Return(nil)
		m.db.EXPECT().CallSetHangup(ctx, id, call.HangupReasonNormal, call.HangupByRemote).Return(dbhandler.ErrNotFound)

		if err := h.ARIChannelDestroyed(ctx, cn); err == nil {
			t.Errorf("Wrong match. expect: error, got: nil")
		}
	})

	t.Run("moved call lookup failure with not found keeps the error", func(t *testing.T) {
		h, m := newCovBHandler(t)
		ctx := context.Background()
		c := covBCall(covBCallID, call.StatusProgressing)
		c.Direction = call.DirectionIncoming
		m.db.EXPECT().CallGetByChannelID(ctx, cn.ID).Return(c, nil)
		m.bridge.EXPECT().Destroy(ctx, c.BridgeID).Return(nil)
		m.db.EXPECT().CallSetHangupIfChannel(ctx, id, cn.ID, call.HangupReasonNormal, call.HangupByRemote).Return(false, nil)
		m.db.EXPECT().CallGetFromDB(ctx, id).Return(nil, dbhandler.ErrNotFound)

		if err := h.ARIChannelDestroyed(ctx, cn); err == nil {
			t.Errorf("Wrong match. expect: error, got: nil")
		}
	})
}

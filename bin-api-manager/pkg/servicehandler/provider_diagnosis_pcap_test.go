package servicehandler

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	amagent "monorepo/bin-agent-manager/models/agent"
	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	cmcall "monorepo/bin-call-manager/models/call"
	cmchannel "monorepo/bin-call-manager/models/channel"
	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/pkg/requesthandler"
	rmdiagnosis "monorepo/bin-route-manager/models/diagnosis"
	rmprovider "monorepo/bin-route-manager/models/provider"
)

const (
	testPcapProbeID1 = "vprobe-0123456789abcdef0123456789abcdef"
	testPcapProbeID2 = "vprobe-1123456789abcdef0123456789abcdef"
	testPcapProbeID3 = "vprobe-2123456789abcdef0123456789abcdef"
)

var (
	testPcapCallID    = uuid.FromStringOrNil("11111111-2222-4333-8444-555555555555")
	testPcapChannelID = "channel-1"
	testPcapStart     = time.Date(2026, 12, 7, 5, 0, 0, 0, time.UTC)
)

// testPcapFile builds a classic pcap file: a global header (magic as written in the byte order, link type,
// snap length) and n packet records of 4 bytes of data.
func testPcapFile(order binary.ByteOrder, magic uint32, link, snaplen uint32, n int) []byte {
	b := make([]byte, pcapHeaderLen)
	order.PutUint32(b[0:], magic)
	order.PutUint16(b[4:], 2)
	order.PutUint16(b[6:], 4)
	order.PutUint32(b[16:], snaplen)
	order.PutUint32(b[20:], link)
	for i := 0; i < n; i++ {
		rec := make([]byte, 16+4)
		order.PutUint32(rec[8:], 4)
		order.PutUint32(rec[12:], 4)
		copy(rec[16:], []byte{byte(i), 1, 2, 3})
		b = append(b, rec...)
	}
	return b
}

// leFile is the usual file of timeline-manager: little endian, microseconds, ethernet.
func leFile(snaplen uint32, n int) []byte {
	return testPcapFile(binary.LittleEndian, 0xa1b2c3d4, 1, snaplen, n)
}

// testDiagnosisFromJSON builds the report the way api-manager receives it: through a JSON round trip.
func testDiagnosisFromJSON(t *testing.T, steps []rmdiagnosis.Step) *rmdiagnosis.Diagnosis {
	t.Helper()

	d := &rmdiagnosis.Diagnosis{ID: testDiagDiagnosisID, ProviderID: testDiagProviderID, Status: rmdiagnosis.StatusCompleted, Steps: steps}
	b, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var res rmdiagnosis.Diagnosis
	if err := json.Unmarshal(b, &res); err != nil {
		t.Fatal(err)
	}
	return &res
}

func testProbeStep(id string, status rmdiagnosis.StepStatus, ev map[string]any) rmdiagnosis.Step {
	start := testPcapStart
	return rmdiagnosis.Step{ID: id, Status: status, Evidence: ev, TMStart: &start}
}

func Test_ProviderDiagnosisStepPcapGet(t *testing.T) {
	from := testPcapStart.Format(time.RFC3339)
	to := testPcapStart.Add(pcapProbeWindow).Format(time.RFC3339)

	optionsStep := func(status rmdiagnosis.StepStatus, ids ...string) rmdiagnosis.Step {
		return testProbeStep(rmdiagnosis.StepSignalOptions, status, map[string]any{rmdiagnosis.EvSIPCallIDs: ids})
	}

	tests := []struct {
		name  string
		steps []rmdiagnosis.Step
		step  string
		setup func(m *requesthandler.MockRequestHandler)

		expectReason string // a typed error with this reason
		expectErr    error  // a sentinel
		expectData   []byte
	}{
		{
			name:  "options of three attempts are merged in order, snap length is the largest",
			steps: []rmdiagnosis.Step{optionsStep(rmdiagnosis.StepStatusPass, testPcapProbeID1, testPcapProbeID2, testPcapProbeID3)},
			step:  rmdiagnosis.StepSignalOptions,
			setup: func(m *requesthandler.MockRequestHandler) {
				// the whole download has a deadline
				m.EXPECT().TimelineV1SIPPcapGet(gomock.Any(), uuid.Nil, testPcapProbeID1, from, to).DoAndReturn(
					func(ctx context.Context, _ uuid.UUID, _, _, _ string) ([]byte, error) {
						dl, ok := ctx.Deadline()
						if !ok || time.Until(dl) > pcapStepDeadline || time.Until(dl) < pcapStepDeadline-5*time.Second {
							t.Errorf("Wrong deadline. ok: %v, left: %v", ok, time.Until(dl))
						}
						return leFile(100, 1), nil
					})
				m.EXPECT().TimelineV1SIPPcapGet(gomock.Any(), uuid.Nil, testPcapProbeID2, from, to).Return(leFile(65535, 2), nil)
				m.EXPECT().TimelineV1SIPPcapGet(gomock.Any(), uuid.Nil, testPcapProbeID3, from, to).Return(leFile(200, 1), nil)
			},
			expectData: func() []byte {
				b := leFile(65535, 1)
				b = append(b, leFile(0, 2)[pcapHeaderLen:]...)
				b = append(b, leFile(0, 1)[pcapHeaderLen:]...)
				return b
			}(),
		},
		{
			name:  "one id is passed on whole",
			steps: []rmdiagnosis.Step{testProbeStep(rmdiagnosis.StepInviteProbeResult, rmdiagnosis.StepStatusFail, map[string]any{rmdiagnosis.EvSIPCallIDs: []string{testPcapProbeID1}})},
			step:  rmdiagnosis.StepInviteProbeResult,
			setup: func(m *requesthandler.MockRequestHandler) {
				m.EXPECT().TimelineV1SIPPcapGet(gomock.Any(), uuid.Nil, testPcapProbeID1, from, to).Return(leFile(100, 3), nil)
			},
			expectData: leFile(100, 3),
		},
		{
			name:  "ids without packets are left out, the others are a 200",
			steps: []rmdiagnosis.Step{optionsStep(rmdiagnosis.StepStatusWarn, testPcapProbeID1, testPcapProbeID2, testPcapProbeID3)},
			step:  rmdiagnosis.StepSignalOptions,
			setup: func(m *requesthandler.MockRequestHandler) {
				m.EXPECT().TimelineV1SIPPcapGet(gomock.Any(), uuid.Nil, testPcapProbeID1, from, to).Return([]byte{}, nil)
				m.EXPECT().TimelineV1SIPPcapGet(gomock.Any(), uuid.Nil, testPcapProbeID2, from, to).Return(leFile(100, 1), nil)
				m.EXPECT().TimelineV1SIPPcapGet(gomock.Any(), uuid.Nil, testPcapProbeID3, from, to).Return(leFile(100, 0), nil) // a header alone
			},
			expectData: leFile(100, 1),
		},
		{
			name:  "no packets at all",
			steps: []rmdiagnosis.Step{optionsStep(rmdiagnosis.StepStatusPass, testPcapProbeID1)},
			step:  rmdiagnosis.StepSignalOptions,
			setup: func(m *requesthandler.MockRequestHandler) {
				m.EXPECT().TimelineV1SIPPcapGet(gomock.Any(), uuid.Nil, testPcapProbeID1, from, to).Return(nil, nil)
			},
			expectReason: reasonPcapNoPackets,
		},
		{
			name:  "an rpc error on the second id stops at once and gives no partial file",
			steps: []rmdiagnosis.Step{optionsStep(rmdiagnosis.StepStatusPass, testPcapProbeID1, testPcapProbeID2, testPcapProbeID3)},
			step:  rmdiagnosis.StepSignalOptions,
			setup: func(m *requesthandler.MockRequestHandler) {
				m.EXPECT().TimelineV1SIPPcapGet(gomock.Any(), uuid.Nil, testPcapProbeID1, from, to).Return(leFile(100, 1), nil)
				m.EXPECT().TimelineV1SIPPcapGet(gomock.Any(), uuid.Nil, testPcapProbeID2, from, to).Return(nil, errors.New("request failed with status 500"))
			},
			expectErr: serviceerrors.ErrServiceUnavailable,
		},
		{
			name:  "a result that is not a pcap file is a 503",
			steps: []rmdiagnosis.Step{optionsStep(rmdiagnosis.StepStatusPass, testPcapProbeID1)},
			step:  rmdiagnosis.StepSignalOptions,
			setup: func(m *requesthandler.MockRequestHandler) {
				m.EXPECT().TimelineV1SIPPcapGet(gomock.Any(), uuid.Nil, testPcapProbeID1, from, to).Return([]byte("short"), nil)
			},
			expectErr: serviceerrors.ErrServiceUnavailable,
		},
		{
			name:  "a link type that differs is a 503",
			steps: []rmdiagnosis.Step{optionsStep(rmdiagnosis.StepStatusPass, testPcapProbeID1, testPcapProbeID2)},
			step:  rmdiagnosis.StepSignalOptions,
			setup: func(m *requesthandler.MockRequestHandler) {
				m.EXPECT().TimelineV1SIPPcapGet(gomock.Any(), uuid.Nil, testPcapProbeID1, from, to).Return(leFile(100, 1), nil)
				m.EXPECT().TimelineV1SIPPcapGet(gomock.Any(), uuid.Nil, testPcapProbeID2, from, to).Return(testPcapFile(binary.LittleEndian, 0xa1b2c3d4, 113, 100, 1), nil)
			},
			expectErr: serviceerrors.ErrServiceUnavailable,
		},
		{
			name:         "a running step without packets is not applicable (checked before running)",
			steps:        []rmdiagnosis.Step{testProbeStep(rmdiagnosis.StepStaticFields, rmdiagnosis.StepStatusRunning, nil)},
			step:         rmdiagnosis.StepStaticFields,
			expectReason: reasonPcapNotApplicable,
		},
		{
			name:         "static step has no packets",
			steps:        []rmdiagnosis.Step{testProbeStep(rmdiagnosis.StepStaticFields, rmdiagnosis.StepStatusPass, nil)},
			step:         rmdiagnosis.StepStaticFields,
			expectReason: reasonPcapNotApplicable,
		},
		{
			name:         "the runner step has no packets",
			steps:        []rmdiagnosis.Step{testProbeStep(rmdiagnosis.StepRunner, rmdiagnosis.StepStatusFail, nil)},
			step:         rmdiagnosis.StepRunner,
			expectReason: reasonPcapNotApplicable,
		},
		{
			name:      "unknown step",
			steps:     []rmdiagnosis.Step{optionsStep(rmdiagnosis.StepStatusPass, testPcapProbeID1)},
			step:      "nope.step",
			expectErr: serviceerrors.ErrNotFound,
		},
		{
			name:         "a running step",
			steps:        []rmdiagnosis.Step{optionsStep(rmdiagnosis.StepStatusRunning, testPcapProbeID1)},
			step:         rmdiagnosis.StepSignalOptions,
			expectReason: reasonStepRunning,
		},
		{
			name:         "options that sent nothing",
			steps:        []rmdiagnosis.Step{testProbeStep(rmdiagnosis.StepSignalOptions, rmdiagnosis.StepStatusSkipped, nil)},
			step:         rmdiagnosis.StepSignalOptions,
			expectReason: reasonPcapNoSIPCallID,
		},
		{
			name:         "a call id of another form",
			steps:        []rmdiagnosis.Step{optionsStep(rmdiagnosis.StepStatusPass, "not-a-probe-id")},
			step:         rmdiagnosis.StepSignalOptions,
			expectReason: reasonPcapNoSIPCallID,
		},
		{
			name: "more than eight ids are refused, not cut",
			steps: []rmdiagnosis.Step{optionsStep(rmdiagnosis.StepStatusPass,
				testPcapProbeID1, testPcapProbeID1, testPcapProbeID1, testPcapProbeID1, testPcapProbeID1, testPcapProbeID1, testPcapProbeID1, testPcapProbeID1, testPcapProbeID1)},
			step:         rmdiagnosis.StepSignalOptions,
			expectReason: reasonPcapNoSIPCallID,
		},
		{
			name:         "a list of another type",
			steps:        []rmdiagnosis.Step{testProbeStep(rmdiagnosis.StepSignalOptions, rmdiagnosis.StepStatusPass, map[string]any{rmdiagnosis.EvSIPCallIDs: []any{1, 2}})},
			step:         rmdiagnosis.StepSignalOptions,
			expectReason: reasonPcapNoSIPCallID,
		},
		{
			name:         "a value that is not a list",
			steps:        []rmdiagnosis.Step{testProbeStep(rmdiagnosis.StepSignalOptions, rmdiagnosis.StepStatusPass, map[string]any{rmdiagnosis.EvSIPCallIDs: testPcapProbeID1})},
			step:         rmdiagnosis.StepSignalOptions,
			expectReason: reasonPcapNoSIPCallID,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &serviceHandler{reqHandler: mockReq}
			ctx := context.Background()

			diag := testDiagnosisFromJSON(t, tt.steps)
			mockReq.EXPECT().RouteV1ProviderGet(ctx, testDiagProviderID).Return(&rmprovider.Provider{}, nil)
			mockReq.EXPECT().RouteV1ProviderDiagnosisGet(ctx, testDiagProviderID, testDiagDiagnosisID).Return(diag, nil)
			if tt.setup != nil {
				tt.setup(mockReq)
			}

			got, err := h.ProviderDiagnosisStepPcapGet(ctx, diagAgent(amagent.PermissionProjectSuperAdmin), testDiagProviderID, testDiagDiagnosisID, tt.step)
			checkPcapResult(t, got, err, tt.expectData, tt.expectReason, tt.expectErr)
		})
	}
}

func checkPcapResult(t *testing.T, got []byte, err error, expectData []byte, expectReason string, expectErr error) {
	t.Helper()

	switch {
	case expectReason != "":
		var ve *cerrors.VoipbinError
		if !errors.As(err, &ve) || ve.Reason != expectReason {
			t.Fatalf("Wrong match. expect reason: %s, got: %v", expectReason, err)
		}
		if got != nil {
			t.Errorf("an error must not come with data")
		}
	case expectErr != nil:
		if !errors.Is(err, expectErr) {
			t.Fatalf("Wrong match. expect: %v, got: %v", expectErr, err)
		}
		if got != nil {
			t.Errorf("an error must not come with data")
		}
	default:
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if !bytes.Equal(got, expectData) {
			t.Errorf("Wrong match.\nexpect: %x\ngot:    %x", expectData, got)
		}
	}
}

func Test_ProviderDiagnosisStepPcapGet_guards(t *testing.T) {
	t.Run("provider does not exist", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		mockReq := requesthandler.NewMockRequestHandler(mc)
		h := &serviceHandler{reqHandler: mockReq}
		ctx := context.Background()

		mockReq.EXPECT().RouteV1ProviderGet(ctx, testDiagProviderID).Return(nil, errors.New("not found"))

		_, err := h.ProviderDiagnosisStepPcapGet(ctx, diagAgent(amagent.PermissionProjectSuperAdmin), testDiagProviderID, testDiagDiagnosisID, rmdiagnosis.StepSignalOptions)
		if !errors.Is(err, serviceerrors.ErrNotFound) {
			t.Errorf("Wrong match. got: %v", err)
		}
	})

	t.Run("the diagnosis of another provider is not found", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		mockReq := requesthandler.NewMockRequestHandler(mc)
		h := &serviceHandler{reqHandler: mockReq}
		ctx := context.Background()

		diag := testDiagnosisFromJSON(t, []rmdiagnosis.Step{testProbeStep(rmdiagnosis.StepSignalOptions, rmdiagnosis.StepStatusPass, map[string]any{rmdiagnosis.EvSIPCallIDs: []string{testPcapProbeID1}})})
		diag.ProviderID = testDiagOtherID
		mockReq.EXPECT().RouteV1ProviderGet(ctx, testDiagProviderID).Return(&rmprovider.Provider{}, nil)
		mockReq.EXPECT().RouteV1ProviderDiagnosisGet(ctx, testDiagProviderID, testDiagDiagnosisID).Return(diag, nil)

		_, err := h.ProviderDiagnosisStepPcapGet(ctx, diagAgent(amagent.PermissionProjectSuperAdmin), testDiagProviderID, testDiagDiagnosisID, rmdiagnosis.StepSignalOptions)
		if !errors.Is(err, serviceerrors.ErrNotFound) {
			t.Errorf("Wrong match. got: %v", err)
		}
	})

	t.Run("the report cannot be read", func(t *testing.T) {
		mc := gomock.NewController(t)
		defer mc.Finish()
		mockReq := requesthandler.NewMockRequestHandler(mc)
		h := &serviceHandler{reqHandler: mockReq}
		ctx := context.Background()

		readErr := cerrors.NotFound(commonoutline.ServiceNameRouteManager, "NOT_FOUND", "gone")
		mockReq.EXPECT().RouteV1ProviderGet(ctx, testDiagProviderID).Return(&rmprovider.Provider{}, nil)
		mockReq.EXPECT().RouteV1ProviderDiagnosisGet(ctx, testDiagProviderID, testDiagDiagnosisID).Return(nil, readErr)

		_, err := h.ProviderDiagnosisStepPcapGet(ctx, diagAgent(amagent.PermissionProjectSuperAdmin), testDiagProviderID, testDiagDiagnosisID, rmdiagnosis.StepSignalOptions)
		if !errors.Is(err, readErr) {
			t.Errorf("Wrong match. got: %v", err)
		}
	})
}

func Test_ProviderDiagnosisStepPcapGet_accessDenied(t *testing.T) {
	tests := []struct {
		name   string
		agent  *auth.AuthIdentity
		expect error
	}{
		{"no permission", diagAgent(amagent.PermissionCustomerAdmin), serviceerrors.ErrPermissionDenied},
		{"direct access", auth.NewDirectIdentity(&auth.DirectScope{CustomerID: testDiagCustomerID}), serviceerrors.ErrDirectAccessNotSupported},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			// no request handler call is expected: gomock fails on any.
			h := &serviceHandler{reqHandler: requesthandler.NewMockRequestHandler(mc)}

			_, err := h.ProviderDiagnosisStepPcapGet(context.Background(), tt.agent, testDiagProviderID, testDiagDiagnosisID, rmdiagnosis.StepSignalOptions)
			if !errors.Is(err, tt.expect) {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, err)
			}
		})
	}
}

func Test_ProviderDiagnosisStepPcapGet_calls(t *testing.T) {
	created := testPcapStart.Add(-time.Minute)
	hangup := testPcapStart.Add(time.Minute)
	updated := testPcapStart.Add(30 * time.Second)
	deleted := testPcapStart

	callOK := func() *cmcall.Call {
		c := &cmcall.Call{ChannelID: testPcapChannelID, TMCreate: &created, TMHangup: &hangup}
		c.ID = testPcapCallID
		return c
	}
	channelOK := func() *cmchannel.Channel { return &cmchannel.Channel{SIPCallID: "sip-call-id-1"} }

	observe := []rmdiagnosis.Step{testProbeStep(rmdiagnosis.StepInboundObserve, rmdiagnosis.StepStatusPass, map[string]any{rmdiagnosis.EvArrived: true, rmdiagnosis.EvCallID: testPcapCallID.String()})}
	realCall := func(status rmdiagnosis.StepStatus, ev map[string]any) []rmdiagnosis.Step {
		return []rmdiagnosis.Step{
			testProbeStep(rmdiagnosis.StepRealCallConnect, status, ev),
			testProbeStep(rmdiagnosis.StepRealCallDTMF, rmdiagnosis.StepStatusPass, nil),
			testProbeStep(rmdiagnosis.StepRealCallMedia, rmdiagnosis.StepStatusPass, nil),
		}
	}
	withCallID := map[string]any{rmdiagnosis.EvCallID: testPcapCallID.String()}

	tests := []struct {
		name  string
		steps []rmdiagnosis.Step
		step  string
		setup func(m *requesthandler.MockRequestHandler)

		expectReason string
		expectErr    error
		expectData   []byte
	}{
		{
			name:  "observe: the SIP Call-ID of the call and its time",
			steps: observe,
			step:  rmdiagnosis.StepInboundObserve,
			setup: func(m *requesthandler.MockRequestHandler) {
				m.EXPECT().CallV1CallGet(gomock.Any(), testPcapCallID).Return(callOK(), nil)
				m.EXPECT().CallV1ChannelGet(gomock.Any(), testPcapChannelID).Return(channelOK(), nil)
				m.EXPECT().TimelineV1SIPPcapGet(gomock.Any(), testPcapCallID, "sip-call-id-1", created.Format(time.RFC3339), hangup.Format(time.RFC3339)).Return(leFile(100, 2), nil)
			},
			expectData: leFile(100, 2),
		},
		{
			name:  "real call media uses the call id of connect",
			steps: realCall(rmdiagnosis.StepStatusPass, withCallID),
			step:  rmdiagnosis.StepRealCallMedia,
			setup: func(m *requesthandler.MockRequestHandler) {
				m.EXPECT().CallV1CallGet(gomock.Any(), testPcapCallID).Return(callOK(), nil)
				m.EXPECT().CallV1ChannelGet(gomock.Any(), testPcapChannelID).Return(channelOK(), nil)
				m.EXPECT().TimelineV1SIPPcapGet(gomock.Any(), testPcapCallID, "sip-call-id-1", gomock.Any(), gomock.Any()).Return(leFile(100, 1), nil)
			},
			expectData: leFile(100, 1),
		},
		{
			name:  "real call dtmf with the update time when there is no hangup time",
			steps: realCall(rmdiagnosis.StepStatusPass, withCallID),
			step:  rmdiagnosis.StepRealCallDTMF,
			setup: func(m *requesthandler.MockRequestHandler) {
				c := callOK()
				c.TMHangup = nil
				c.TMUpdate = &updated
				m.EXPECT().CallV1CallGet(gomock.Any(), testPcapCallID).Return(c, nil)
				m.EXPECT().CallV1ChannelGet(gomock.Any(), testPcapChannelID).Return(channelOK(), nil)
				m.EXPECT().TimelineV1SIPPcapGet(gomock.Any(), testPcapCallID, "sip-call-id-1", created.Format(time.RFC3339), updated.Format(time.RFC3339)).Return(leFile(100, 1), nil)
			},
			expectData: leFile(100, 1),
		},
		{
			name:         "real call that stored no call id",
			steps:        realCall(rmdiagnosis.StepStatusSkipped, nil),
			step:         rmdiagnosis.StepRealCallConnect,
			expectReason: reasonPcapNoSIPCallID,
		},
		{
			name:         "observe that did not arrive",
			steps:        []rmdiagnosis.Step{testProbeStep(rmdiagnosis.StepInboundObserve, rmdiagnosis.StepStatusFail, map[string]any{rmdiagnosis.EvArrived: false})},
			step:         rmdiagnosis.StepInboundObserve,
			expectReason: reasonPcapNoSIPCallID,
		},
		{
			name:         "a call id that is not a uuid",
			steps:        []rmdiagnosis.Step{testProbeStep(rmdiagnosis.StepInboundObserve, rmdiagnosis.StepStatusPass, map[string]any{rmdiagnosis.EvCallID: "xyz"})},
			step:         rmdiagnosis.StepInboundObserve,
			expectReason: reasonPcapNoSIPCallID,
		},
		{
			name:         "a running real call connect",
			steps:        realCall(rmdiagnosis.StepStatusRunning, withCallID),
			step:         rmdiagnosis.StepRealCallConnect,
			expectReason: reasonStepRunning,
		},
		{
			name:  "the call is gone",
			steps: observe,
			step:  rmdiagnosis.StepInboundObserve,
			setup: func(m *requesthandler.MockRequestHandler) {
				m.EXPECT().CallV1CallGet(gomock.Any(), testPcapCallID).Return(nil, fmt.Errorf("get: %w", requesthandler.ErrNotFound))
			},
			expectReason: reasonPcapNoSIPCallID,
		},
		{
			name:  "the call is gone (typed)",
			steps: observe,
			step:  rmdiagnosis.StepInboundObserve,
			setup: func(m *requesthandler.MockRequestHandler) {
				m.EXPECT().CallV1CallGet(gomock.Any(), testPcapCallID).Return(nil, cerrors.NotFound(commonoutline.ServiceNameCallManager, "NOT_FOUND", "gone"))
			},
			expectReason: reasonPcapNoSIPCallID,
		},
		{
			name:  "the call cannot be read",
			steps: observe,
			step:  rmdiagnosis.StepInboundObserve,
			setup: func(m *requesthandler.MockRequestHandler) {
				m.EXPECT().CallV1CallGet(gomock.Any(), testPcapCallID).Return(nil, errors.New("timeout"))
			},
			expectErr: serviceerrors.ErrServiceUnavailable,
		},
		{
			name:  "a deleted call",
			steps: observe,
			step:  rmdiagnosis.StepInboundObserve,
			setup: func(m *requesthandler.MockRequestHandler) {
				c := callOK()
				c.TMDelete = &deleted
				m.EXPECT().CallV1CallGet(gomock.Any(), testPcapCallID).Return(c, nil)
			},
			expectReason: reasonPcapNoSIPCallID,
		},
		{
			name:  "a call without a channel",
			steps: observe,
			step:  rmdiagnosis.StepInboundObserve,
			setup: func(m *requesthandler.MockRequestHandler) {
				c := callOK()
				c.ChannelID = ""
				m.EXPECT().CallV1CallGet(gomock.Any(), testPcapCallID).Return(c, nil)
			},
			expectReason: reasonPcapNoSIPCallID,
		},
		{
			name:  "the channel is gone",
			steps: observe,
			step:  rmdiagnosis.StepInboundObserve,
			setup: func(m *requesthandler.MockRequestHandler) {
				m.EXPECT().CallV1CallGet(gomock.Any(), testPcapCallID).Return(callOK(), nil)
				m.EXPECT().CallV1ChannelGet(gomock.Any(), testPcapChannelID).Return(nil, requesthandler.ErrNotFound)
			},
			expectReason: reasonPcapNoSIPCallID,
		},
		{
			name:  "the channel cannot be read",
			steps: observe,
			step:  rmdiagnosis.StepInboundObserve,
			setup: func(m *requesthandler.MockRequestHandler) {
				m.EXPECT().CallV1CallGet(gomock.Any(), testPcapCallID).Return(callOK(), nil)
				m.EXPECT().CallV1ChannelGet(gomock.Any(), testPcapChannelID).Return(nil, errors.New("timeout"))
			},
			expectErr: serviceerrors.ErrServiceUnavailable,
		},
		{
			name:  "the channel has no SIP Call-ID",
			steps: observe,
			step:  rmdiagnosis.StepInboundObserve,
			setup: func(m *requesthandler.MockRequestHandler) {
				m.EXPECT().CallV1CallGet(gomock.Any(), testPcapCallID).Return(callOK(), nil)
				m.EXPECT().CallV1ChannelGet(gomock.Any(), testPcapChannelID).Return(&cmchannel.Channel{}, nil)
			},
			expectReason: reasonPcapNoSIPCallID,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockReq := requesthandler.NewMockRequestHandler(mc)
			h := &serviceHandler{reqHandler: mockReq}
			ctx := context.Background()

			diag := testDiagnosisFromJSON(t, tt.steps)
			mockReq.EXPECT().RouteV1ProviderGet(ctx, testDiagProviderID).Return(&rmprovider.Provider{}, nil)
			mockReq.EXPECT().RouteV1ProviderDiagnosisGet(ctx, testDiagProviderID, testDiagDiagnosisID).Return(diag, nil)
			if tt.setup != nil {
				tt.setup(mockReq)
			}

			got, err := h.ProviderDiagnosisStepPcapGet(ctx, diagAgent(amagent.PermissionProjectSuperAdmin), testDiagProviderID, testDiagDiagnosisID, tt.step)
			checkPcapResult(t, got, err, tt.expectData, tt.expectReason, tt.expectErr)
		})
	}
}

func Test_pcapConcat(t *testing.T) {
	be := binary.BigEndian

	tests := []struct {
		name   string
		files  [][]byte
		expect []byte
		err    string
	}{
		{"one file is returned as it is", [][]byte{leFile(100, 2)}, leFile(100, 2), ""},
		{"little endian microseconds", [][]byte{leFile(256, 1), leFile(65536, 1)}, append(leFile(65536, 1), leFile(0, 1)[pcapHeaderLen:]...), ""},
		{
			"big endian microseconds, the snap length is written in big endian",
			[][]byte{testPcapFile(be, 0xa1b2c3d4, 1, 65536, 1), testPcapFile(be, 0xa1b2c3d4, 1, 256, 1)},
			append(testPcapFile(be, 0xa1b2c3d4, 1, 65536, 1), testPcapFile(be, 0xa1b2c3d4, 1, 0, 1)[pcapHeaderLen:]...),
			"",
		},
		{
			"little endian nanoseconds",
			[][]byte{testPcapFile(binary.LittleEndian, 0xa1b23c4d, 1, 256, 1), testPcapFile(binary.LittleEndian, 0xa1b23c4d, 1, 65536, 1)},
			append(testPcapFile(binary.LittleEndian, 0xa1b23c4d, 1, 65536, 1), testPcapFile(binary.LittleEndian, 0xa1b23c4d, 1, 0, 1)[pcapHeaderLen:]...),
			"",
		},
		{
			"big endian nanoseconds",
			[][]byte{testPcapFile(be, 0xa1b23c4d, 1, 256, 1), testPcapFile(be, 0xa1b23c4d, 1, 65536, 1)},
			append(testPcapFile(be, 0xa1b23c4d, 1, 65536, 1), testPcapFile(be, 0xa1b23c4d, 1, 0, 1)[pcapHeaderLen:]...),
			"",
		},
		{"another byte order", [][]byte{leFile(100, 1), testPcapFile(be, 0xa1b2c3d4, 1, 100, 1)}, nil, "another magic"},
		{"another time resolution", [][]byte{leFile(100, 1), testPcapFile(binary.LittleEndian, 0xa1b23c4d, 1, 100, 1)}, nil, "another magic"},
		{"another link type", [][]byte{leFile(100, 1), testPcapFile(binary.LittleEndian, 0xa1b2c3d4, 113, 100, 1)}, nil, "another link type"},
		{"a file with an unknown magic", [][]byte{leFile(100, 1), append([]byte{9, 9, 9, 9}, leFile(100, 1)[4:]...)}, nil, "not a classic pcap"},
		{"a short file", [][]byte{leFile(100, 1), {1, 2, 3}}, nil, "not a classic pcap"},
		{"the first file is not a pcap", [][]byte{[]byte("hello")}, nil, "not a classic pcap"},
		{"no file", nil, nil, "no pcap file"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// the input is not changed
			before := make([][]byte, len(tt.files))
			for i, f := range tt.files {
				before[i] = append([]byte{}, f...)
			}

			got, err := pcapConcat(tt.files)
			if tt.err != "" {
				if err == nil || !strings.Contains(err.Error(), tt.err) {
					t.Fatalf("Wrong match. expect: %s, got: %v", tt.err, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if !bytes.Equal(got, tt.expect) {
				t.Errorf("Wrong match.\nexpect: %x\ngot:    %x", tt.expect, got)
			}
			for i, f := range tt.files {
				if !bytes.Equal(f, before[i]) {
					t.Errorf("the input file %d was changed", i)
				}
			}
		})
	}
}

func Test_pcapIsEmpty(t *testing.T) {
	tests := []struct {
		name   string
		data   []byte
		empty  bool
		expErr bool
	}{
		{"nil", nil, true, false},
		{"zero bytes", []byte{}, true, false},
		{"a header alone", leFile(100, 0), true, false},
		{"a header alone, big endian nanoseconds", testPcapFile(binary.BigEndian, 0xa1b23c4d, 1, 100, 0), true, false},
		{"with a packet", leFile(100, 1), false, false},
		{"one byte", []byte{1}, false, true},
		{"23 bytes", leFile(100, 0)[:23], false, true},
		{"24 bytes with an unknown magic", make([]byte, 24), false, true},
		{"longer with an unknown magic", append(make([]byte, 24), 1, 2, 3), false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			empty, err := pcapIsEmpty(tt.data)
			if (err != nil) != tt.expErr || empty != tt.empty {
				t.Errorf("Wrong match. expect empty: %v err: %v, got empty: %v err: %v", tt.empty, tt.expErr, empty, err)
			}
		})
	}
}

func Test_probeSIPCallIDs(t *testing.T) {
	tests := []struct {
		name   string
		in     any
		expect []string
		ok     bool
	}{
		{"nil", nil, nil, true},
		{"strings", []string{testPcapProbeID1}, []string{testPcapProbeID1}, true},
		{"any of strings (json)", []any{testPcapProbeID1, testPcapProbeID2}, []string{testPcapProbeID1, testPcapProbeID2}, true},
		{"empty list", []any{}, nil, true},
		{"eight", []string{testPcapProbeID1, testPcapProbeID1, testPcapProbeID1, testPcapProbeID1, testPcapProbeID1, testPcapProbeID1, testPcapProbeID1, testPcapProbeID1}, []string{testPcapProbeID1, testPcapProbeID1, testPcapProbeID1, testPcapProbeID1, testPcapProbeID1, testPcapProbeID1, testPcapProbeID1, testPcapProbeID1}, true},
		{"nine", []string{testPcapProbeID1, testPcapProbeID1, testPcapProbeID1, testPcapProbeID1, testPcapProbeID1, testPcapProbeID1, testPcapProbeID1, testPcapProbeID1, testPcapProbeID1}, nil, false},
		{"a number in the list", []any{testPcapProbeID1, 3}, nil, false},
		{"a string", testPcapProbeID1, nil, false},
		{"upper case", []string{"VPROBE-0123456789ABCDEF0123456789ABCDEF"}, nil, false},
		{"too short", []string{"vprobe-0123"}, nil, false},
		{"a suffix", []string{testPcapProbeID1 + "x"}, nil, false},
		{"a newline", []string{testPcapProbeID1 + "\n"}, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := probeSIPCallIDs(tt.in)
			if ok != tt.ok || len(got) != len(tt.expect) {
				t.Fatalf("Wrong match. expect: %v %v, got: %v %v", tt.expect, tt.ok, got, ok)
			}
			for i := range got {
				if got[i] != tt.expect[i] {
					t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, got)
				}
			}
		})
	}
}

func Test_isNotFoundError(t *testing.T) {
	if !isNotFoundError(requesthandler.ErrNotFound) || !isNotFoundError(fmt.Errorf("x: %w", requesthandler.ErrNotFound)) {
		t.Errorf("the bare not found must match")
	}
	if !isNotFoundError(cerrors.NotFound(commonoutline.ServiceNameCallManager, "NOT_FOUND", "m")) {
		t.Errorf("the typed not found must match")
	}
	if isNotFoundError(errors.New("timeout")) || isNotFoundError(cerrors.Unavailable(commonoutline.ServiceNameCallManager, "X", "m")) || isNotFoundError(nil) {
		t.Errorf("other errors must not match")
	}
}

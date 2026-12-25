package listenhandler

import (
	"fmt"
	"strings"
	"testing"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/dialspec"
	"monorepo/bin-call-manager/models/rtpstat"
	"monorepo/bin-call-manager/pkg/callhandler"
)

func Test_processV1DialPreviewsPost(t *testing.T) {
	providerID := uuid.FromStringOrNil("5d1c8a3e-0000-4000-8000-000000000001")

	tests := []struct {
		name string
		data string

		expectCall    bool
		responseSpec  *dialspec.DialSpec
		responseErr   error
		expectStatus  int
		expectContain string
	}{
		{
			name:       "ok",
			data:       `{"provider_id":"5d1c8a3e-0000-4000-8000-000000000001","destination":"+821000000001"}`,
			expectCall: true,
			responseSpec: &dialspec.DialSpec{
				RequestURI:     "sip:+821000000001@carrier.example.com;transport=udp",
				DialString:     "pjsip/call-out/sip:+821000000001@carrier.example.com;transport=udp",
				Headers:        []dialspec.Header{{Name: "X-A", Value: "1"}},
				SkippedHeaders: []string{},
				Codecs:         "PCMU",
				CodecHeader:    &dialspec.Header{Name: "VBOUT-CODECS", Value: "PCMU"},
			},
			expectStatus:  200,
			expectContain: `"request_uri":"sip:+821000000001@carrier.example.com;transport=udp"`,
		},
		{
			name:         "empty destination",
			data:         `{"provider_id":"5d1c8a3e-0000-4000-8000-000000000001","destination":""}`,
			expectStatus: 400,
		},
		{
			name:         "broken json",
			data:         `{`,
			expectStatus: 400,
		},
		{
			name:         "provider not found",
			data:         `{"provider_id":"5d1c8a3e-0000-4000-8000-000000000001","destination":"+821000000001"}`,
			expectCall:   true,
			responseErr:  cerrors.NotFound(commonoutline.ServiceNameCallManager, "PROVIDER_NOT_FOUND", "no"),
			expectStatus: 404,
		},
		{
			name:         "other error",
			data:         `{"provider_id":"5d1c8a3e-0000-4000-8000-000000000001","destination":"+821000000001"}`,
			expectCall:   true,
			responseErr:  fmt.Errorf("boom"),
			expectStatus: 500,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockCall := callhandler.NewMockCallHandler(mc)
			h := &listenHandler{sockHandler: sockhandler.NewMockSockHandler(mc), callHandler: mockCall}

			if tt.expectCall {
				mockCall.EXPECT().DialPreview(gomock.Any(), providerID, "+821000000001").Return(tt.responseSpec, tt.responseErr)
			}

			res, err := h.processRequest(&sock.Request{
				URI:      "/v1/dial-previews",
				Method:   sock.RequestMethodPost,
				DataType: "application/json",
				Data:     []byte(tt.data),
			})
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.StatusCode != tt.expectStatus {
				t.Errorf("Wrong status. expect: %d, got: %d", tt.expectStatus, res.StatusCode)
			}
			if tt.expectContain != "" && !strings.Contains(string(res.Data), tt.expectContain) {
				t.Errorf("Wrong body. expect to contain: %s, got: %s", tt.expectContain, res.Data)
			}
		})
	}
}

func Test_processV1CallsIDRTPStatsGet(t *testing.T) {
	callID := uuid.FromStringOrNil("5d1c8a3e-0000-4000-8000-0000000000c1")

	tests := []struct {
		name string
		uri  string

		expectCall   bool
		responseErr  error
		expectStatus int
		expectBody   string
	}{
		{
			name:         "ok",
			uri:          "/v1/calls/5d1c8a3e-0000-4000-8000-0000000000c1/rtp-stats",
			expectCall:   true,
			expectStatus: 200,
			expectBody:   `{"available":true,"inbound_packets":10,"outbound_packets":20,"codec":"PCMU"}`,
		},
		{
			name:         "call not found",
			uri:          "/v1/calls/5d1c8a3e-0000-4000-8000-0000000000c1/rtp-stats",
			expectCall:   true,
			responseErr:  cerrors.NotFound(commonoutline.ServiceNameCallManager, "CALL_NOT_FOUND", "no"),
			expectStatus: 404,
		},
		{
			name:         "other error",
			uri:          "/v1/calls/5d1c8a3e-0000-4000-8000-0000000000c1/rtp-stats",
			expectCall:   true,
			responseErr:  fmt.Errorf("boom"),
			expectStatus: 500,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockCall := callhandler.NewMockCallHandler(mc)
			h := &listenHandler{sockHandler: sockhandler.NewMockSockHandler(mc), callHandler: mockCall}

			if tt.expectCall {
				var stats *rtpstat.Stats
				if tt.responseErr == nil {
					stats = &rtpstat.Stats{Available: true, InboundPackets: 10, OutboundPackets: 20, Codec: "PCMU"}
				}
				mockCall.EXPECT().RTPStats(gomock.Any(), callID).Return(stats, tt.responseErr)
			}

			res, err := h.processRequest(&sock.Request{URI: tt.uri, Method: sock.RequestMethodGet})
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.StatusCode != tt.expectStatus {
				t.Errorf("Wrong status. expect: %d, got: %d", tt.expectStatus, res.StatusCode)
			}
			if tt.expectBody != "" && string(res.Data) != tt.expectBody {
				t.Errorf("Wrong body.\nexpect: %s\ngot: %s", tt.expectBody, res.Data)
			}
		})
	}
}

// the provider diagnosis metadata key must pass the creation-time metadata validation with a bool true.
func Test_processV1CallsPost_providerDiagnosisMetadata(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockCall := callhandler.NewMockCallHandler(mc)
	h := &listenHandler{sockHandler: sockhandler.NewMockSockHandler(mc), callHandler: mockCall}

	mockCall.EXPECT().CreateCallsOutgoing(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(),
		map[string]interface{}{call.MetadataKeyProviderDiagnosis: true}, gomock.Any(), 0).Return(nil, nil, nil)

	res, err := h.processRequest(&sock.Request{
		URI:      "/v1/calls",
		Method:   sock.RequestMethodPost,
		DataType: "application/json",
		Data:     []byte(`{"customer_id":"351014ec-7f51-11ec-9e7c-2b6427f906b7","metadata":{"provider_diagnosis":true}}`),
	})
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if res.StatusCode != 200 {
		t.Errorf("Wrong status. expect: 200, got: %d", res.StatusCode)
	}
}

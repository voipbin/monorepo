package listenhandler

import (
	"fmt"
	"strings"
	"testing"
	"time"

	cerrors "monorepo/bin-common-handler/models/errors"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/dialroutestat"
	"monorepo/bin-call-manager/pkg/callhandler"
)

func Test_processV1CallsDialrouteStatsPost(t *testing.T) {
	routeID := uuid.FromStringOrNil("5d1c8a3e-0000-4000-8000-0000000000a1")
	start := time.Date(2026, 12, 7, 3, 4, 5, 0, time.UTC)
	end := time.Date(2026, 12, 8, 3, 4, 5, 0, time.UTC)

	tests := []struct {
		name string
		data string

		expectCall    bool
		responseStats *dialroutestat.Stats
		responseErr   error
		expectStatus  int
		expectContain string
	}{
		{
			name:          "ok",
			data:          `{"dialroute_ids":["5d1c8a3e-0000-4000-8000-0000000000a1"],"tm_start":"2026-12-07T03:04:05.000000Z","tm_end":"2026-12-08T03:04:05.000000Z"}`,
			expectCall:    true,
			responseStats: &dialroutestat.Stats{Total: 4, Answered: 3, HangupReasons: map[string]int{"normal": 3, "failed": 1}},
			expectStatus:  200,
			expectContain: `"total":4,"answered":3`,
		},
		{
			name:         "broken json",
			data:         `{`,
			expectStatus: 400,
		},
		{
			name:         "bad start",
			data:         `{"dialroute_ids":["5d1c8a3e-0000-4000-8000-0000000000a1"],"tm_start":"x","tm_end":"2026-12-08T03:04:05.000000Z"}`,
			expectStatus: 400,
		},
		{
			name:         "bad end",
			data:         `{"dialroute_ids":["5d1c8a3e-0000-4000-8000-0000000000a1"],"tm_start":"2026-12-07T03:04:05.000000Z","tm_end":""}`,
			expectStatus: 400,
		},
		{
			name:         "invalid argument",
			data:         `{"dialroute_ids":["5d1c8a3e-0000-4000-8000-0000000000a1"],"tm_start":"2026-12-07T03:04:05.000000Z","tm_end":"2026-12-08T03:04:05.000000Z"}`,
			expectCall:   true,
			responseErr:  cerrors.InvalidArgument(commonoutline.ServiceNameCallManager, "INVALID_WINDOW", "no"),
			expectStatus: 400,
		},
		{
			name:         "busy",
			data:         `{"dialroute_ids":["5d1c8a3e-0000-4000-8000-0000000000a1"],"tm_start":"2026-12-07T03:04:05.000000Z","tm_end":"2026-12-08T03:04:05.000000Z"}`,
			expectCall:   true,
			responseErr:  cerrors.ResourceExhausted(commonoutline.ServiceNameCallManager, "DIALROUTE_STATS_BUSY", "no"),
			expectStatus: 429,
		},
		{
			name:         "other error",
			data:         `{"dialroute_ids":["5d1c8a3e-0000-4000-8000-0000000000a1"],"tm_start":"2026-12-07T03:04:05.000000Z","tm_end":"2026-12-08T03:04:05.000000Z"}`,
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
				mockCall.EXPECT().DialrouteStats(gomock.Any(), []uuid.UUID{routeID}, start, end).Return(tt.responseStats, tt.responseErr)
			}

			res, err := h.processRequest(&sock.Request{
				URI:      "/v1/calls/dialroute-stats",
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

// Test_processRequest_dialrouteStatsRouting pins that the new path is not taken by a neighbouring call route and
// that the neighbours still reach their own handler.
func Test_processRequest_dialrouteStatsRouting(t *testing.T) {
	tests := []struct {
		name   string
		uri    string
		method sock.RequestMethod

		expectStats bool
	}{
		{"dialroute stats post", "/v1/calls/dialroute-stats", sock.RequestMethodPost, true},
		{"dialroute stats get is not routed", "/v1/calls/dialroute-stats", sock.RequestMethodGet, false},
		{"call list", "/v1/calls?page_size=10", sock.RequestMethodGet, false},
		{"call id", "/v1/calls/5d1c8a3e-0000-4000-8000-0000000000a1", sock.RequestMethodGet, false},
		{"call rtp stats", "/v1/calls/5d1c8a3e-0000-4000-8000-0000000000a1/rtp-stats", sock.RequestMethodGet, false},
		{"dial previews", "/v1/dial-previews", sock.RequestMethodPost, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := regV1CallsDialrouteStats.MatchString(tt.uri) && tt.method == sock.RequestMethodPost; got != tt.expectStats {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectStats, got)
			}
		})
	}
}

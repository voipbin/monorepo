package listenhandler

import (
	"context"
	"testing"

	"monorepo/bin-common-handler/models/sock"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-webchat-manager/models/widget"
)

func Test_processV1WidgetsPost_runMessageFlowAfterSessionFlow(t *testing.T) {
	flowSession := "22222222-aaaa-bbbb-cccc-000000000001"
	flowMessage := "22222222-aaaa-bbbb-cccc-000000000002"

	tests := []struct {
		name   string
		extra  string
		expect bool
	}{
		{"true", `,"run_message_flow_after_session_flow":true`, true},
		{"false", `,"run_message_flow_after_session_flow":false`, false},
		{"omitted", ``, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, m := newTestHandler(mc)
			expect := testWidget(testIDWidget)

			m.widget.EXPECT().Create(
				gomock.Any(),
				uuid.FromStringOrNil(testIDCust),
				"test widget",
				uuid.FromStringOrNil(flowSession),
				uuid.FromStringOrNil(flowMessage),
				600,
				tt.expect,
				(*widget.ThemeConfig)(nil),
			).Return(expect, nil)

			data := `{"customer_id":"` + testIDCust + `","name":"test widget","session_flow_id":"` + flowSession +
				`","message_flow_id":"` + flowMessage + `","session_idle_timeout":600` + tt.extra + `}`
			res, err := h.processV1WidgetsPost(context.Background(), newTestRequest(sock.RequestMethodPost, "/v1/widgets", data))
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			assertWidgetBody(t, res, expect)
		})
	}
}

func Test_processV1WidgetsIDPut_runMessageFlowAfterSessionFlow(t *testing.T) {
	uri := "/v1/widgets/" + testIDWidget
	flowSession := "22222222-aaaa-bbbb-cccc-000000000001"
	flowMessage := "22222222-aaaa-bbbb-cccc-000000000002"
	vTrue, vFalse := true, false

	tests := []struct {
		name   string
		extra  string
		expect *bool
	}{
		{"true", `,"run_message_flow_after_session_flow":true`, &vTrue},
		{"false", `,"run_message_flow_after_session_flow":false`, &vFalse},
		{"omitted", ``, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			h, m := newTestHandler(mc)
			expect := testWidget(testIDWidget)

			// gomock.Eq (reflect.DeepEqual) dereferences pointers, so
			// &true/&false/nil are distinguished exactly.
			m.widget.EXPECT().UpdateBasicInfo(
				gomock.Any(),
				uuid.FromStringOrNil(testIDWidget),
				"renamed",
				uuid.FromStringOrNil(flowSession),
				uuid.FromStringOrNil(flowMessage),
				900,
				tt.expect,
				(*widget.ThemeConfig)(nil),
			).Return(expect, nil)

			data := `{"name":"renamed","session_flow_id":"` + flowSession + `","message_flow_id":"` + flowMessage +
				`","session_idle_timeout":900` + tt.extra + `}`
			res, err := h.processV1WidgetsIDPut(context.Background(), newTestRequest(sock.RequestMethodPut, uri, data))
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			assertWidgetBody(t, res, expect)
		})
	}
}

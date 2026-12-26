package listenhandler

import (
	"testing"

	commonaddress "monorepo/bin-common-handler/models/address"
	"monorepo/bin-common-handler/models/sock"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/groupcall"
	"monorepo/bin-call-manager/pkg/callhandler"
	"monorepo/bin-call-manager/pkg/groupcallhandler"
)

// Test_processRequest_dialTimeout: the wire dial_timeout reaches the handler of each create endpoint.
func Test_processRequest_dialTimeout(t *testing.T) {
	tests := []struct {
		name  string
		uri   string
		data  string
		setup func(c *callhandler.MockCallHandler, g *groupcallhandler.MockGroupcallHandler)
	}{
		{
			name: "calls",
			uri:  "/v1/calls",
			data: `{"destinations":[{"type":"tel","target":"+821100000001"}],"dial_timeout":30500}`,
			setup: func(c *callhandler.MockCallHandler, _ *groupcallhandler.MockGroupcallHandler) {
				c.EXPECT().CreateCallsOutgoing(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), false, false, "", gomock.Any(), gomock.Any(), 30500).Return([]*call.Call{}, []*groupcall.Groupcall{}, nil)
			},
		},
		{
			name: "calls with id",
			uri:  "/v1/calls/9a1b2c3d-0000-4000-8000-000000001847",
			data: `{"destination":{"type":"tel","target":"+821100000001"},"dial_timeout":30500}`,
			setup: func(c *callhandler.MockCallHandler, _ *groupcallhandler.MockGroupcallHandler) {
				c.EXPECT().CreateCallOutgoing(gomock.Any(), uuid.FromStringOrNil("9a1b2c3d-0000-4000-8000-000000001847"), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), commonaddress.Address{Type: commonaddress.TypeTel, Target: "+821100000001"}, false, false, "", gomock.Any(), gomock.Any(), 30500).Return(&call.Call{}, nil)
			},
		},
		{
			name: "groupcalls",
			uri:  "/v1/groupcalls",
			data: `{"destinations":[{"type":"tel","target":"+821100000001"}],"dial_timeout":30500}`,
			setup: func(_ *callhandler.MockCallHandler, g *groupcallhandler.MockGroupcallHandler) {
				g.EXPECT().Start(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), "", gomock.Any(), 30500).Return(&groupcall.Groupcall{}, nil)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockCall := callhandler.NewMockCallHandler(mc)
			mockGroupcall := groupcallhandler.NewMockGroupcallHandler(mc)
			h := &listenHandler{
				callHandler:      mockCall,
				groupcallHandler: mockGroupcall,
			}
			tt.setup(mockCall, mockGroupcall)

			res, err := h.processRequest(&sock.Request{URI: tt.uri, Method: sock.RequestMethodPost, DataType: "application/json", Data: []byte(tt.data)})
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if res.StatusCode != 200 {
				t.Errorf("Wrong status code. res: %v", res)
			}
		})
	}
}

package requesthandler

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	cmcall "monorepo/bin-call-manager/models/call"
	"monorepo/bin-call-manager/models/externalmedia"
	cmgroupcall "monorepo/bin-call-manager/models/groupcall"
	cmrecording "monorepo/bin-call-manager/models/recording"
	cmrequest "monorepo/bin-call-manager/pkg/listenhandler/models/request"
	commonidentity "monorepo/bin-common-handler/models/identity"
	fmaction "monorepo/bin-flow-manager/models/action"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/models/address"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"
)

func Test_CallV1CallHealth(t *testing.T) {

	tests := []struct {
		name string

		callID     uuid.UUID
		delay      int
		retryCount int

		expectTarget  string
		expectRequest *sock.Request
		response      *sock.Response
	}{
		{
			"normal",

			uuid.FromStringOrNil("5bfcdcd6-4c6e-11ec-bed9-8fe4c0fdf5ba"),
			0,
			3,

			"bin-manager.call-manager.request",
			&sock.Request{
				URI:      "/v1/calls/5bfcdcd6-4c6e-11ec-bed9-8fe4c0fdf5ba/health-check",
				Method:   sock.RequestMethodPost,
				DataType: "application/json",
				Data:     []byte(`{"retry_count":3}`),
			},
			&sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()
			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectTarget, tt.expectRequest).Return(tt.response, nil)

			err := reqHandler.CallV1CallHealth(ctx, tt.callID, tt.delay, tt.retryCount)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_CallV1CallActionTimeout(t *testing.T) {

	tests := []struct {
		name string

		callID uuid.UUID
		delay  int
		action *fmaction.Action

		expectTarget  string
		expectRequest *sock.Request
		response      *sock.Response
	}{
		{
			"normal",

			uuid.FromStringOrNil("c8ab1794-4c6e-11ec-86bc-773d32f65e3b"),
			0,
			&fmaction.Action{
				ID:        uuid.FromStringOrNil("eccec152-4c6e-11ec-bb47-d343ee142464"),
				Type:      fmaction.TypeAnswer,
				TMExecute: func() *time.Time { t := time.Date(2020, 9, 20, 3, 23, 20, 123456789, time.UTC); return &t }(),
			},

			"bin-manager.call-manager.request",
			&sock.Request{
				URI:      "/v1/calls/c8ab1794-4c6e-11ec-86bc-773d32f65e3b/action-timeout",
				Method:   sock.RequestMethodPost,
				DataType: "application/json",
				Data:     []byte(`{"action_id":"eccec152-4c6e-11ec-bb47-d343ee142464","action_type":"answer","tm_execute":"2020-09-20T03:23:20.123456789Z"}`),
			},
			&sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()
			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectTarget, tt.expectRequest).Return(tt.response, nil)

			err := reqHandler.CallV1CallActionTimeout(ctx, tt.callID, tt.delay, tt.action)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_CallV1CallActionNext(t *testing.T) {

	tests := []struct {
		name string

		callID uuid.UUID
		force  bool

		expectTarget  string
		expectRequest *sock.Request
		response      *sock.Response
	}{
		{
			"normal",

			uuid.FromStringOrNil("bee79b78-4c6f-11ec-a254-cb0b4d8d4c9c"),
			false,

			"bin-manager.call-manager.request",
			&sock.Request{
				URI:      "/v1/calls/bee79b78-4c6f-11ec-a254-cb0b4d8d4c9c/action-next",
				Method:   sock.RequestMethodPost,
				DataType: "application/json",
				Data:     []byte(`{"target_action_id":"00000000-0000-0000-0000-000000000000"}`),
			},
			&sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
			},
		},
		{
			"force",

			uuid.FromStringOrNil("bee79b78-4c6f-11ec-a254-cb0b4d8d4c9c"),
			true,

			"bin-manager.call-manager.request",
			&sock.Request{
				URI:      "/v1/calls/bee79b78-4c6f-11ec-a254-cb0b4d8d4c9c/action-next",
				Method:   sock.RequestMethodPost,
				DataType: "application/json",
				Data:     []byte(`{"force":true,"target_action_id":"00000000-0000-0000-0000-000000000000"}`),
			},
			&sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()
			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectTarget, tt.expectRequest).Return(tt.response, nil)

			err := reqHandler.CallV1CallActionNext(ctx, tt.callID, tt.force)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_CallV1CallsCreate(t *testing.T) {

	tests := []struct {
		name string

		customerID     uuid.UUID
		flowID         uuid.UUID
		masterCallID   uuid.UUID
		source         *address.Address
		destinations   []address.Address
		ealryExecution bool
		connect        bool
		metadata       map[string]interface{}

		response *sock.Response

		expectTarget        string
		expectRequest       *sock.Request
		expectResCalls      []*cmcall.Call
		expectResGroupcalls []*cmgroupcall.Groupcall
	}{
		{
			name: "normal",

			customerID:   uuid.FromStringOrNil("3a09efda-7f52-11ec-a775-cfd868cdc292"),
			flowID:       uuid.FromStringOrNil("0783c168-4c70-11ec-a613-bfcd98aaa6da"),
			masterCallID: uuid.FromStringOrNil("ecd7b104-8c97-11ec-895d-67294ed5a4d0"),
			source: &address.Address{
				Type:   address.TypeTel,
				Target: "+821021656521",
			},
			destinations: []address.Address{
				{
					Type:   address.TypeTel,
					Target: "+821021656522",
				},
			},
			ealryExecution: true,
			connect:        true,
			metadata:       nil,

			response: &sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
				Data:       []byte(`{"calls":[{"id":"fa0ddb32-25cd-11eb-a604-8b239b305055"}],"groupcalls":[{"id":"69b105a6-939b-4eb0-99a5-0efa5b3cd80e"}]}`),
			},

			expectTarget: "bin-manager.call-manager.request",
			expectRequest: &sock.Request{
				URI:      "/v1/calls",
				Method:   sock.RequestMethodPost,
				DataType: "application/json",
				Data:     []byte(`{"flow_id":"0783c168-4c70-11ec-a613-bfcd98aaa6da","customer_id":"3a09efda-7f52-11ec-a775-cfd868cdc292","master_call_id":"ecd7b104-8c97-11ec-895d-67294ed5a4d0","source":{"type":"tel","target":"+821021656521"},"destinations":[{"type":"tel","target":"+821021656522"}],"early_execution":true,"connect":true}`),
			},
			expectResCalls: []*cmcall.Call{
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("fa0ddb32-25cd-11eb-a604-8b239b305055"),
					},
				},
			},
			expectResGroupcalls: []*cmgroupcall.Groupcall{
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("69b105a6-939b-4eb0-99a5-0efa5b3cd80e"),
					},
				},
			},
		},
		{
			name: "with metadata route_provider_ids",

			customerID:   uuid.FromStringOrNil("3a09efda-7f52-11ec-a775-cfd868cdc292"),
			flowID:       uuid.FromStringOrNil("0783c168-4c70-11ec-a613-bfcd98aaa6da"),
			masterCallID: uuid.FromStringOrNil("ecd7b104-8c97-11ec-895d-67294ed5a4d0"),
			source: &address.Address{
				Type:   address.TypeTel,
				Target: "+821021656521",
			},
			destinations: []address.Address{
				{
					Type:   address.TypeTel,
					Target: "+821021656522",
				},
			},
			ealryExecution: true,
			connect:        true,
			metadata: map[string]interface{}{
				"route_provider_ids": []interface{}{"a1b2c3d4-e5f6-7890-abcd-ef1234567890"},
			},

			response: &sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
				Data:       []byte(`{"calls":[{"id":"fa0ddb32-25cd-11eb-a604-8b239b305055"}],"groupcalls":[{"id":"69b105a6-939b-4eb0-99a5-0efa5b3cd80e"}]}`),
			},

			expectTarget: "bin-manager.call-manager.request",
			expectRequest: &sock.Request{
				URI:      "/v1/calls",
				Method:   sock.RequestMethodPost,
				DataType: "application/json",
				Data:     []byte(`{"flow_id":"0783c168-4c70-11ec-a613-bfcd98aaa6da","customer_id":"3a09efda-7f52-11ec-a775-cfd868cdc292","master_call_id":"ecd7b104-8c97-11ec-895d-67294ed5a4d0","source":{"type":"tel","target":"+821021656521"},"destinations":[{"type":"tel","target":"+821021656522"}],"early_execution":true,"connect":true,"metadata":{"route_provider_ids":["a1b2c3d4-e5f6-7890-abcd-ef1234567890"]}}`),
			},
			expectResCalls: []*cmcall.Call{
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("fa0ddb32-25cd-11eb-a604-8b239b305055"),
					},
				},
			},
			expectResGroupcalls: []*cmgroupcall.Groupcall{
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("69b105a6-939b-4eb0-99a5-0efa5b3cd80e"),
					},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()
			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectTarget, tt.expectRequest).Return(tt.response, nil)

			resCalls, resGroupcalls, err := reqHandler.CallV1CallsCreate(ctx, tt.customerID, tt.flowID, tt.masterCallID, tt.source, tt.destinations, tt.ealryExecution, tt.connect, "", tt.metadata, nil, 0)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(resCalls, tt.expectResCalls) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v\n", tt.expectResCalls, resCalls)
			}
			if !reflect.DeepEqual(resGroupcalls, tt.expectResGroupcalls) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v\n", tt.expectResGroupcalls, resGroupcalls)
			}

		})
	}
}

func Test_CallV1CallCreateWithID(t *testing.T) {

	tests := []struct {
		name string

		callID         uuid.UUID
		customerID     uuid.UUID
		flowID         uuid.UUID
		activeflowID   uuid.UUID
		masterCallID   uuid.UUID
		groupcallID    uuid.UUID
		earlyExecution bool
		connect        bool
		metadata       map[string]interface{}

		source      *address.Address
		destination *address.Address

		expectTarget  string
		expectRequest *sock.Request
		response      *sock.Response
		expectRes     *cmcall.Call
	}{
		{
			name: "normal",

			callID:         uuid.FromStringOrNil("9dcdc9a0-4d1c-11ec-81cc-bf06212a283e"),
			customerID:     uuid.FromStringOrNil("45a4dbac-7f52-11ec-98a8-7f1e6d2fae52"),
			flowID:         uuid.FromStringOrNil("9f4b89b6-4d1c-11ec-a565-af220567858d"),
			activeflowID:   uuid.FromStringOrNil("0a5273c9-73ac-4590-87de-4c7f33da7614"),
			masterCallID:   uuid.FromStringOrNil("f993c284-8c97-11ec-aaa3-a76b1106d031"),
			groupcallID:    uuid.FromStringOrNil("8214ceaa-bbe0-11ed-9ae2-b72d8846362b"),
			earlyExecution: true,
			connect:        true,
			metadata:       nil,

			source: &address.Address{
				Type:   address.TypeTel,
				Target: "+821021656521",
			},
			destination: &address.Address{
				Type:   address.TypeTel,
				Target: "+821021656522",
			},

			expectTarget: "bin-manager.call-manager.request",
			expectRequest: &sock.Request{
				URI:      "/v1/calls/9dcdc9a0-4d1c-11ec-81cc-bf06212a283e",
				Method:   sock.RequestMethodPost,
				DataType: "application/json",
				Data:     []byte(`{"flow_id":"9f4b89b6-4d1c-11ec-a565-af220567858d","activeflow_id":"0a5273c9-73ac-4590-87de-4c7f33da7614","customer_id":"45a4dbac-7f52-11ec-98a8-7f1e6d2fae52","master_call_id":"f993c284-8c97-11ec-aaa3-a76b1106d031","source":{"type":"tel","target":"+821021656521"},"destination":{"type":"tel","target":"+821021656522"},"groupcall_id":"8214ceaa-bbe0-11ed-9ae2-b72d8846362b","early_execution":true,"connect":true}`),
			},
			response: &sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
				Data:       []byte(`{"id":"9dcdc9a0-4d1c-11ec-81cc-bf06212a283e"}`),
			},
			expectRes: &cmcall.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("9dcdc9a0-4d1c-11ec-81cc-bf06212a283e"),
				},
			},
		},
		{
			name: "with metadata route_provider_ids",

			callID:         uuid.FromStringOrNil("9dcdc9a0-4d1c-11ec-81cc-bf06212a283e"),
			customerID:     uuid.FromStringOrNil("45a4dbac-7f52-11ec-98a8-7f1e6d2fae52"),
			flowID:         uuid.FromStringOrNil("9f4b89b6-4d1c-11ec-a565-af220567858d"),
			activeflowID:   uuid.FromStringOrNil("0a5273c9-73ac-4590-87de-4c7f33da7614"),
			masterCallID:   uuid.FromStringOrNil("f993c284-8c97-11ec-aaa3-a76b1106d031"),
			groupcallID:    uuid.FromStringOrNil("8214ceaa-bbe0-11ed-9ae2-b72d8846362b"),
			earlyExecution: true,
			connect:        true,
			metadata: map[string]interface{}{
				"route_provider_ids": []interface{}{"a1b2c3d4-e5f6-7890-abcd-ef1234567890"},
			},

			source: &address.Address{
				Type:   address.TypeTel,
				Target: "+821021656521",
			},
			destination: &address.Address{
				Type:   address.TypeTel,
				Target: "+821021656522",
			},

			expectTarget: "bin-manager.call-manager.request",
			expectRequest: &sock.Request{
				URI:      "/v1/calls/9dcdc9a0-4d1c-11ec-81cc-bf06212a283e",
				Method:   sock.RequestMethodPost,
				DataType: "application/json",
				Data:     []byte(`{"flow_id":"9f4b89b6-4d1c-11ec-a565-af220567858d","activeflow_id":"0a5273c9-73ac-4590-87de-4c7f33da7614","customer_id":"45a4dbac-7f52-11ec-98a8-7f1e6d2fae52","master_call_id":"f993c284-8c97-11ec-aaa3-a76b1106d031","source":{"type":"tel","target":"+821021656521"},"destination":{"type":"tel","target":"+821021656522"},"groupcall_id":"8214ceaa-bbe0-11ed-9ae2-b72d8846362b","early_execution":true,"connect":true,"metadata":{"route_provider_ids":["a1b2c3d4-e5f6-7890-abcd-ef1234567890"]}}`),
			},
			response: &sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
				Data:       []byte(`{"id":"9dcdc9a0-4d1c-11ec-81cc-bf06212a283e"}`),
			},
			expectRes: &cmcall.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("9dcdc9a0-4d1c-11ec-81cc-bf06212a283e"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()
			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectTarget, tt.expectRequest).Return(tt.response, nil)

			res, err := reqHandler.CallV1CallCreateWithID(ctx, tt.callID, tt.customerID, tt.flowID, tt.activeflowID, tt.masterCallID, tt.source, tt.destination, tt.groupcallID, tt.earlyExecution, tt.connect, "", tt.metadata, nil, 0)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v\n", tt.expectRes, res)
			}
		})
	}
}

func Test_CallV1CallGet(t *testing.T) {

	tests := []struct {
		name string

		callID uuid.UUID

		expectTarget  string
		expectRequest *sock.Request
		response      *sock.Response
		expectRes     *cmcall.Call
	}{
		{
			"normal",

			uuid.FromStringOrNil("7ab80df4-4c72-11ec-b095-17146a0e7e4c"),

			"bin-manager.call-manager.request",
			&sock.Request{
				URI:    "/v1/calls/7ab80df4-4c72-11ec-b095-17146a0e7e4c",
				Method: sock.RequestMethodGet,
			},
			&sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
				Data:       []byte(`{"id":"7ab80df4-4c72-11ec-b095-17146a0e7e4c"}`),
			},
			&cmcall.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("7ab80df4-4c72-11ec-b095-17146a0e7e4c"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()
			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectTarget, tt.expectRequest).Return(tt.response, nil)

			res, err := reqHandler.CallV1CallGet(ctx, tt.callID)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v\n", tt.expectRes, res)
			}
		})
	}
}

func Test_CallV1CallList(t *testing.T) {

	tests := []struct {
		name string

		pageToken string
		pageSize  uint64
		filters   map[cmcall.Field]any

		expectTarget  string
		expectRequest *sock.Request
		response      *sock.Response
		expectRes     []cmcall.Call
	}{
		{
			"normal",

			"2020-09-20T03:23:20.995000Z",
			10,
			map[cmcall.Field]any{
				cmcall.FieldDeleted: false,
			},

			"bin-manager.call-manager.request",
			&sock.Request{
				URI:      "/v1/calls?page_token=2020-09-20T03%3A23%3A20.995000Z&page_size=10",
				Method:   sock.RequestMethodGet,
				DataType: "application/json",
				Data:     []byte(`{"deleted":false}`),
			},
			&sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
				Data:       []byte(`[{"id":"d3ce27ac-4c72-11ec-b790-6b79445cbb01"}]`),
			},
			[]cmcall.Call{
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("d3ce27ac-4c72-11ec-b790-6b79445cbb01"),
					},
				},
			},
		},
		{
			"2 calls",

			"2020-09-20T03:23:20.995000Z",
			10,
			map[cmcall.Field]any{
				cmcall.FieldDeleted: false,
			},

			"bin-manager.call-manager.request",
			&sock.Request{
				URI:      "/v1/calls?page_token=2020-09-20T03%3A23%3A20.995000Z&page_size=10",
				Method:   sock.RequestMethodGet,
				DataType: "application/json",
				Data:     []byte(`{"deleted":false}`),
			},
			&sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
				Data:       []byte(`[{"id":"11cfd8e8-4c73-11ec-8f06-b73cd86fc9ae"},{"id":"12237ce6-4c73-11ec-8a2a-57b7a8d6a6f4"}]`),
			},
			[]cmcall.Call{
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("11cfd8e8-4c73-11ec-8f06-b73cd86fc9ae"),
					},
				},
				{
					Identity: commonidentity.Identity{
						ID: uuid.FromStringOrNil("12237ce6-4c73-11ec-8a2a-57b7a8d6a6f4"),
					},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}
			ctx := context.Background()

			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectTarget, tt.expectRequest).Return(tt.response, nil)

			res, err := reqHandler.CallV1CallList(ctx, tt.pageToken, tt.pageSize, tt.filters)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v\n", tt.expectRes, res)
			}
		})
	}
}

func Test_CMCallAddChainedCall(t *testing.T) {

	tests := []struct {
		name string

		callID        uuid.UUID
		chainedCallID uuid.UUID

		response *sock.Response

		expectTarget  string
		expectRequest *sock.Request
		expectRes     *cmcall.Call
	}{
		{
			"normal",

			uuid.FromStringOrNil("887a7600-25c9-11eb-ab60-338d7ef0ba0f"),
			uuid.FromStringOrNil("8d48ded8-25c9-11eb-a8da-a7bcaada697c"),

			&sock.Response{
				StatusCode: 200,
				DataType:   "appliation/json",
				Data:       []byte(`{"id":"887a7600-25c9-11eb-ab60-338d7ef0ba0f"}`),
			},

			"bin-manager.call-manager.request",
			&sock.Request{
				URI:      "/v1/calls/887a7600-25c9-11eb-ab60-338d7ef0ba0f/chained-call-ids",
				Method:   sock.RequestMethodPost,
				DataType: ContentTypeJSON,
				Data:     []byte(`{"chained_call_id":"8d48ded8-25c9-11eb-a8da-a7bcaada697c"}`),
			},
			&cmcall.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("887a7600-25c9-11eb-ab60-338d7ef0ba0f"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()
			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectTarget, tt.expectRequest).Return(tt.response, nil)

			res, err := reqHandler.CallV1CallAddChainedCall(ctx, tt.callID, tt.chainedCallID)
			if err != nil {
				t.Errorf("Wrong match. expect ok, got: %v", err)
			}

			if !reflect.DeepEqual(tt.expectRes, res) {
				t.Errorf("Wrong match\nexpect: %v\ngot: %v", tt.expectRes, res)
			}

		})
	}
}

func Test_CMCallRemoveChainedCall(t *testing.T) {

	tests := []struct {
		name string

		callID        uuid.UUID
		chainedCallID uuid.UUID

		response *sock.Response

		expectTarget  string
		expectRequest *sock.Request
		expectRes     *cmcall.Call
	}{
		{
			"normal",

			uuid.FromStringOrNil("1ced9274-8ee0-11ec-8c36-13795e573d73"),
			uuid.FromStringOrNil("1d38dcd4-8ee0-11ec-ace4-178f58435f40"),

			&sock.Response{
				StatusCode: 200,
				DataType:   "appliation/json",
				Data:       []byte(`{"id":"1ced9274-8ee0-11ec-8c36-13795e573d73"}`),
			},

			"bin-manager.call-manager.request",
			&sock.Request{
				URI:    "/v1/calls/1ced9274-8ee0-11ec-8c36-13795e573d73/chained-call-ids/1d38dcd4-8ee0-11ec-ace4-178f58435f40",
				Method: sock.RequestMethodDelete,
			},
			&cmcall.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("1ced9274-8ee0-11ec-8c36-13795e573d73"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()
			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectTarget, tt.expectRequest).Return(tt.response, nil)

			res, err := reqHandler.CallV1CallRemoveChainedCall(ctx, tt.callID, tt.chainedCallID)
			if err != nil {
				t.Errorf("Wrong match. expect ok, got: %v", err)
			}

			if !reflect.DeepEqual(tt.expectRes, res) {
				t.Errorf("Wrong match\nexpect: %v\ngot: %v", tt.expectRes, res)
			}

		})
	}
}

func Test_CallV1CallDelete(t *testing.T) {

	tests := []struct {
		name string

		callID uuid.UUID

		response *sock.Response

		expectTarget  string
		expectRequest *sock.Request
		expectResult  *cmcall.Call
	}{
		{
			"normal",

			uuid.FromStringOrNil("045c4e0d-7838-46bf-b28d-3aeaa943a53e"),

			&sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
				Data:       []byte(`{"id":"045c4e0d-7838-46bf-b28d-3aeaa943a53e"}`),
			},

			"bin-manager.call-manager.request",
			&sock.Request{
				URI:    "/v1/calls/045c4e0d-7838-46bf-b28d-3aeaa943a53e",
				Method: sock.RequestMethodDelete,
			},
			&cmcall.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("045c4e0d-7838-46bf-b28d-3aeaa943a53e"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()
			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectTarget, tt.expectRequest).Return(tt.response, nil)

			res, err := reqHandler.CallV1CallDelete(ctx, tt.callID)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if reflect.DeepEqual(*tt.expectResult, *res) == false {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v\n", *tt.expectResult, *res)
			}
		})
	}
}

func Test_CallV1CallHangup(t *testing.T) {

	tests := []struct {
		name string

		callID uuid.UUID

		response *sock.Response

		expectTarget  string
		expectRequest *sock.Request
		expectResult  *cmcall.Call
	}{
		{
			"normal",

			uuid.FromStringOrNil("fa0ddb32-25cd-11eb-a604-8b239b305055"),

			&sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
				Data:       []byte(`{"id":"fa0ddb32-25cd-11eb-a604-8b239b305055","customer_id":"a789f1d6-7f52-11ec-b563-e3d43178d814","asterisk_id":"","channel_id":"","flow_id":"59518eae-ed66-11ea-85ef-b77bdbc74ccc","conf_id":"00000000-0000-0000-0000-000000000000","type":"","master_call_id":"00000000-0000-0000-0000-000000000000","chained_call_ids":null,"source":{"type":"","target":"","name":""},"destination":{"type":"","target":"","name":""},"status":"","data":null,"action":{"id":"00000000-0000-0000-0000-000000000000","type":"","tm_execute":null},"direction":"","hangup_by":"","hangup_reason":"","tm_create":null,"tm_update":null,"tm_progressing":null,"tm_ringing":null,"tm_hangup":null}`),
			},

			"bin-manager.call-manager.request",
			&sock.Request{
				URI:      "/v1/calls/fa0ddb32-25cd-11eb-a604-8b239b305055/hangup",
				Method:   sock.RequestMethodPost,
				DataType: "application/json",
			},
			&cmcall.Call{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("fa0ddb32-25cd-11eb-a604-8b239b305055"),
					CustomerID: uuid.FromStringOrNil("a789f1d6-7f52-11ec-b563-e3d43178d814"),
				},
				FlowID:      uuid.FromStringOrNil("59518eae-ed66-11ea-85ef-b77bdbc74ccc"),
				Source:      address.Address{},
				Destination: address.Address{},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()
			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectTarget, tt.expectRequest).Return(tt.response, nil)

			res, err := reqHandler.CallV1CallHangup(ctx, tt.callID)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if reflect.DeepEqual(*tt.expectResult, *res) == false {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v\n", *tt.expectResult, *res)
			}
		})
	}
}

func Test_CallV1CallExternalMediaStart(t *testing.T) {

	tests := []struct {
		name string

		callID          uuid.UUID
		externalMediaID uuid.UUID
		externalHost    string
		encapsulation   string
		transport       string
		connectionType  string
		format          string
		directionListen externalmedia.Direction
		directionSpeak  externalmedia.Direction

		response *sock.Response

		expectRequest *sock.Request
		expectRes     *cmcall.Call
	}{
		{
			name: "normal",

			callID:          uuid.FromStringOrNil("a099a2a4-0ac7-11ec-b8ae-438c5d2fe6fb"),
			externalMediaID: uuid.FromStringOrNil("766dd784-b334-11ef-a452-ef0fb4017ab9"),
			externalHost:    "localhost:5060",
			encapsulation:   "rtp",
			transport:       "udp",
			connectionType:  "client",
			format:          "ulaw",
			directionListen: externalmedia.DirectionIn,
			directionSpeak:  externalmedia.DirectionOut,

			response: &sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
				Data:       []byte(`{"id":"a099a2a4-0ac7-11ec-b8ae-438c5d2fe6fb"}`),
			},

			expectRequest: &sock.Request{
				URI:      "/v1/calls/a099a2a4-0ac7-11ec-b8ae-438c5d2fe6fb/external-media",
				Method:   sock.RequestMethodPost,
				DataType: ContentTypeJSON,
				Data:     []byte(`{"external_media_id":"766dd784-b334-11ef-a452-ef0fb4017ab9","external_host":"localhost:5060","encapsulation":"rtp","transport":"udp","connection_type":"client","format":"ulaw","direction_listen":"in","direction_speak":"out"}`),
			},
			expectRes: &cmcall.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("a099a2a4-0ac7-11ec-b8ae-438c5d2fe6fb"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()

			mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.call-manager.request", tt.expectRequest).Return(tt.response, nil)

			res, err := reqHandler.CallV1CallExternalMediaStart(
				ctx,
				tt.callID,
				tt.externalMediaID,
				tt.externalHost,
				tt.encapsulation,
				tt.transport,
				"",
				tt.connectionType,
				tt.format,
				tt.directionListen,
				tt.directionSpeak,
			)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_CallV1CallExternalMediaStop(t *testing.T) {

	tests := []struct {
		name string

		callID          uuid.UUID
		externalMediaID uuid.UUID

		response *sock.Response

		expectRequest *sock.Request
		expectRes     *cmcall.Call
	}{
		{
			"normal",

			uuid.FromStringOrNil("487233ec-97c1-11ed-968d-47ee0ef18dbf"),
			uuid.FromStringOrNil("5a8b1c2e-97c1-11ed-968d-47ee0ef18dbf"),

			&sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
				Data:       []byte(`{"id":"487233ec-97c1-11ed-968d-47ee0ef18dbf"}`),
			},

			&sock.Request{
				URI:      "/v1/calls/487233ec-97c1-11ed-968d-47ee0ef18dbf/external-media",
				Method:   sock.RequestMethodDelete,
				DataType: "application/json",
				Data:     []byte(`{"external_media_id":"5a8b1c2e-97c1-11ed-968d-47ee0ef18dbf"}`),
			},
			&cmcall.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("487233ec-97c1-11ed-968d-47ee0ef18dbf"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()

			mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.call-manager.request", tt.expectRequest).Return(tt.response, nil)

			res, err := reqHandler.CallV1CallExternalMediaStop(ctx, tt.callID, tt.externalMediaID)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_CallV1CallGetDigits(t *testing.T) {

	tests := []struct {
		name string

		callID uuid.UUID

		response *sock.Response

		expectRequest *sock.Request
		expectRes     string
	}{
		{
			"normal",

			uuid.FromStringOrNil("3f73caf8-901a-11ec-8ec8-b7367d212083"),

			&sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
				Data:       []byte(`{"digits":"1"}`),
			},

			&sock.Request{
				URI:      "/v1/calls/3f73caf8-901a-11ec-8ec8-b7367d212083/digits",
				Method:   sock.RequestMethodGet,
				DataType: ContentTypeJSON,
			},
			"1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()

			mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.call-manager.request", tt.expectRequest).Return(tt.response, nil)

			res, err := reqHandler.CallV1CallGetDigits(ctx, tt.callID)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_CallV1CallSendDigits(t *testing.T) {

	tests := []struct {
		name string

		callID        uuid.UUID
		digits        string
		expectRequest *sock.Request

		response *sock.Response
	}{
		{
			"normal",

			uuid.FromStringOrNil("be3f07ee-9916-11ec-a7c8-ef03823980a7"),
			"123",
			&sock.Request{
				URI:      "/v1/calls/be3f07ee-9916-11ec-a7c8-ef03823980a7/digits",
				Method:   sock.RequestMethodPost,
				DataType: ContentTypeJSON,
				Data:     []byte(`{"digits":"123"}`),
			},

			&sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()

			mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.call-manager.request", tt.expectRequest).Return(tt.response, nil)

			if err := reqHandler.CallV1CallSendDigits(ctx, tt.callID, tt.digits); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_CallV1CallRecordingStart(t *testing.T) {

	tests := []struct {
		name string

		callID       uuid.UUID
		format       cmrecording.Format
		endOfSilence int
		endOfKey     string
		duration     int
		onEndFlowID  uuid.UUID

		response *sock.Response

		expectRequest *sock.Request
		expectRes     *cmcall.Call
	}{
		{
			name: "normal",

			callID:       uuid.FromStringOrNil("6533f61e-9348-11ed-83bc-ab5a0adfe5e5"),
			format:       cmrecording.FormatWAV,
			endOfSilence: 1000,
			endOfKey:     "#",
			duration:     86400,
			onEndFlowID:  uuid.FromStringOrNil("01b2f7ea-055e-11f0-ab17-17b6978dbfdf"),

			response: &sock.Response{
				StatusCode: 200,
				DataType:   ContentTypeJSON,
				Data:       []byte(`{"id":"6533f61e-9348-11ed-83bc-ab5a0adfe5e5"}`),
			},

			expectRequest: &sock.Request{
				URI:      "/v1/calls/6533f61e-9348-11ed-83bc-ab5a0adfe5e5/recording_start",
				Method:   sock.RequestMethodPost,
				DataType: ContentTypeJSON,
				Data:     []byte(`{"format":"wav","end_of_silence":1000,"end_of_key":"#","duration":86400,"on_end_flow_id":"01b2f7ea-055e-11f0-ab17-17b6978dbfdf"}`),
			},
			expectRes: &cmcall.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("6533f61e-9348-11ed-83bc-ab5a0adfe5e5"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()

			mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.call-manager.request", tt.expectRequest).Return(tt.response, nil)

			res, err := reqHandler.CallV1CallRecordingStart(ctx, tt.callID, tt.format, tt.endOfSilence, tt.endOfKey, tt.duration, tt.onEndFlowID)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_CallV1CallRecordingStop(t *testing.T) {

	tests := []struct {
		name string

		callID uuid.UUID

		response *sock.Response

		expectRequest *sock.Request
		expectRes     *cmcall.Call
	}{
		{
			"normal",

			uuid.FromStringOrNil("6593f41a-9348-11ed-bdd2-3b5bf8891acb"),

			&sock.Response{
				StatusCode: 200,
				DataType:   ContentTypeJSON,
				Data:       []byte(`{"id":"6593f41a-9348-11ed-bdd2-3b5bf8891acb"}`),
			},

			&sock.Request{
				URI:    "/v1/calls/6593f41a-9348-11ed-bdd2-3b5bf8891acb/recording_stop",
				Method: sock.RequestMethodPost,
			},
			&cmcall.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("6593f41a-9348-11ed-bdd2-3b5bf8891acb"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()

			mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.call-manager.request", tt.expectRequest).Return(tt.response, nil)

			res, err := reqHandler.CallV1CallRecordingStop(ctx, tt.callID)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_CallV1CallUpdateConfbridgeID(t *testing.T) {

	tests := []struct {
		name string

		callID       uuid.UUID
		confbridgeID uuid.UUID

		expectTarget  string
		expectRequest *sock.Request
		response      *sock.Response
		expectRes     *cmcall.Call
	}{
		{
			"normal",

			uuid.FromStringOrNil("6c2d5016-467d-4d53-86ce-f5b5fc451b1c"),
			uuid.FromStringOrNil("9955fda3-fc5e-40eb-9c2d-7d0152e3c6ba"),

			"bin-manager.call-manager.request",
			&sock.Request{
				URI:      "/v1/calls/6c2d5016-467d-4d53-86ce-f5b5fc451b1c/confbridge_id",
				Method:   sock.RequestMethodPut,
				DataType: "application/json",
				Data:     []byte(`{"confbridge_id":"9955fda3-fc5e-40eb-9c2d-7d0152e3c6ba"}`),
			},
			&sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
				Data:       []byte(`{"id":"6c2d5016-467d-4d53-86ce-f5b5fc451b1c"}`),
			},
			&cmcall.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("6c2d5016-467d-4d53-86ce-f5b5fc451b1c"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()
			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectTarget, tt.expectRequest).Return(tt.response, nil)

			res, err := reqHandler.CallV1CallUpdateConfbridgeID(ctx, tt.callID, tt.confbridgeID)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v\n", tt.expectRes, res)
			}
		})
	}
}

// an old call-manager does not know the route: the caller has to get an error.
func Test_CallV1CallUpdateTransfer_errors(t *testing.T) {
	tests := []struct {
		name     string
		response *sock.Response
		err      error
	}{
		{name: "unknown route", response: &sock.Response{StatusCode: 404}},
		{name: "send fails", err: fmt.Errorf("send failed")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{sock: mockSock}
			mockSock.EXPECT().RequestPublish(gomock.Any(), gomock.Any(), gomock.Any()).Return(tt.response, tt.err)

			res, err := reqHandler.CallV1CallUpdateTransfer(context.Background(), uuid.FromStringOrNil("6c2d5016-467d-4d53-86ce-f5b5fc451b1c"), cmcall.TransferTypeNone, uuid.Nil, uuid.Nil)
			if err == nil || res != nil {
				t.Errorf("Wrong match. expect: error, got: %v, %v", res, err)
			}
		})
	}
}

func Test_CallV1CallUpdateTransfer(t *testing.T) {

	tests := []struct {
		name string

		callID       uuid.UUID
		confbridgeID uuid.UUID
		flowID       uuid.UUID

		expectTarget  string
		expectRequest *sock.Request
		response      *sock.Response
		expectRes     *cmcall.Call
	}{
		{
			"normal",

			uuid.FromStringOrNil("6c2d5016-467d-4d53-86ce-f5b5fc451b1c"),
			uuid.FromStringOrNil("9955fda3-fc5e-40eb-9c2d-7d0152e3c6ba"),
			uuid.FromStringOrNil("1f0e6f0a-3c5b-4f0d-9d5e-0a7b7d0c2a11"),

			"bin-manager.call-manager.request",
			&sock.Request{
				URI:      "/v1/calls/6c2d5016-467d-4d53-86ce-f5b5fc451b1c/transfer",
				Method:   sock.RequestMethodPut,
				DataType: "application/json",
				Data:     []byte(`{"type":"blind","confbridge_id":"9955fda3-fc5e-40eb-9c2d-7d0152e3c6ba","flow_id":"1f0e6f0a-3c5b-4f0d-9d5e-0a7b7d0c2a11"}`),
			},
			&sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
				Data:       []byte(`{"id":"6c2d5016-467d-4d53-86ce-f5b5fc451b1c"}`),
			},
			&cmcall.Call{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("6c2d5016-467d-4d53-86ce-f5b5fc451b1c"),
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()
			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectTarget, tt.expectRequest).Return(tt.response, nil)

			res, err := reqHandler.CallV1CallUpdateTransfer(ctx, tt.callID, cmcall.TransferTypeBlind, tt.confbridgeID, tt.flowID)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v\n", tt.expectRes, res)
			}
		})
	}
}

func Test_CallV1CallTalk(t *testing.T) {

	tests := []struct {
		name string

		callID         uuid.UUID
		text           string
		language       string
		provider       string
		voiceID        string
		requestTimeout int

		expectTarget  string
		expectRequest *sock.Request
		response      *sock.Response
	}{
		{
			"normal",

			uuid.FromStringOrNil("966842b8-a4b3-11ed-afc1-cfd28f99c181"),
			"hello world",
			"en-US",
			"gcp",
			"en-US-Wavenet-F",
			10000,

			"bin-manager.call-manager.request",
			&sock.Request{
				URI:      "/v1/calls/966842b8-a4b3-11ed-afc1-cfd28f99c181/talk",
				Method:   sock.RequestMethodPost,
				DataType: "application/json",
				Data:     []byte(`{"text":"hello world","language":"en-US","provider":"gcp","voice_id":"en-US-Wavenet-F"}`),
			},
			&sock.Response{
				StatusCode: 200,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()
			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectTarget, tt.expectRequest).Return(tt.response, nil)

			if err := reqHandler.CallV1CallTalk(ctx, tt.callID, tt.text, tt.language, tt.provider, tt.voiceID, tt.requestTimeout); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_CallV1CallPlay(t *testing.T) {

	tests := []struct {
		name string

		callID    uuid.UUID
		meidaURLs []string

		expectTarget  string
		expectRequest *sock.Request
		response      *sock.Response
	}{
		{
			"normal",

			uuid.FromStringOrNil("ae44f0c7-887b-4cd2-9f30-a7ff80dd7300"),
			[]string{
				"https://test.com/735efc89-5255-4ca0-8181-8ad802d2e24b.wav",
				"https://test.com/a3366726-8fcc-4730-a03b-256bc343c1ea.wav",
			},

			"bin-manager.call-manager.request",
			&sock.Request{
				URI:      "/v1/calls/ae44f0c7-887b-4cd2-9f30-a7ff80dd7300/play",
				Method:   sock.RequestMethodPost,
				DataType: "application/json",
				Data:     []byte(`{"media_urls":["https://test.com/735efc89-5255-4ca0-8181-8ad802d2e24b.wav","https://test.com/a3366726-8fcc-4730-a03b-256bc343c1ea.wav"]}`),
			},
			&sock.Response{
				StatusCode: 200,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()
			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectTarget, tt.expectRequest).Return(tt.response, nil)

			if err := reqHandler.CallV1CallPlay(ctx, tt.callID, tt.meidaURLs); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_CallV1CallMediaStop(t *testing.T) {

	tests := []struct {
		name string

		callID uuid.UUID

		expectTarget  string
		expectRequest *sock.Request
		response      *sock.Response
	}{
		{
			"normal",

			uuid.FromStringOrNil("582ad5a4-e787-4b0b-8480-09253372a518"),

			"bin-manager.call-manager.request",
			&sock.Request{
				URI:    "/v1/calls/582ad5a4-e787-4b0b-8480-09253372a518/media_stop",
				Method: sock.RequestMethodPost,
			},
			&sock.Response{
				StatusCode: 200,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()
			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectTarget, tt.expectRequest).Return(tt.response, nil)

			if err := reqHandler.CallV1CallMediaStop(ctx, tt.callID); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_CallV1CallHoldOn(t *testing.T) {

	tests := []struct {
		name string

		callID uuid.UUID

		expectTarget  string
		expectRequest *sock.Request
		response      *sock.Response
	}{
		{
			"normal",

			uuid.FromStringOrNil("b36a092a-cef5-11ed-8c7c-f765b9f87cd6"),

			"bin-manager.call-manager.request",
			&sock.Request{
				URI:    "/v1/calls/b36a092a-cef5-11ed-8c7c-f765b9f87cd6/hold",
				Method: sock.RequestMethodPost,
			},
			&sock.Response{
				StatusCode: 200,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()
			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectTarget, tt.expectRequest).Return(tt.response, nil)

			if err := reqHandler.CallV1CallHoldOn(ctx, tt.callID); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_CallV1CallHoldOff(t *testing.T) {

	tests := []struct {
		name string

		callID uuid.UUID

		expectTarget  string
		expectRequest *sock.Request
		response      *sock.Response
	}{
		{
			"normal",

			uuid.FromStringOrNil("b39a2b6e-cef5-11ed-8aee-9b00ffa23b49"),

			"bin-manager.call-manager.request",
			&sock.Request{
				URI:    "/v1/calls/b39a2b6e-cef5-11ed-8aee-9b00ffa23b49/hold",
				Method: sock.RequestMethodDelete,
			},
			&sock.Response{
				StatusCode: 200,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()
			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectTarget, tt.expectRequest).Return(tt.response, nil)

			if err := reqHandler.CallV1CallHoldOff(ctx, tt.callID); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_CallV1CallMuteOn(t *testing.T) {

	tests := []struct {
		name string

		callID    uuid.UUID
		direction cmcall.MuteDirection

		expectTarget  string
		expectRequest *sock.Request
		response      *sock.Response
	}{
		{
			"normal",

			uuid.FromStringOrNil("b3c32e88-cef5-11ed-9f30-1b12722669f5"),
			cmcall.MuteDirectionBoth,

			"bin-manager.call-manager.request",
			&sock.Request{
				URI:      "/v1/calls/b3c32e88-cef5-11ed-9f30-1b12722669f5/mute",
				Method:   sock.RequestMethodPost,
				DataType: ContentTypeJSON,
				Data:     []byte(`{"direction":"both"}`),
			},
			&sock.Response{
				StatusCode: 200,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()
			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectTarget, tt.expectRequest).Return(tt.response, nil)

			if err := reqHandler.CallV1CallMuteOn(ctx, tt.callID, tt.direction); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_CallV1CallMuteOff(t *testing.T) {

	tests := []struct {
		name string

		callID    uuid.UUID
		direction cmcall.MuteDirection

		expectTarget  string
		expectRequest *sock.Request
		response      *sock.Response
	}{
		{
			"normal",

			uuid.FromStringOrNil("b3ebe8dc-cef5-11ed-a05a-8730dc1ef961"),
			cmcall.MuteDirectionBoth,

			"bin-manager.call-manager.request",
			&sock.Request{
				URI:      "/v1/calls/b3ebe8dc-cef5-11ed-a05a-8730dc1ef961/mute",
				Method:   sock.RequestMethodDelete,
				DataType: ContentTypeJSON,
				Data:     []byte(`{"direction":"both"}`),
			},
			&sock.Response{
				StatusCode: 200,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()
			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectTarget, tt.expectRequest).Return(tt.response, nil)

			if err := reqHandler.CallV1CallMuteOff(ctx, tt.callID, tt.direction); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_CallV1CallMusicOnHoldOn(t *testing.T) {

	tests := []struct {
		name string

		callID uuid.UUID

		expectTarget  string
		expectRequest *sock.Request
		response      *sock.Response
	}{
		{
			"normal",

			uuid.FromStringOrNil("52ce3c32-d0ba-11ed-a847-9b2877b2f2f3"),

			"bin-manager.call-manager.request",
			&sock.Request{
				URI:    "/v1/calls/52ce3c32-d0ba-11ed-a847-9b2877b2f2f3/moh",
				Method: sock.RequestMethodPost,
			},
			&sock.Response{
				StatusCode: 200,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()
			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectTarget, tt.expectRequest).Return(tt.response, nil)

			if err := reqHandler.CallV1CallMusicOnHoldOn(ctx, tt.callID); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_CallV1CallMusicOnHoldOff(t *testing.T) {

	tests := []struct {
		name string

		callID uuid.UUID

		expectTarget  string
		expectRequest *sock.Request
		response      *sock.Response
	}{
		{
			"normal",

			uuid.FromStringOrNil("5307dca8-d0ba-11ed-a3ae-eb92cdba1a1e"),

			"bin-manager.call-manager.request",
			&sock.Request{
				URI:    "/v1/calls/5307dca8-d0ba-11ed-a3ae-eb92cdba1a1e/moh",
				Method: sock.RequestMethodDelete,
			},
			&sock.Response{
				StatusCode: 200,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()
			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectTarget, tt.expectRequest).Return(tt.response, nil)

			if err := reqHandler.CallV1CallMusicOnHoldOff(ctx, tt.callID); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_CallV1CallSilenceOn(t *testing.T) {

	tests := []struct {
		name string

		callID uuid.UUID

		expectTarget  string
		expectRequest *sock.Request
		response      *sock.Response
	}{
		{
			"normal",

			uuid.FromStringOrNil("75f7278c-d0ba-11ed-9015-b7646ccfa33e"),

			"bin-manager.call-manager.request",
			&sock.Request{
				URI:    "/v1/calls/75f7278c-d0ba-11ed-9015-b7646ccfa33e/silence",
				Method: sock.RequestMethodPost,
			},
			&sock.Response{
				StatusCode: 200,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()
			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectTarget, tt.expectRequest).Return(tt.response, nil)

			if err := reqHandler.CallV1CallSilenceOn(ctx, tt.callID); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

func Test_CallV1CallSilenceOff(t *testing.T) {

	tests := []struct {
		name string

		callID uuid.UUID

		expectTarget  string
		expectRequest *sock.Request
		response      *sock.Response
	}{
		{
			"normal",

			uuid.FromStringOrNil("76367266-d0ba-11ed-a4fd-43b05781859b"),

			"bin-manager.call-manager.request",
			&sock.Request{
				URI:    "/v1/calls/76367266-d0ba-11ed-a4fd-43b05781859b/silence",
				Method: sock.RequestMethodDelete,
			},
			&sock.Response{
				StatusCode: 200,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()
			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectTarget, tt.expectRequest).Return(tt.response, nil)

			if err := reqHandler.CallV1CallSilenceOff(ctx, tt.callID); err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}
		})
	}
}

// Test_CallV1CallActionTimeout_tmExecuteRoundTrip verifies that the tm_execute sent by
// CallV1CallActionTimeout keeps sub-microsecond precision, so the receiver (which parses the value
// with time.RFC3339Nano and compares it with time.Time.Equal against the stored value) accepts it.
func Test_CallV1CallActionTimeout_tmExecuteRoundTrip(t *testing.T) {
	tests := []struct {
		name      string
		tmExecute time.Time
	}{
		{"sub-microsecond nanoseconds", time.Date(2020, 9, 20, 3, 23, 20, 123456789, time.UTC)},
		{"nanoseconds below one microsecond", time.Date(2020, 9, 20, 3, 23, 20, 999, time.UTC)},
		{"microsecond aligned", time.Date(2020, 9, 20, 3, 23, 20, 995000000, time.UTC)},
		{"trailing zeros trimmed", time.Date(2020, 9, 20, 3, 23, 20, 120000000, time.UTC)},
		{"whole second", time.Date(2020, 9, 20, 3, 23, 20, 0, time.UTC)},
		{"non-UTC location", time.Date(2020, 9, 20, 12, 23, 20, 123456789, time.FixedZone("KST", 9*3600))},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{sock: mockSock}

			tm := tt.tmExecute
			a := &fmaction.Action{
				ID:        uuid.FromStringOrNil("eccec152-4c6e-11ec-bb47-d343ee142464"),
				Type:      fmaction.TypeAnswer,
				TMExecute: &tm,
			}

			var sent *sock.Request
			mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.call-manager.request", gomock.Any()).
				DoAndReturn(func(_ context.Context, _ string, req *sock.Request) (*sock.Response, error) {
					sent = req
					return &sock.Response{StatusCode: 200, DataType: "application/json"}, nil
				})

			if err := reqHandler.CallV1CallActionTimeout(context.Background(), uuid.FromStringOrNil("c8ab1794-4c6e-11ec-86bc-773d32f65e3b"), 0, a); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			var data cmrequest.V1DataCallsIDActionTimeoutPost
			if err := json.Unmarshal(sent.Data, &data); err != nil {
				t.Fatalf("Could not unmarshal the sent data. err: %v", err)
			}

			// same parsing as bin-call-manager listenhandler processV1CallsIDActionTimeoutPost
			got, err := time.Parse(time.RFC3339Nano, data.TMExecute)
			if err != nil {
				t.Fatalf("Could not parse the sent tm_execute. value: %s, err: %v", data.TMExecute, err)
			}
			if !got.Equal(tt.tmExecute) {
				t.Errorf("Wrong match. expect: %v, got: %v (sent: %s)", tt.tmExecute, got, data.TMExecute)
			}
		})
	}
}

func Test_CallV1CallAddParticipant(t *testing.T) {

	tests := []struct {
		name string

		callID  uuid.UUID
		address address.Address

		response *sock.Response

		expectRequest *sock.Request
		expectRes     *cmgroupcall.Groupcall
	}{
		{
			name: "normal",

			callID: uuid.FromStringOrNil("7d4fbe85-4444-11ef-d001-000000000001"),
			address: address.Address{
				Type:       address.TypeExtension,
				Target:     "7d4fbe85-4444-11ef-d001-000000000002",
				TargetName: "2002",
			},

			response: &sock.Response{
				StatusCode: 200,
				DataType:   ContentTypeJSON,
				Data:       []byte(`{"id":"7d4fbe85-4444-11ef-d001-000000000003","call_ids":["7d4fbe85-4444-11ef-d001-000000000004"]}`),
			},

			expectRequest: &sock.Request{
				URI:      "/v1/calls/7d4fbe85-4444-11ef-d001-000000000001/participants",
				Method:   sock.RequestMethodPost,
				DataType: ContentTypeJSON,
				Data:     []byte(`{"address":{"type":"extension","target":"7d4fbe85-4444-11ef-d001-000000000002","target_name":"2002"}}`),
			},
			expectRes: &cmgroupcall.Groupcall{
				Identity: commonidentity.Identity{
					ID: uuid.FromStringOrNil("7d4fbe85-4444-11ef-d001-000000000003"),
				},
				CallIDs: []uuid.UUID{uuid.FromStringOrNil("7d4fbe85-4444-11ef-d001-000000000004")},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			reqHandler := requestHandler{
				sock: mockSock,
			}

			ctx := context.Background()

			mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.call-manager.request", tt.expectRequest).Return(tt.response, nil)

			res, err := reqHandler.CallV1CallAddParticipant(ctx, tt.callID, tt.address)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_CallV1CallAddParticipant_error(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSock := sockhandler.NewMockSockHandler(mc)
	reqHandler := requestHandler{
		sock: mockSock,
	}

	mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.call-manager.request", gomock.Any()).Return(&sock.Response{
		StatusCode: 409,
		DataType:   ContentTypeJSON,
		Data:       []byte(`{"status":"FAILED_PRECONDITION","reason":"PARTICIPANT_ADD_IN_PROGRESS","domain":"call-manager","message":"busy"}`),
	}, nil)

	res, err := reqHandler.CallV1CallAddParticipant(context.Background(), uuid.FromStringOrNil("7d4fbe85-4444-11ef-d001-000000000001"), address.Address{})
	if err == nil || res != nil {
		t.Errorf("Wrong match. expect: error and nil, got: %v, %v", res, err)
	}
}

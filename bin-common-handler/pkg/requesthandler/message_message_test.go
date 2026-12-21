package requesthandler

import (
	"context"
	"reflect"
	"testing"

	mmmessage "monorepo/bin-message-manager/models/message"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-common-handler/models/address"
	"monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"
)

func Test_MessageV1MessageList(t *testing.T) {

	tests := []struct {
		name string

		customerID uuid.UUID
		pageToken  string
		pageSize   uint64

		expectTarget  string
		expectRequest *sock.Request
		response      *sock.Response
		expectRes     []mmmessage.Message
	}{
		{
			"normal",

			uuid.FromStringOrNil("2970f4e8-a2b1-11ec-b21d-a7848e946530"),
			"2020-09-20T03:23:20.995000Z",
			10,

			"bin-manager.message-manager.request",
			&sock.Request{
				URI:      "/v1/messages?page_token=2020-09-20T03%3A23%3A20.995000Z&page_size=10",
				Method:   sock.RequestMethodGet,
				DataType: "application/json",
				Data:     []byte(`{"customer_id":"2970f4e8-a2b1-11ec-b21d-a7848e946530"}`),
			},
			&sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
				Data:       []byte(`[{"id":"29c761de-a2b1-11ec-98af-e7185fc83700"}]`),
			},
			[]mmmessage.Message{
				{
					Identity: identity.Identity{
						ID: uuid.FromStringOrNil("29c761de-a2b1-11ec-98af-e7185fc83700"),
					},
				},
			},
		},
		{
			"2 messages",

			uuid.FromStringOrNil("6f0e7d2c-a2b1-11ec-88c4-af58c97aff78"),
			"2020-09-20T03:23:20.995000Z",
			10,

			"bin-manager.message-manager.request",
			&sock.Request{
				URI:      "/v1/messages?page_token=2020-09-20T03%3A23%3A20.995000Z&page_size=10",
				Method:   sock.RequestMethodGet,
				DataType: "application/json",
				Data:     []byte(`{"customer_id":"6f0e7d2c-a2b1-11ec-88c4-af58c97aff78"}`),
			},
			&sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
				Data:       []byte(`[{"id":"6f3a1e50-a2b1-11ec-a108-33dea3457c3b"},{"id":"6f68ee1a-a2b1-11ec-934e-fb86dd720e70"}]`),
			},
			[]mmmessage.Message{
				{
					Identity: identity.Identity{
						ID: uuid.FromStringOrNil("6f3a1e50-a2b1-11ec-a108-33dea3457c3b"),
					},
				},
				{
					Identity: identity.Identity{
						ID: uuid.FromStringOrNil("6f68ee1a-a2b1-11ec-934e-fb86dd720e70"),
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

			filters := map[mmmessage.Field]any{
				mmmessage.FieldCustomerID: tt.customerID,
			}
			res, err := reqHandler.MessageV1MessageList(ctx, tt.pageToken, tt.pageSize, filters)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v\n", tt.expectRes, res)
			}
		})
	}
}

func Test_MessageV1MessageGet(t *testing.T) {

	tests := []struct {
		name string

		id uuid.UUID

		expectTarget  string
		expectRequest *sock.Request
		response      *sock.Response
		expectRes     *mmmessage.Message
	}{
		{
			"normal",

			uuid.FromStringOrNil("c6132bfe-a2b1-11ec-a9fd-0f7e4afd00d8"),

			"bin-manager.message-manager.request",
			&sock.Request{
				URI:      "/v1/messages/c6132bfe-a2b1-11ec-a9fd-0f7e4afd00d8",
				Method:   sock.RequestMethodGet,
				DataType: "application/json",
			},
			&sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
				Data:       []byte(`{"id":"c6132bfe-a2b1-11ec-a9fd-0f7e4afd00d8"}`),
			},
			&mmmessage.Message{
				Identity: identity.Identity{
					ID: uuid.FromStringOrNil("c6132bfe-a2b1-11ec-a9fd-0f7e4afd00d8"),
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

			res, err := reqHandler.MessageV1MessageGet(ctx, tt.id)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v\n", tt.expectRes, res)
			}
		})
	}
}

func Test_MessageV1MessageDelete(t *testing.T) {

	tests := []struct {
		name string

		id uuid.UUID

		expectTarget  string
		expectRequest *sock.Request
		response      *sock.Response
		expectRes     *mmmessage.Message
	}{
		{
			"normal",

			uuid.FromStringOrNil("b8c3c122-a2c3-11ec-89ee-ebb21f6a7e14"),

			"bin-manager.message-manager.request",
			&sock.Request{
				URI:      "/v1/messages/b8c3c122-a2c3-11ec-89ee-ebb21f6a7e14",
				Method:   sock.RequestMethodDelete,
				DataType: "application/json",
			},
			&sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
				Data:       []byte(`{"id":"b8c3c122-a2c3-11ec-89ee-ebb21f6a7e14"}`),
			},
			&mmmessage.Message{
				Identity: identity.Identity{
					ID: uuid.FromStringOrNil("b8c3c122-a2c3-11ec-89ee-ebb21f6a7e14"),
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

			res, err := reqHandler.MessageV1MessageDelete(ctx, tt.id)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v\n", tt.expectRes, res)
			}
		})
	}
}

func Test_MessageV1MessageSend(t *testing.T) {

	tests := []struct {
		name string

		id           uuid.UUID
		customerID   uuid.UUID
		source       *address.Address
		destinations []address.Address
		text         string

		expectTarget  string
		expectRequest *sock.Request
		response      *sock.Response
		expectRes     *mmmessage.Message
	}{
		{
			name: "1 destination",

			id:         uuid.FromStringOrNil("dde92b9a-f179-11ec-adc4-931faecc6a89"),
			customerID: uuid.FromStringOrNil("96ed3008-a2b2-11ec-b585-bf3e19b7355a"),
			source: &address.Address{
				Type:   address.TypeTel,
				Target: "+821100000001",
			},
			destinations: []address.Address{
				{
					Type:   address.TypeTel,
					Target: "+821100000002",
				},
			},
			text: "hello world",

			expectTarget: "bin-manager.message-manager.request",
			expectRequest: &sock.Request{
				URI:      "/v1/messages",
				Method:   sock.RequestMethodPost,
				DataType: "application/json",
				Data:     []byte(`{"id":"dde92b9a-f179-11ec-adc4-931faecc6a89","customer_id":"96ed3008-a2b2-11ec-b585-bf3e19b7355a","source":{"type":"tel","target":"+821100000001"},"destinations":[{"type":"tel","target":"+821100000002"}],"text":"hello world"}`),
			},
			response: &sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
				Data:       []byte(`{"id":"dde92b9a-f179-11ec-adc4-931faecc6a89"}`),
			},
			expectRes: &mmmessage.Message{
				Identity: identity.Identity{
					ID: uuid.FromStringOrNil("dde92b9a-f179-11ec-adc4-931faecc6a89"),
				},
			},
		},
		{
			name: "has no id",

			id:         uuid.Nil,
			customerID: uuid.FromStringOrNil("96ed3008-a2b2-11ec-b585-bf3e19b7355a"),
			source: &address.Address{
				Type:   address.TypeTel,
				Target: "+821100000001",
			},
			destinations: []address.Address{
				{
					Type:   address.TypeTel,
					Target: "+821100000002",
				},
			},
			text: "hello world",

			expectTarget: "bin-manager.message-manager.request",
			expectRequest: &sock.Request{
				URI:      "/v1/messages",
				Method:   sock.RequestMethodPost,
				DataType: "application/json",
				Data:     []byte(`{"id":"00000000-0000-0000-0000-000000000000","customer_id":"96ed3008-a2b2-11ec-b585-bf3e19b7355a","source":{"type":"tel","target":"+821100000001"},"destinations":[{"type":"tel","target":"+821100000002"}],"text":"hello world"}`),
			},
			response: &sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
				Data:       []byte(`{"id":"283d6350-f17a-11ec-9277-436d6d821637"}`),
			},
			expectRes: &mmmessage.Message{
				Identity: identity.Identity{
					ID: uuid.FromStringOrNil("283d6350-f17a-11ec-9277-436d6d821637"),
				},
			},
		},
		{
			name: "2 destinations",

			id:         uuid.FromStringOrNil("e930839a-f179-11ec-acb5-3f10a4a1c047"),
			customerID: uuid.FromStringOrNil("333d1508-a2c3-11ec-872d-8796fdc672b5"),
			source: &address.Address{
				Type:   address.TypeTel,
				Target: "+821100000001",
			},
			destinations: []address.Address{
				{
					Type:   address.TypeTel,
					Target: "+821100000002",
				},
				{
					Type:   address.TypeTel,
					Target: "+821100000003",
				},
			},
			text: "hello world",

			expectTarget: "bin-manager.message-manager.request",
			expectRequest: &sock.Request{
				URI:      "/v1/messages",
				Method:   sock.RequestMethodPost,
				DataType: "application/json",
				Data:     []byte(`{"id":"e930839a-f179-11ec-acb5-3f10a4a1c047","customer_id":"333d1508-a2c3-11ec-872d-8796fdc672b5","source":{"type":"tel","target":"+821100000001"},"destinations":[{"type":"tel","target":"+821100000002"},{"type":"tel","target":"+821100000003"}],"text":"hello world"}`),
			},
			response: &sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
				Data:       []byte(`{"id":"3378aa5a-a2c3-11ec-abb8-97d85696ccd9"}`),
			},
			expectRes: &mmmessage.Message{
				Identity: identity.Identity{
					ID: uuid.FromStringOrNil("3378aa5a-a2c3-11ec-abb8-97d85696ccd9"),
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

			res, err := reqHandler.MessageV1MessageSend(ctx, tt.id, tt.customerID, tt.source, tt.destinations, tt.text)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v\n", tt.expectRes, res)
			}
		})
	}
}

func Test_MessageV1MessageSendMMS(t *testing.T) {

	tests := []struct {
		name string

		id           uuid.UUID
		customerID   uuid.UUID
		source       *address.Address
		destinations []address.Address
		text         string
		medias       []uuid.UUID

		response  *sock.Response
		expectReq *sock.Request
		expectRes *mmmessage.Message
	}{
		{
			name: "2 medias",

			id:         uuid.FromStringOrNil("0e5a5a1c-1a2b-4c3d-8e9f-0a1b2c3d4e5f"),
			customerID: uuid.FromStringOrNil("96ed3008-a2b2-11ec-b585-bf3e19b7355a"),
			source: &address.Address{
				Type:   address.TypeTel,
				Target: "+155****0001",
			},
			destinations: []address.Address{
				{
					Type:   address.TypeTel,
					Target: "+155****0002",
				},
			},
			text: "hello world",
			medias: []uuid.UUID{
				uuid.FromStringOrNil("11111111-1111-4111-8111-111111111111"),
				uuid.FromStringOrNil("22222222-2222-4222-8222-222222222222"),
			},

			response: &sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
				Data:       []byte(`{"id":"0e5a5a1c-1a2b-4c3d-8e9f-0a1b2c3d4e5f","type":"mms","medias":["11111111-1111-4111-8111-111111111111","22222222-2222-4222-8222-222222222222"]}`),
			},
			expectReq: &sock.Request{
				URI:      "/v1/messages/mms",
				Method:   sock.RequestMethodPost,
				DataType: "application/json",
				Data:     []byte(`{"id":"0e5a5a1c-1a2b-4c3d-8e9f-0a1b2c3d4e5f","customer_id":"96ed3008-a2b2-11ec-b585-bf3e19b7355a","source":{"type":"tel","target":"+155****0001"},"destinations":[{"type":"tel","target":"+155****0002"}],"text":"hello world","medias":["11111111-1111-4111-8111-111111111111","22222222-2222-4222-8222-222222222222"]}`),
			},
			expectRes: &mmmessage.Message{
				Identity: identity.Identity{
					ID: uuid.FromStringOrNil("0e5a5a1c-1a2b-4c3d-8e9f-0a1b2c3d4e5f"),
				},
				Type: mmmessage.TypeMMS,
				Medias: []string{
					"11111111-1111-4111-8111-111111111111",
					"22222222-2222-4222-8222-222222222222",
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
			mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.message-manager.request", tt.expectReq).Return(tt.response, nil)

			res, err := reqHandler.MessageV1MessageSendMMS(ctx, tt.id, tt.customerID, tt.source, tt.destinations, tt.text, tt.medias)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v\n", tt.expectRes, res)
			}
		})
	}
}

// Test_MessageV1MessageSendMMS_unknownRoute checks that an answer of an old message-manager, which does
// not know the route, is an error and is never turned into a sent message.
func Test_MessageV1MessageSendMMS_unknownRoute(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSock := sockhandler.NewMockSockHandler(mc)
	reqHandler := requestHandler{
		sock: mockSock,
	}

	mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.message-manager.request", gomock.Any()).Return(&sock.Response{StatusCode: 404}, nil)

	res, err := reqHandler.MessageV1MessageSendMMS(context.Background(), uuid.Nil, uuid.Nil, &address.Address{}, []address.Address{{}}, "hello", []uuid.UUID{uuid.Must(uuid.NewV4())})
	if err == nil || res != nil {
		t.Errorf("Wrong match. expect: error and no message, got: res: %v, err: %v", res, err)
	}
}

func Test_MessageV1MessageSendRedacted(t *testing.T) {

	id := uuid.FromStringOrNil("dde92b9a-f179-11ec-adc4-931faecc6a89")
	customerID := uuid.FromStringOrNil("96ed3008-a2b2-11ec-b585-bf3e19b7355a")
	source := &address.Address{Type: address.TypeTel, Target: "+15550100001"}
	destinations := []address.Address{{Type: address.TypeTel, Target: "+15550100002"}}

	expectReq := &sock.Request{
		URI:      "/v1/messages/redacted",
		Method:   sock.RequestMethodPost,
		DataType: "application/json",
		Data:     []byte(`{"id":"dde92b9a-f179-11ec-adc4-931faecc6a89","customer_id":"96ed3008-a2b2-11ec-b585-bf3e19b7355a","source":{"type":"tel","target":"+15550100001"},"destinations":[{"type":"tel","target":"+15550100002"}],"text":"hello world"}`),
	}

	tests := []struct {
		name string

		response *sock.Response

		expectRes *mmmessage.Message
		expectErr bool
	}{
		{
			name: "normal",
			response: &sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
				Data:       []byte(`{"id":"dde92b9a-f179-11ec-adc4-931faecc6a89","text":"[redacted]"}`),
			},
			expectRes: &mmmessage.Message{
				Identity: identity.Identity{ID: id},
				Text:     "[redacted]",
			},
		},
		{
			name: "an older message-manager does not know the route",
			response: &sock.Response{
				StatusCode: 404,
			},
			expectErr: true,
		},
		{
			name: "the response is not a message",
			response: &sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
				Data:       []byte(`{"id":`),
			},
			expectErr: true,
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

			mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.message-manager.request", expectReq).Return(tt.response, nil)

			res, err := reqHandler.MessageV1MessageSendRedacted(context.Background(), id, customerID, source, destinations, "hello world")
			if (err != nil) != tt.expectErr {
				t.Fatalf("Wrong match. expect error: %v, got: %v", tt.expectErr, err)
			}
			if !reflect.DeepEqual(res, tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v\n", tt.expectRes, res)
			}
		})
	}
}

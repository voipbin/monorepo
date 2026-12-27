package requesthandler

import (
	"context"
	"errors"
	cerrors "monorepo/bin-common-handler/models/errors"
	"reflect"
	"testing"

	talkmessage "monorepo/bin-talk-manager/models/message"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"
)

func Test_TalkV1MessageGet(t *testing.T) {

	tests := []struct {
		name string

		messageID uuid.UUID

		expectQueue   string
		expectRequest *sock.Request

		response  *sock.Response
		expectRes *talkmessage.Message
	}{
		{
			name: "normal",

			messageID: uuid.FromStringOrNil("72179880-ec5f-11ec-920e-c77279756b6d"),

			expectQueue: "bin-manager.talk-manager.request",
			expectRequest: &sock.Request{
				URI:      "/v1/messages/72179880-ec5f-11ec-920e-c77279756b6d",
				Method:   sock.RequestMethodGet,
				DataType: ContentTypeNone,
			},

			response: &sock.Response{
				StatusCode: 200,
				DataType:   ContentTypeJSON,
				Data:       []byte(`{"id":"72179880-ec5f-11ec-920e-c77279756b6d","customer_id":"550e8400-e29b-41d4-a716-446655440000","owner_type":"agent","owner_id":"660e8400-e29b-41d4-a716-446655440000","chat_id":"770e8400-e29b-41d4-a716-446655440000","type":"normal","text":"Hello","medias":[],"metadata":{"reactions":[]}}`),
			},
			expectRes: &talkmessage.Message{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("72179880-ec5f-11ec-920e-c77279756b6d"),
					CustomerID: uuid.FromStringOrNil("550e8400-e29b-41d4-a716-446655440000"),
				},
				Owner: commonidentity.Owner{
					OwnerType: "agent",
					OwnerID:   uuid.FromStringOrNil("660e8400-e29b-41d4-a716-446655440000"),
				},
				ChatID:   uuid.FromStringOrNil("770e8400-e29b-41d4-a716-446655440000"),
				Type:     talkmessage.TypeNormal,
				Text:     "Hello",
				Medias:   []talkmessage.Media{},
				Metadata: talkmessage.Metadata{Reactions: []talkmessage.Reaction{}},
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

			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectQueue, tt.expectRequest).Return(tt.response, nil)

			res, err := reqHandler.TalkV1MessageGet(ctx, tt.messageID)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if reflect.DeepEqual(res, tt.expectRes) != true {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_TalkV1MessageCreate(t *testing.T) {

	parentID := uuid.FromStringOrNil("880e8400-e29b-41d4-a716-446655440000")

	tests := []struct {
		name string

		chatID    uuid.UUID
		parentID  *uuid.UUID
		ownerType string
		ownerID   uuid.UUID
		msgType   talkmessage.Type
		text      string
		medias    []talkmessage.Media

		expectQueue string

		response  *sock.Response
		expectRes *talkmessage.Message
	}{
		{
			name: "normal without parent",

			chatID:    uuid.FromStringOrNil("770e8400-e29b-41d4-a716-446655440000"),
			parentID:  nil,
			ownerType: "agent",
			ownerID:   uuid.FromStringOrNil("660e8400-e29b-41d4-a716-446655440000"),
			msgType:   talkmessage.TypeNormal,
			text:      "Hello",
			medias:    []talkmessage.Media{},

			expectQueue: "bin-manager.talk-manager.request",

			response: &sock.Response{
				StatusCode: 201,
				DataType:   ContentTypeJSON,
				Data:       []byte(`{"id":"72179880-ec5f-11ec-920e-c77279756b6d","customer_id":"550e8400-e29b-41d4-a716-446655440000","owner_type":"agent","owner_id":"660e8400-e29b-41d4-a716-446655440000","chat_id":"770e8400-e29b-41d4-a716-446655440000","type":"normal","text":"Hello","medias":[],"metadata":{"reactions":[]}}`),
			},
			expectRes: &talkmessage.Message{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("72179880-ec5f-11ec-920e-c77279756b6d"),
					CustomerID: uuid.FromStringOrNil("550e8400-e29b-41d4-a716-446655440000"),
				},
				Owner: commonidentity.Owner{
					OwnerType: "agent",
					OwnerID:   uuid.FromStringOrNil("660e8400-e29b-41d4-a716-446655440000"),
				},
				ChatID:   uuid.FromStringOrNil("770e8400-e29b-41d4-a716-446655440000"),
				Type:     talkmessage.TypeNormal,
				Text:     "Hello",
				Medias:   []talkmessage.Media{},
				Metadata: talkmessage.Metadata{Reactions: []talkmessage.Reaction{}},
			},
		},
		{
			name: "with parent (threading)",

			chatID:    uuid.FromStringOrNil("770e8400-e29b-41d4-a716-446655440000"),
			parentID:  &parentID,
			ownerType: "agent",
			ownerID:   uuid.FromStringOrNil("660e8400-e29b-41d4-a716-446655440000"),
			msgType:   talkmessage.TypeNormal,
			text:      "Reply",
			medias:    []talkmessage.Media{},

			expectQueue: "bin-manager.talk-manager.request",

			response: &sock.Response{
				StatusCode: 201,
				DataType:   ContentTypeJSON,
				Data:       []byte(`{"id":"72179880-ec5f-11ec-920e-c77279756b6d","customer_id":"550e8400-e29b-41d4-a716-446655440000","owner_type":"agent","owner_id":"660e8400-e29b-41d4-a716-446655440000","chat_id":"770e8400-e29b-41d4-a716-446655440000","parent_id":"880e8400-e29b-41d4-a716-446655440000","type":"normal","text":"Reply","medias":[],"metadata":{"reactions":[]}}`),
			},
			expectRes: &talkmessage.Message{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("72179880-ec5f-11ec-920e-c77279756b6d"),
					CustomerID: uuid.FromStringOrNil("550e8400-e29b-41d4-a716-446655440000"),
				},
				Owner: commonidentity.Owner{
					OwnerType: "agent",
					OwnerID:   uuid.FromStringOrNil("660e8400-e29b-41d4-a716-446655440000"),
				},
				ChatID:   uuid.FromStringOrNil("770e8400-e29b-41d4-a716-446655440000"),
				ParentID: &parentID,
				Type:     talkmessage.TypeNormal,
				Text:     "Reply",
				Medias:   []talkmessage.Media{},
				Metadata: talkmessage.Metadata{Reactions: []talkmessage.Reaction{}},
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

			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectQueue, gomock.Any()).Return(tt.response, nil)

			res, err := reqHandler.TalkV1MessageCreate(ctx, tt.chatID, tt.parentID, tt.ownerType, tt.ownerID, tt.msgType, tt.text, tt.medias)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if reflect.DeepEqual(res, tt.expectRes) != true {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_TalkV1MessageDelete(t *testing.T) {

	tests := []struct {
		name string

		messageID uuid.UUID

		expectQueue   string
		expectRequest *sock.Request

		response  *sock.Response
		expectRes *talkmessage.Message
	}{
		{
			name: "normal",

			messageID: uuid.FromStringOrNil("72179880-ec5f-11ec-920e-c77279756b6d"),

			expectQueue: "bin-manager.talk-manager.request",
			expectRequest: &sock.Request{
				URI:      "/v1/messages/72179880-ec5f-11ec-920e-c77279756b6d",
				Method:   sock.RequestMethodDelete,
				DataType: ContentTypeNone,
			},

			response: &sock.Response{
				StatusCode: 200,
				DataType:   ContentTypeJSON,
				Data:       []byte(`{"id":"72179880-ec5f-11ec-920e-c77279756b6d","customer_id":"550e8400-e29b-41d4-a716-446655440000","owner_type":"agent","owner_id":"660e8400-e29b-41d4-a716-446655440000","chat_id":"770e8400-e29b-41d4-a716-446655440000","type":"normal","text":"Hello","medias":[],"metadata":{"reactions":[]}}`),
			},
			expectRes: &talkmessage.Message{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("72179880-ec5f-11ec-920e-c77279756b6d"),
					CustomerID: uuid.FromStringOrNil("550e8400-e29b-41d4-a716-446655440000"),
				},
				Owner: commonidentity.Owner{
					OwnerType: "agent",
					OwnerID:   uuid.FromStringOrNil("660e8400-e29b-41d4-a716-446655440000"),
				},
				ChatID:   uuid.FromStringOrNil("770e8400-e29b-41d4-a716-446655440000"),
				Type:     talkmessage.TypeNormal,
				Text:     "Hello",
				Medias:   []talkmessage.Media{},
				Metadata: talkmessage.Metadata{Reactions: []talkmessage.Reaction{}},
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

			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectQueue, tt.expectRequest).Return(tt.response, nil)

			res, err := reqHandler.TalkV1MessageDelete(ctx, tt.messageID)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if reflect.DeepEqual(res, tt.expectRes) != true {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_TalkV1MessageList(t *testing.T) {

	tests := []struct {
		name string

		pageToken string
		pageSize  uint64

		expectQueue   string
		expectRequest *sock.Request

		response  *sock.Response
		expectRes []*talkmessage.Message
	}{
		{
			name: "normal",

			pageToken: "2020-09-20T03:23:20.995000Z",
			pageSize:  10,

			expectQueue: "bin-manager.talk-manager.request",
			expectRequest: &sock.Request{
				URI:      "/v1/messages?page_token=2020-09-20T03%3A23%3A20.995000Z&page_size=10",
				Method:   sock.RequestMethodGet,
				DataType: ContentTypeNone,
			},

			response: &sock.Response{
				StatusCode: 200,
				DataType:   ContentTypeJSON,
				Data:       []byte(`[{"id":"72179880-ec5f-11ec-920e-c77279756b6d","customer_id":"550e8400-e29b-41d4-a716-446655440000","owner_type":"agent","owner_id":"660e8400-e29b-41d4-a716-446655440000","chat_id":"770e8400-e29b-41d4-a716-446655440000","type":"normal","text":"Hello","medias":[],"metadata":{"reactions":[]}}]`),
			},
			expectRes: []*talkmessage.Message{
				{
					Identity: commonidentity.Identity{
						ID:         uuid.FromStringOrNil("72179880-ec5f-11ec-920e-c77279756b6d"),
						CustomerID: uuid.FromStringOrNil("550e8400-e29b-41d4-a716-446655440000"),
					},
					Owner: commonidentity.Owner{
						OwnerType: "agent",
						OwnerID:   uuid.FromStringOrNil("660e8400-e29b-41d4-a716-446655440000"),
					},
					ChatID:   uuid.FromStringOrNil("770e8400-e29b-41d4-a716-446655440000"),
					Type:     talkmessage.TypeNormal,
					Text:     "Hello",
					Medias:   []talkmessage.Media{},
					Metadata: talkmessage.Metadata{Reactions: []talkmessage.Reaction{}},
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

			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectQueue, gomock.Any()).Return(tt.response, nil)

			res, err := reqHandler.TalkV1MessageList(ctx, tt.pageToken, tt.pageSize)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if reflect.DeepEqual(res, tt.expectRes) != true {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_TalkV1MessageReactionCreate(t *testing.T) {

	tests := []struct {
		name string

		messageID uuid.UUID
		ownerType string
		ownerID   uuid.UUID
		emoji     string

		expectQueue string

		response  *sock.Response
		expectRes *talkmessage.Message
	}{
		{
			name: "normal",

			messageID: uuid.FromStringOrNil("72179880-ec5f-11ec-920e-c77279756b6d"),
			ownerType: "agent",
			ownerID:   uuid.FromStringOrNil("660e8400-e29b-41d4-a716-446655440000"),
			emoji:     "👍",

			expectQueue: "bin-manager.talk-manager.request",

			response: &sock.Response{
				StatusCode: 200,
				DataType:   ContentTypeJSON,
				Data:       []byte(`{"id":"72179880-ec5f-11ec-920e-c77279756b6d","customer_id":"550e8400-e29b-41d4-a716-446655440000","owner_type":"agent","owner_id":"660e8400-e29b-41d4-a716-446655440000","chat_id":"770e8400-e29b-41d4-a716-446655440000","type":"normal","text":"Hello","medias":[],"metadata":{"reactions":[{"emoji":"👍","owner_type":"agent","owner_id":"660e8400-e29b-41d4-a716-446655440000"}]}}`),
			},
			expectRes: &talkmessage.Message{
				Identity: commonidentity.Identity{
					ID:         uuid.FromStringOrNil("72179880-ec5f-11ec-920e-c77279756b6d"),
					CustomerID: uuid.FromStringOrNil("550e8400-e29b-41d4-a716-446655440000"),
				},
				Owner: commonidentity.Owner{
					OwnerType: "agent",
					OwnerID:   uuid.FromStringOrNil("660e8400-e29b-41d4-a716-446655440000"),
				},
				ChatID:   uuid.FromStringOrNil("770e8400-e29b-41d4-a716-446655440000"),
				Type:     talkmessage.TypeNormal,
				Text:     "Hello",
				Medias:   []talkmessage.Media{},
				Metadata: talkmessage.Metadata{Reactions: []talkmessage.Reaction{{Emoji: "👍", OwnerType: "agent", OwnerID: uuid.FromStringOrNil("660e8400-e29b-41d4-a716-446655440000")}}},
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

			mockSock.EXPECT().RequestPublish(gomock.Any(), tt.expectQueue, gomock.Any()).Return(tt.response, nil)

			res, err := reqHandler.TalkV1MessageReactionCreate(ctx, tt.messageID, tt.ownerType, tt.ownerID, tt.emoji)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if reflect.DeepEqual(res, tt.expectRes) != true {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_TalkV1MessageReactionCreate_typedError(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()

	mockSock := sockhandler.NewMockSockHandler(mc)
	reqHandler := requestHandler{sock: mockSock}

	response, err := cerrors.ToResponse(cerrors.FailedPrecondition("talk-manager", "MESSAGE_DELETED", "The message was deleted."))
	if err != nil {
		t.Fatalf("Could not build the response. err: %v", err)
	}
	mockSock.EXPECT().RequestPublish(gomock.Any(), "bin-manager.talk-manager.request", gomock.Any()).Return(response, nil)

	res, err := reqHandler.TalkV1MessageReactionCreate(context.Background(), uuid.FromStringOrNil("72179880-ec5f-11ec-920e-c77279756b6d"), "agent", uuid.FromStringOrNil("660e8400-e29b-41d4-a716-446655440000"), "a")
	if res != nil {
		t.Errorf("Wrong match. expect: nil result, got: %v", res)
	}

	var ve *cerrors.VoipbinError
	if !errors.As(err, &ve) {
		t.Fatalf("Wrong match. expect: typed error, got: %v", err)
	}
	if ve.Status != cerrors.StatusFailedPrecondition || ve.Reason != "MESSAGE_DELETED" {
		t.Errorf("Wrong match. expect: FAILED_PRECONDITION MESSAGE_DELETED, got: %s %s", ve.Status, ve.Reason)
	}
}

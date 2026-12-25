package listenhandler

import (
	"monorepo/bin-ai-manager/models/message"
	"monorepo/bin-ai-manager/pkg/aicallhandler"
	"monorepo/bin-ai-manager/pkg/aihandler"
	"monorepo/bin-ai-manager/pkg/messagehandler"
	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/models/identity"
	commonoutline "monorepo/bin-common-handler/models/outline"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-common-handler/pkg/sockhandler"
	reflect "reflect"
	"strings"
	"testing"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"
)

func Test_processV1MessagesGet(t *testing.T) {

	tests := []struct {
		name    string
		request *sock.Request

		responseMessages []*message.Message

		expectAIcallID  uuid.UUID
		expectPageSize  uint64
		expectPageToken string
		expectFilters   map[message.Field]any
		expectRes       *sock.Response
	}{
		{
			name: "normal",
			request: &sock.Request{
				URI:    "/v1/messages?page_size=10&page_token=2020-05-03T21:35:02.809Z",
				Method: sock.RequestMethodGet,
				Data:   []byte(`{"aicall_id":"445110a0-f25d-11ef-9ff1-2f4ea94a72ac","deleted":false}`),
			},

			responseMessages: []*message.Message{
				{
					Identity: identity.Identity{
						ID: uuid.FromStringOrNil("829d8866-f25d-11ef-9b3a-dbb10220cf40"),
					},
				},
				{
					Identity: identity.Identity{
						ID: uuid.FromStringOrNil("82d92b5a-f25d-11ef-8ee2-db3e98ba4d00"),
					},
				},
			},

			expectAIcallID:  uuid.FromStringOrNil("445110a0-f25d-11ef-9ff1-2f4ea94a72ac"),
			expectPageSize:  10,
			expectPageToken: "2020-05-03T21:35:02.809Z",
			expectFilters: map[message.Field]any{
				message.FieldAIcallID: uuid.FromStringOrNil("445110a0-f25d-11ef-9ff1-2f4ea94a72ac"),
				message.FieldDeleted:  false,
			},
			expectRes: &sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
				Data:       []byte(`[{"id":"829d8866-f25d-11ef-9b3a-dbb10220cf40","customer_id":"00000000-0000-0000-0000-000000000000","aicall_id":"00000000-0000-0000-0000-000000000000","activeflow_id":"00000000-0000-0000-0000-000000000000","active_ai_id":"00000000-0000-0000-0000-000000000000","in_reply_to_message_id":"00000000-0000-0000-0000-000000000000","tm_create":null,"tm_delete":null},{"id":"82d92b5a-f25d-11ef-8ee2-db3e98ba4d00","customer_id":"00000000-0000-0000-0000-000000000000","aicall_id":"00000000-0000-0000-0000-000000000000","activeflow_id":"00000000-0000-0000-0000-000000000000","active_ai_id":"00000000-0000-0000-0000-000000000000","in_reply_to_message_id":"00000000-0000-0000-0000-000000000000","tm_create":null,"tm_delete":null}]`),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			mockAI := aihandler.NewMockAIHandler(mc)
			mockMessage := messagehandler.NewMockMessageHandler(mc)

			h := &listenHandler{
				sockHandler:    mockSock,
				aiHandler:      mockAI,
				messageHandler: mockMessage,
			}

			mockMessage.EXPECT().List(gomock.Any(), tt.expectPageSize, gomock.Any(), gomock.AssignableToTypeOf(tt.expectFilters)).Return(tt.responseMessages, nil)
			res, err := h.processRequest(tt.request)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if reflect.DeepEqual(res, tt.expectRes) != true {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_processV1MessagesPost(t *testing.T) {

	tests := []struct {
		name    string
		request *sock.Request

		responseMessage *message.Message

		expectAIcallID       uuid.UUID
		expectRole           message.Role
		expectContent        string
		expectRunImmediately bool
		expectAudioResponse  bool
		expectReturnResponse bool
		expectRes            *sock.Response
	}{
		{
			name: "normal",
			request: &sock.Request{
				URI:      "/v1/messages",
				Method:   sock.RequestMethodPost,
				DataType: "application/json",
				Data:     []byte(`{"aicall_id": "0615dec8-f25e-11ef-b878-0fb5e7ac2aee", "role": "user", "content": "hello world!", "run_immediately": true, "audio_response": true}`)},

			responseMessage: &message.Message{
				Identity: identity.Identity{
					ID: uuid.FromStringOrNil("532777f8-f25e-11ef-8618-1f7ef1d18d75"),
				},
			},

			expectAIcallID:       uuid.FromStringOrNil("0615dec8-f25e-11ef-b878-0fb5e7ac2aee"),
			expectRole:           message.RoleUser,
			expectContent:        "hello world!",
			expectRunImmediately: true,
			expectAudioResponse:  true,
			expectReturnResponse: true,
			expectRes: &sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
				Data:       []byte(`{"id":"532777f8-f25e-11ef-8618-1f7ef1d18d75","customer_id":"00000000-0000-0000-0000-000000000000","aicall_id":"00000000-0000-0000-0000-000000000000","activeflow_id":"00000000-0000-0000-0000-000000000000","active_ai_id":"00000000-0000-0000-0000-000000000000","in_reply_to_message_id":"00000000-0000-0000-0000-000000000000","tm_create":null,"tm_delete":null}`),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			mockAI := aihandler.NewMockAIHandler(mc)
			mockAIcall := aicallhandler.NewMockAIcallHandler(mc)
			mockMessage := messagehandler.NewMockMessageHandler(mc)

			h := &listenHandler{
				sockHandler:    mockSock,
				aiHandler:      mockAI,
				aicallHandler:  mockAIcall,
				messageHandler: mockMessage,
			}

			mockAIcall.EXPECT().Send(gomock.Any(), tt.expectAIcallID, tt.expectRole, tt.expectContent, tt.expectRunImmediately, tt.expectAudioResponse).Return(tt.responseMessage, nil)
			res, err := h.processRequest(tt.request)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if reflect.DeepEqual(res, tt.expectRes) != true {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_processV1MessagesIDGet(t *testing.T) {

	tests := []struct {
		name    string
		request *sock.Request

		responseMessage *message.Message

		expectID  uuid.UUID
		expectRes *sock.Response
	}{
		{
			name: "normal",
			request: &sock.Request{
				URI:    "/v1/messages/e56b73fa-f2c0-11ef-a99b-fb5e1f39d249",
				Method: sock.RequestMethodGet,
			},

			responseMessage: &message.Message{
				Identity: identity.Identity{
					ID: uuid.FromStringOrNil("e56b73fa-f2c0-11ef-a99b-fb5e1f39d249"),
				},
			},

			expectID: uuid.FromStringOrNil("e56b73fa-f2c0-11ef-a99b-fb5e1f39d249"),
			expectRes: &sock.Response{
				StatusCode: 200,
				DataType:   "application/json",
				Data:       []byte(`{"id":"e56b73fa-f2c0-11ef-a99b-fb5e1f39d249","customer_id":"00000000-0000-0000-0000-000000000000","aicall_id":"00000000-0000-0000-0000-000000000000","activeflow_id":"00000000-0000-0000-0000-000000000000","active_ai_id":"00000000-0000-0000-0000-000000000000","in_reply_to_message_id":"00000000-0000-0000-0000-000000000000","tm_create":null,"tm_delete":null}`),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockSock := sockhandler.NewMockSockHandler(mc)
			mockAIcall := aicallhandler.NewMockAIcallHandler(mc)
			mockMessage := messagehandler.NewMockMessageHandler(mc)

			h := &listenHandler{
				sockHandler:    mockSock,
				aicallHandler:  mockAIcall,
				messageHandler: mockMessage,
			}

			mockMessage.EXPECT().Get(gomock.Any(), tt.expectID).Return(tt.responseMessage, nil)
			res, err := h.processRequest(tt.request)
			if err != nil {
				t.Errorf("Wrong match. expect: ok, got: %v", err)
			}

			if reflect.DeepEqual(res, tt.expectRes) != true {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, res)
			}
		})
	}
}

func Test_processV1MessagesIDDelete(t *testing.T) {
	id := uuid.FromStringOrNil("e56b73fa-f2c0-11ef-a99b-fb5e1f39d249")

	tests := []struct {
		name string

		responseMessage *message.Message
		responseErr     error

		expectStatus int
		expectData   string
	}{
		{
			name: "normal",

			responseMessage: &message.Message{
				Identity: identity.Identity{ID: id},
			},

			expectStatus: 200,
			expectData:   `"id":"e56b73fa-f2c0-11ef-a99b-fb5e1f39d249"`,
		},
		{
			name: "not found",

			responseErr: cerrors.NotFound(commonoutline.ServiceNameAIManager, "MESSAGE_NOT_FOUND", "The message was not found."),

			expectStatus: 404,
			expectData:   `MESSAGE_NOT_FOUND`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()

			mockMessage := messagehandler.NewMockMessageHandler(mc)
			h := &listenHandler{messageHandler: mockMessage}

			mockMessage.EXPECT().Delete(gomock.Any(), id).Return(tt.responseMessage, tt.responseErr)
			res, err := h.processRequest(&sock.Request{
				URI:    "/v1/messages/" + id.String(),
				Method: sock.RequestMethodDelete,
			})
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			if res.StatusCode != tt.expectStatus {
				t.Errorf("Wrong status. expect: %d, got: %d", tt.expectStatus, res.StatusCode)
			}
			if !strings.Contains(string(res.Data), tt.expectData) {
				t.Errorf("Wrong data. expect to contain: %s, got: %s", tt.expectData, res.Data)
			}
		})
	}
}

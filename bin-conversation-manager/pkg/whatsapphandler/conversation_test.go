package whatsapphandler_test

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-conversation-manager/internal/convtitle"
	"monorepo/bin-conversation-manager/models/account"
	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/message"
	"monorepo/bin-conversation-manager/pkg/whatsapphandler"
)

const testSecret = "appsecret"

var (
	testOtherAccountID  = uuid.FromStringOrNil("19060000-0000-0000-0000-0000000000a2")
	testOtherCustomerID = uuid.FromStringOrNil("19060000-0000-0000-0000-0000000000c2")
	testNewID           = uuid.FromStringOrNil("19060000-0000-0000-0000-0000000000ff")
)

// testConversation returns a stored WhatsApp conversation. selfTarget is the receiving number.
func testConversation(id string, customerID, accountID uuid.UUID, dialogID, selfTarget string) conversation.Conversation {
	return conversation.Conversation{
		Identity:  commonidentity.Identity{ID: uuid.FromStringOrNil(id), CustomerID: customerID},
		AccountID: accountID,
		Type:      conversation.TypeWhatsApp,
		DialogID:  dialogID,
		Self:      commonaddress.Address{Type: commonaddress.TypeWhatsApp, Target: selfTarget},
		Peer:      commonaddress.Address{Type: commonaddress.TypeWhatsApp, Target: "+15550001906"},
	}
}

func testConversationFilters(ac *account.Account, waID string) map[conversation.Field]any {
	return map[conversation.Field]any{
		conversation.FieldCustomerID: ac.CustomerID,
		conversation.FieldType:       conversation.TypeWhatsApp,
		conversation.FieldDialogID:   waID,
		conversation.FieldDeleted:    false,
	}
}

func testMessageFilters(ac *account.Account, wamid string) map[message.Field]any {
	return map[message.Field]any{
		message.FieldCustomerID:    ac.CustomerID,
		message.FieldReferenceType: message.ReferenceTypeWhatsApp,
		message.FieldDirection:     message.DirectionIncoming,
		message.FieldTransactionID: wamid,
	}
}

// expectMessageCreate expects the message of the customer to be stored in the conversation.
func expectMessageCreate(rh *requesthandler.MockRequestHandler, ac *account.Account, cvID uuid.UUID, wamid string) {
	rh.EXPECT().ConversationV1MessageCreate(gomock.Any(), uuid.Nil, ac.CustomerID, cvID, message.DirectionIncoming, message.StatusDone, message.ReferenceTypeWhatsApp, uuid.Nil, wamid, "hi", gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&message.Message{TransactionID: wamid}, nil)
}

func Test_Hook_conversationSelection(t *testing.T) {
	const (
		waID    = "15550001906"
		wamid   = "wamid.select"
		display = "+1 555-000-1907" // stored as +15550001907

		idOwn    = "19060000-0000-0000-0000-000000000001"
		idOther  = "19060000-0000-0000-0000-000000000002"
		idEmpty  = "19060000-0000-0000-0000-000000000003"
		idSame   = "19060000-0000-0000-0000-000000000004"
		idSame2  = "19060000-0000-0000-0000-000000000005"
		idEmpty2 = "19060000-0000-0000-0000-000000000006"
	)

	ac := makeAccount(testSecret)
	row := func(id string, accountID uuid.UUID, selfTarget string) conversation.Conversation {
		return testConversation(id, ac.CustomerID, accountID, waID, selfTarget)
	}

	tests := []struct {
		name string

		display string
		rows    []conversation.Conversation // newest first

		expectCreate  bool
		expectAdopt   string // the conversation which gets the account
		updateFails   bool
		expectID      string
		expectAccount uuid.UUID
	}{
		{
			name:          "the conversation of the account wins over newer conversations without an account",
			display:       display,
			rows:          []conversation.Conversation{row(idSame, uuid.Nil, "+15550001907"), row(idOther, testOtherAccountID, "+15550001907"), row(idOwn, ac.ID, "+15550009999")},
			expectID:      idOwn,
			expectAccount: ac.ID,
		},
		{
			name:          "a conversation of another account of the customer is not used",
			display:       display,
			rows:          []conversation.Conversation{row(idOther, testOtherAccountID, "+15550001907")},
			expectCreate:  true,
			expectAccount: ac.ID,
		},
		{
			name:          "no conversation creates one",
			display:       display,
			expectCreate:  true,
			expectAccount: ac.ID,
		},
		{
			name:          "a conversation without an account and with the same number written differently is adopted",
			display:       display,
			rows:          []conversation.Conversation{row(idSame, uuid.Nil, "+15550001907")},
			expectAdopt:   idSame,
			expectID:      idSame,
			expectAccount: ac.ID,
		},
		{
			name:          "a stored number written differently is the same number",
			display:       "+15550001907",
			rows:          []conversation.Conversation{row(idSame, uuid.Nil, "+1 555-000-1907")},
			expectAdopt:   idSame,
			expectID:      idSame,
			expectAccount: ac.ID,
		},
		{
			name:          "a conversation without an account and with another number is not used",
			display:       display,
			rows:          []conversation.Conversation{row(idSame, uuid.Nil, "+15550009999")},
			expectCreate:  true,
			expectAccount: ac.ID,
		},
		{
			name:          "a conversation without an account and without a number is adopted",
			display:       display,
			rows:          []conversation.Conversation{row(idEmpty, uuid.Nil, "")},
			expectAdopt:   idEmpty,
			expectID:      idEmpty,
			expectAccount: ac.ID,
		},
		{
			name:          "the newest of the conversations without a number is adopted",
			display:       display,
			rows:          []conversation.Conversation{row(idEmpty, uuid.Nil, ""), row(idEmpty2, uuid.Nil, "")},
			expectAdopt:   idEmpty,
			expectID:      idEmpty,
			expectAccount: ac.ID,
		},
		{
			name:          "the same number wins over a newer conversation without a number, the newest of them",
			display:       display,
			rows:          []conversation.Conversation{row(idEmpty, uuid.Nil, ""), row(idSame, uuid.Nil, "+15550001907"), row(idSame2, uuid.Nil, "+15550001907")},
			expectAdopt:   idSame,
			expectID:      idSame,
			expectAccount: ac.ID,
		},
		{
			name:          "a webhook without a display number takes a conversation without a number",
			rows:          []conversation.Conversation{row(idSame, uuid.Nil, "+15550001907"), row(idEmpty, uuid.Nil, "")},
			expectAdopt:   idEmpty,
			expectID:      idEmpty,
			expectAccount: ac.ID,
		},
		{
			name:    "a dialog id which differs is not used",
			display: display,
			rows: []conversation.Conversation{
				testConversation(idOwn, ac.CustomerID, ac.ID, waID+" ", "+15550001907"),
			},
			expectCreate:  true,
			expectAccount: ac.ID,
		},
		{
			name:          "the message is stored when the account of an adopted conversation can not be set",
			display:       display,
			rows:          []conversation.Conversation{row(idSame, uuid.Nil, "+15550001907")},
			expectAdopt:   idSame,
			updateFails:   true,
			expectID:      idSame,
			expectAccount: uuid.Nil,
		},
		{
			name:          "the message is stored when the account of a new conversation can not be set",
			display:       display,
			expectCreate:  true,
			updateFails:   true,
			expectAccount: uuid.Nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			rh := requesthandler.NewMockRequestHandler(mc)
			h := whatsapphandler.NewWhatsAppHandler(rh)

			rh.EXPECT().ConversationV1MessageList(gomock.Any(), "", uint64(100), testMessageFilters(ac, wamid)).Return([]message.Message{}, nil)
			rh.EXPECT().ConversationV1ConversationList(gomock.Any(), "", uint64(100), testConversationFilters(ac, waID)).Return(tt.rows, nil)

			expectID := uuid.FromStringOrNil(tt.expectID)
			updateID := uuid.FromStringOrNil(tt.expectAdopt)
			if tt.expectCreate {
				expectID, updateID = testNewID, testNewID
				created := testConversation(testNewID.String(), ac.CustomerID, uuid.Nil, waID, tt.display)
				self := commonaddress.Address{Type: commonaddress.TypeWhatsApp, Target: tt.display, TargetName: "Me"}
				peer := commonaddress.Address{Type: commonaddress.TypeWhatsApp, Target: waID, TargetName: "Test User"}
				name, detail := convtitle.Build(conversation.TypeWhatsApp, peer)
				rh.EXPECT().ConversationV1ConversationCreate(gomock.Any(), ac.CustomerID, name, detail, conversation.TypeWhatsApp, waID, self, peer).Return(&created, nil)
			}
			if updateID != uuid.Nil {
				call := rh.EXPECT().ConversationV1ConversationUpdate(gomock.Any(), updateID, map[conversation.Field]any{conversation.FieldAccountID: ac.ID})
				if tt.updateFails {
					call.Return(nil, errDownstream)
				} else {
					// the answer still holds the previous value.
					stale := testConversation(updateID.String(), ac.CustomerID, uuid.Nil, waID, tt.display)
					call.Return(&stale, nil)
				}
			}
			expectMessageCreate(rh, ac, expectID, wamid)

			body := samplePayloadTo(tt.display, wamid, waID, "hi")
			res, err := h.Hook(context.Background(), ac, body, validSignature(t, testSecret, body))
			if err != nil {
				t.Fatalf("Hook() error = %v", err)
			}
			if len(res) != 1 {
				t.Fatalf("Hook() results = %d, want 1", len(res))
			}
			if res[0].Conversation.ID != expectID || res[0].Conversation.AccountID != tt.expectAccount {
				t.Errorf("Hook() conversation = %s of account %s, want %s of account %s", res[0].Conversation.ID, res[0].Conversation.AccountID, expectID, tt.expectAccount)
			}
		})
	}
}

// Another customer has the conversations and the message of the same numbers. The store honors the
// customer filter of the request, as the database does.
func Test_Hook_otherCustomer(t *testing.T) {
	const (
		waID  = "15550001906"
		wamid = "wamid.customers"
	)

	mc := gomock.NewController(t)
	rh := requesthandler.NewMockRequestHandler(mc)
	h := whatsapphandler.NewWhatsAppHandler(rh)
	ac := makeAccount(testSecret)

	stored := []conversation.Conversation{
		testConversation("19060000-0000-0000-0000-000000000011", testOtherCustomerID, testOtherAccountID, waID, "+15550001907"),
		testConversation("19060000-0000-0000-0000-000000000012", testOtherCustomerID, uuid.Nil, waID, "+15550001907"),
	}
	storedMessage := message.Message{Identity: commonidentity.Identity{CustomerID: testOtherCustomerID}, TransactionID: wamid}

	rh.EXPECT().ConversationV1MessageList(gomock.Any(), "", uint64(100), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ string, _ uint64, filters map[message.Field]any) ([]message.Message, error) {
			if customerID, ok := filters[message.FieldCustomerID]; ok && customerID != storedMessage.CustomerID {
				return []message.Message{}, nil
			}
			return []message.Message{storedMessage}, nil
		})
	rh.EXPECT().ConversationV1ConversationList(gomock.Any(), "", uint64(100), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ string, _ uint64, filters map[conversation.Field]any) ([]conversation.Conversation, error) {
			res := []conversation.Conversation{}
			for _, c := range stored {
				if customerID, ok := filters[conversation.FieldCustomerID]; ok && customerID != c.CustomerID {
					continue
				}
				res = append(res, c)
			}
			return res, nil
		})

	created := testConversation(testNewID.String(), ac.CustomerID, uuid.Nil, waID, "+15550001907")
	rh.EXPECT().ConversationV1ConversationCreate(gomock.Any(), ac.CustomerID, gomock.Any(), gomock.Any(), conversation.TypeWhatsApp, waID, gomock.Any(), gomock.Any()).Return(&created, nil)
	rh.EXPECT().ConversationV1ConversationUpdate(gomock.Any(), testNewID, gomock.Any()).Return(&created, nil)
	expectMessageCreate(rh, ac, testNewID, wamid)

	body := samplePayloadTo("+15550001907", wamid, waID, "hi")
	res, err := h.Hook(context.Background(), ac, body, validSignature(t, testSecret, body))
	if err != nil {
		t.Fatalf("Hook() error = %v", err)
	}
	if len(res) != 1 || res[0].Conversation.CustomerID != ac.CustomerID {
		t.Errorf("Hook() results = %v, want one in a conversation of the customer", res)
	}
}

func Test_Hook_duplicate(t *testing.T) {
	const (
		waID  = "15550001906"
		wamid = "wamid.ABC"
	)

	tests := []struct {
		name string

		messages []message.Message
		err      error

		expectStored bool
	}{
		{
			name:     "the message of the customer is stored once",
			messages: []message.Message{{TransactionID: wamid}},
		},
		{
			name:     "every row of the answer is compared",
			messages: []message.Message{{TransactionID: "wamid.abc"}, {TransactionID: wamid}},
		},
		{
			name:         "a message id which differs in case is another message",
			messages:     []message.Message{{TransactionID: "wamid.abc"}},
			expectStored: true,
		},
		{
			name:         "the message is stored when the lookup fails",
			err:          errDownstream,
			expectStored: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			rh := requesthandler.NewMockRequestHandler(mc)
			h := whatsapphandler.NewWhatsAppHandler(rh)
			ac := makeAccount(testSecret)

			rh.EXPECT().ConversationV1MessageList(gomock.Any(), "", uint64(100), testMessageFilters(ac, wamid)).Return(tt.messages, tt.err)
			expectCount := 0
			if tt.expectStored {
				expectCount = 1
				cv := testConversation("19060000-0000-0000-0000-000000000021", ac.CustomerID, ac.ID, waID, "")
				rh.EXPECT().ConversationV1ConversationList(gomock.Any(), "", uint64(100), testConversationFilters(ac, waID)).Return([]conversation.Conversation{cv}, nil)
				expectMessageCreate(rh, ac, cv.ID, wamid)
			}

			body := samplePayload(wamid, waID, "hi")
			res, err := h.Hook(context.Background(), ac, body, validSignature(t, testSecret, body))
			if err != nil {
				t.Fatalf("Hook() error = %v", err)
			}
			if len(res) != expectCount {
				t.Errorf("Hook() results = %d, want %d", len(res), expectCount)
			}
		})
	}
}

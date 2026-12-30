package conversationhandler

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/line/line-bot-sdk-go/v7/linebot"
	"go.uber.org/mock/gomock"

	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	fmactiveflow "monorepo/bin-flow-manager/models/activeflow"

	"monorepo/bin-conversation-manager/models/account"
	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/media"
	"monorepo/bin-conversation-manager/models/message"
	"monorepo/bin-conversation-manager/pkg/accounthandler"
	"monorepo/bin-conversation-manager/pkg/dbhandler"
	"monorepo/bin-conversation-manager/pkg/linehandler"
	"monorepo/bin-conversation-manager/pkg/messagehandler"
)

// lineStore is the shared state behind the conversation RPC mock and the database mock.
type lineStore struct {
	mu            sync.Mutex
	conversations map[uuid.UUID]*conversation.Conversation
	messages      map[uuid.UUID]*message.Message
	activeflows   []uuid.UUID
	locks         map[string]string
}

func (s *lineStore) lockTry(_ context.Context, key, token string, _ time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.locks[key]; ok {
		return false, nil
	}
	s.locks[key] = token
	return true, nil
}

func (s *lineStore) lockRelease(_ context.Context, key, token string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.locks[key] == token {
		delete(s.locks, key)
	}
	return nil
}

type lineFixture struct {
	ac      *account.Account
	store   *lineStore
	handler *conversationHandler

	mu     sync.Mutex
	pushes []string
}

// newLineFixture wires the real LINE, message and conversation handlers to a stateful store and a
// local fake of the LINE API. Nothing leaves the test process.
func newLineFixture(t *testing.T) *lineFixture {
	t.Helper()
	mc := gomock.NewController(t)

	f := &lineFixture{
		ac: &account.Account{
			Identity: commonidentity.Identity{
				ID:         uuid.FromStringOrNil("5f000000-0000-0000-0000-000000000001"),
				CustomerID: uuid.FromStringOrNil("5f000000-0000-0000-0000-000000000002"),
			},
			Type:          account.TypeLine,
			Secret:        "test-secret",
			Token:         "test-token",
			MessageFlowID: uuid.FromStringOrNil("5f000000-0000-0000-0000-000000000003"),
		},
		store: &lineStore{
			conversations: map[uuid.UUID]*conversation.Conversation{},
			messages:      map[uuid.UUID]*message.Message{},
			locks:         map[string]string{},
		},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasPrefix(r.URL.Path, "/v2/bot/profile/") {
			_, _ = w.Write([]byte(`{"displayName":"Test User"}`))
			return
		}
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.pushes = append(f.pushes, r.URL.Path+" "+string(body))
		f.mu.Unlock()
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(server.Close)

	st := f.store
	req := requesthandler.NewMockRequestHandler(mc)
	db := dbhandler.NewMockDBHandler(mc)
	notify := notifyhandler.NewMockNotifyHandler(mc)
	accounts := accounthandler.NewMockAccountHandler(mc)

	notify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
	accounts.EXPECT().Get(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID) (*account.Account, error) {
		if id != f.ac.ID {
			return nil, fmt.Errorf("account not found")
		}
		return f.ac, nil
	}).AnyTimes()

	req.EXPECT().ConversationV1ConversationList(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ string, _ uint64, filters map[conversation.Field]any) ([]conversation.Conversation, error) {
			st.mu.Lock()
			res := []conversation.Conversation{}
			for _, c := range st.conversations {
				if strings.EqualFold(c.DialogID, filters[conversation.FieldDialogID].(string)) {
					res = append(res, *c)
				}
			}
			st.mu.Unlock()

			// a concurrent event of the dialog would miss a conversation being created, without the lock.
			time.Sleep(30 * time.Millisecond)
			return res, nil
		}).AnyTimes()
	req.EXPECT().ConversationV1ConversationCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, customerID uuid.UUID, name, detail string, typ conversation.Type, dialogID string, self, peer commonaddress.Address) (*conversation.Conversation, error) {
			st.mu.Lock()
			defer st.mu.Unlock()
			c := &conversation.Conversation{
				Identity: commonidentity.Identity{ID: uuid.Must(uuid.NewV4()), CustomerID: customerID},
				Name:     name,
				Detail:   detail,
				Type:     typ,
				DialogID: dialogID,
				Self:     self,
				Peer:     peer,
			}
			st.conversations[c.ID] = c
			res := *c
			return &res, nil
		}).AnyTimes()
	req.EXPECT().ConversationV1ConversationUpdate(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, id uuid.UUID, fields map[conversation.Field]any) (*conversation.Conversation, error) {
			st.mu.Lock()
			defer st.mu.Unlock()
			st.conversations[id].AccountID = fields[conversation.FieldAccountID].(uuid.UUID)
			res := *st.conversations[id]
			return &res, nil
		}).AnyTimes()
	req.EXPECT().ConversationV1MessageList(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ string, _ uint64, filters map[message.Field]any) ([]message.Message, error) {
			st.mu.Lock()
			res := []message.Message{}
			for _, m := range st.messages {
				if m.TransactionID == filters[message.FieldTransactionID].(string) {
					res = append(res, *m)
				}
			}
			st.mu.Unlock()

			// a concurrent delivery of the message would miss it being stored, without the lock.
			time.Sleep(30 * time.Millisecond)
			return res, nil
		}).AnyTimes()
	req.EXPECT().ConversationV1MessageCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _ uuid.UUID, customerID, conversationID uuid.UUID, direction message.Direction, status message.Status, referenceType message.ReferenceType, _ uuid.UUID, transactionID, text string, _ []media.Media, _, _ commonaddress.Address) (*message.Message, error) {
			st.mu.Lock()
			defer st.mu.Unlock()
			m := &message.Message{
				Identity:       commonidentity.Identity{ID: uuid.Must(uuid.NewV4()), CustomerID: customerID},
				ConversationID: conversationID,
				Direction:      direction,
				Status:         status,
				ReferenceType:  referenceType,
				TransactionID:  transactionID,
				Text:           text,
			}
			st.messages[m.ID] = m
			res := *m
			return &res, nil
		}).AnyTimes()

	req.EXPECT().FlowV1ActiveflowCreate(gomock.Any(), gomock.Any(), f.ac.CustomerID, f.ac.MessageFlowID, fmactiveflow.ReferenceTypeConversation, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, _, _, _ uuid.UUID, _ fmactiveflow.ReferenceType, conversationID, _ uuid.UUID, _ any, _ any, _ any) (*fmactiveflow.Activeflow, error) {
			st.mu.Lock()
			defer st.mu.Unlock()
			st.activeflows = append(st.activeflows, conversationID)
			return &fmactiveflow.Activeflow{Identity: commonidentity.Identity{ID: uuid.Must(uuid.NewV4())}}, nil
		}).AnyTimes()
	req.EXPECT().FlowV1VariableSetVariable(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	req.EXPECT().FlowV1ActiveflowExecute(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()

	db.EXPECT().ConversationGet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID) (*conversation.Conversation, error) {
		st.mu.Lock()
		defer st.mu.Unlock()
		res := *st.conversations[id]
		return &res, nil
	}).AnyTimes()
	db.EXPECT().MessageCreate(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, m *message.Message) error {
		st.mu.Lock()
		defer st.mu.Unlock()
		tmp := *m
		st.messages[m.ID] = &tmp
		return nil
	}).AnyTimes()
	db.EXPECT().MessageGet(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID) (*message.Message, error) {
		st.mu.Lock()
		defer st.mu.Unlock()
		res := *st.messages[id]
		return &res, nil
	}).AnyTimes()
	db.EXPECT().MessageUpdate(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, id uuid.UUID, fields map[message.Field]any) error {
		st.mu.Lock()
		defer st.mu.Unlock()
		st.messages[id].Status = fields[message.FieldStatus].(message.Status)
		return nil
	}).AnyTimes()

	db.EXPECT().HookLockTry(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(st.lockTry).AnyTimes()
	db.EXPECT().HookLockRelease(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(st.lockRelease).AnyTimes()

	line := linehandler.NewLineHandler(req, db, "", linebot.WithEndpointBase(server.URL))
	messages := messagehandler.NewMessageHandler(db, notify, req, accounts, line, nil, nil, nil)
	f.handler = NewConversationHandler(db, notify, req, accounts, messages, line, nil, nil, nil).(*conversationHandler)

	return f
}

func (f *lineFixture) hook(t *testing.T, events ...string) {
	t.Helper()
	uri := "/v1.0/conversation/accounts/" + f.ac.ID.String()
	data := `{"events":[` + strings.Join(events, ",") + `]}`
	if err := f.handler.Hook(context.Background(), uri, "POST", lineSignature(f.ac.Secret, data), []byte(data)); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
}

// only returns the single stored conversation.
func (f *lineFixture) only(t *testing.T) conversation.Conversation {
	t.Helper()
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	if len(f.store.conversations) != 1 {
		t.Fatalf("Wrong conversation count. expect: 1, got: %d", len(f.store.conversations))
	}
	for _, c := range f.store.conversations {
		return *c
	}
	return conversation.Conversation{}
}

func (f *lineFixture) flowCount() int {
	f.store.mu.Lock()
	defer f.store.mu.Unlock()
	return len(f.store.activeflows)
}

const (
	lineFollow = `{"type":"follow","source":{"type":"user","userId":"Utest-user"}}`
	lineText   = `{"type":"message","source":{"type":"user","userId":"Utest-user"},"message":{"type":"text","id":"100","text":"hello"}}`
)

func Test_Hook_line_followThenMessage(t *testing.T) {
	f := newLineFixture(t)

	f.hook(t, lineFollow)
	if cv := f.only(t); cv.AccountID != f.ac.ID {
		t.Errorf("Wrong account id. expect: %s, got: %s", f.ac.ID, cv.AccountID)
	}

	f.hook(t, lineText)
	f.only(t)
	if f.flowCount() != 1 {
		t.Errorf("Wrong flow count. expect: 1, got: %d", f.flowCount())
	}
}

func Test_Hook_line_firstMessage(t *testing.T) {
	f := newLineFixture(t)

	f.hook(t, lineText)
	if cv := f.only(t); cv.AccountID != f.ac.ID {
		t.Errorf("Wrong account id. expect: %s, got: %s", f.ac.ID, cv.AccountID)
	}
	if f.flowCount() != 1 {
		t.Errorf("Wrong flow count. expect: 1, got: %d", f.flowCount())
	}

	// the same message again is neither stored nor run.
	f.hook(t, lineText)
	if len(f.store.messages) != 1 || f.flowCount() != 1 {
		t.Errorf("Wrong duplicate handling. messages: %d, flows: %d", len(f.store.messages), f.flowCount())
	}
}

// Test_Hook_line_followAndMessageConcurrent checks that a follow and a first message arriving together
// make one conversation.
func Test_Hook_line_followAndMessageConcurrent(t *testing.T) {
	f := newLineFixture(t)

	var wg sync.WaitGroup
	for _, e := range []string{lineFollow, lineText} {
		wg.Add(1)
		go func(e string) {
			defer wg.Done()
			f.hook(t, e)
		}(e)
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("timeout")
	}

	if cv := f.only(t); cv.AccountID != f.ac.ID {
		t.Errorf("Wrong account id. expect: %s, got: %s", f.ac.ID, cv.AccountID)
	}
}

// Test_Hook_line_redeliveryConcurrent checks that a message delivered twice at once is stored and run once.
func Test_Hook_line_redeliveryConcurrent(t *testing.T) {
	f := newLineFixture(t)
	f.hook(t, lineFollow)

	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f.hook(t, lineText)
		}()
	}
	wg.Wait()

	if len(f.store.messages) != 1 || f.flowCount() != 1 {
		t.Errorf("Wrong duplicate handling. messages: %d, flows: %d", len(f.store.messages), f.flowCount())
	}
}

func Test_MessageSend_line_reply(t *testing.T) {
	f := newLineFixture(t)

	f.hook(t, lineFollow)
	cv := f.only(t)

	m, err := f.handler.MessageSend(context.Background(), cv.ID, "reply", nil)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if m.Status != message.StatusDone {
		t.Errorf("Wrong status. expect: %s, got: %s", message.StatusDone, m.Status)
	}
	if len(f.pushes) != 1 || !strings.HasPrefix(f.pushes[0], "/v2/bot/message/push ") || !strings.Contains(f.pushes[0], `"to":"Utest-user"`) {
		t.Errorf("Wrong push. got: %v", f.pushes)
	}
}

package linehandler

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	"github.com/line/line-bot-sdk-go/v7/linebot"
	"go.uber.org/mock/gomock"

	commonaddress "monorepo/bin-common-handler/models/address"
	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-conversation-manager/models/account"
	"monorepo/bin-conversation-manager/models/conversation"
	"monorepo/bin-conversation-manager/models/media"
	"monorepo/bin-conversation-manager/models/message"
)

var (
	testAccountID      = testHookAccount().ID
	testOtherAccountID = uuid.FromStringOrNil("a1000000-0000-0000-0000-0000000000ff")
)

const (
	textEventData   = `{"events":[{"type":"message","source":{"type":"user","userId":"Utest-user"},"message":{"type":"text","id":"1","text":"hello"}}]}`
	followEventData = `{"events":[{"type":"follow","source":{"type":"user","userId":"Utest-user"}}]}`
)

func testConversation(id string, accountID uuid.UUID, dialogID string) conversation.Conversation {
	return conversation.Conversation{
		Identity:  commonidentity.Identity{ID: uuid.FromStringOrNil(id), CustomerID: testHookAccount().CustomerID},
		Type:      conversation.TypeLine,
		AccountID: accountID,
		DialogID:  dialogID,
	}
}

// profileServer is a local fake of the LINE profile API. It answers after the delay with the status.
func profileServer(t *testing.T, status int, delay time.Duration) linebot.ClientOption {
	t.Helper()
	done := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(delay):
		case <-done:
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"displayName":"Test User"}`))
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(done) })

	return linebot.WithEndpointBase(server.URL)
}

func expectMessageCreate(req *requesthandler.MockRequestHandler, conversationID any, transactionID string, err error) {
	req.EXPECT().ConversationV1MessageCreate(gomock.Any(), gomock.Any(), gomock.Any(), conversationID, message.DirectionIncoming, message.StatusDone, message.ReferenceTypeLine, gomock.Any(), transactionID, gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
		Return(&message.Message{}, err)
}

// Test_findConversation checks the order of the resolution: the conversation of the account, then one
// without an account (which gets the account), then none.
func Test_findConversation(t *testing.T) {
	own := testConversation("c2000000-0000-0000-0000-000000000001", testAccountID, "Utest-user")
	free := testConversation("c2000000-0000-0000-0000-000000000002", uuid.Nil, "Utest-user")
	other := testConversation("c2000000-0000-0000-0000-000000000003", testOtherAccountID, "Utest-user")
	otherCase := testConversation("c2000000-0000-0000-0000-000000000004", testAccountID, "utest-USER")

	tests := []struct {
		name string
		list []conversation.Conversation

		expectAdopt uuid.UUID
		expectID    uuid.UUID
	}{
		{"own conversation wins over one without account", []conversation.Conversation{free, other, own}, uuid.Nil, own.ID},
		{"conversation without account is adopted", []conversation.Conversation{other, free}, free.ID, free.ID},
		{"conversation of another account is not used", []conversation.Conversation{other}, uuid.Nil, uuid.Nil},
		{"dialog id is case sensitive", []conversation.Conversation{otherCase}, uuid.Nil, uuid.Nil},
		{"none", []conversation.Conversation{}, uuid.Nil, uuid.Nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			req := requesthandler.NewMockRequestHandler(mc)
			h := newTestHandler(req, newTestLocker())

			req.EXPECT().ConversationV1ConversationList(gomock.Any(), "", uint64(100), gomock.Any()).Return(tt.list, nil)
			if tt.expectAdopt != uuid.Nil {
				updated := free
				req.EXPECT().ConversationV1ConversationUpdate(gomock.Any(), tt.expectAdopt, map[conversation.Field]any{conversation.FieldAccountID: testAccountID}).Return(&updated, nil)
			}

			res, err := h.findConversation(context.Background(), testHookAccount(), "Utest-user")
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if tt.expectID == uuid.Nil {
				if res != nil {
					t.Errorf("Wrong match. expect: nil, got: %v", res)
				}
				return
			}
			if res == nil || res.ID != tt.expectID || res.AccountID != testAccountID {
				t.Errorf("Wrong conversation. got: %v", res)
			}
		})
	}
}

// Test_Hook_failurePaths checks that a failing helper does not drop the message.
func Test_Hook_failurePaths(t *testing.T) {
	own := testConversation("c3000000-0000-0000-0000-000000000001", testAccountID, "Utest-user")

	tests := []struct {
		name string

		locker    func(l *testLocker)
		dupErr    error
		updateErr error
		exists    bool

		expectAccountID uuid.UUID
		expectTries     int
		expectReleases  int
	}{
		{name: "busy lock", locker: func(l *testLocker) { l.busy = true }, exists: true, expectAccountID: testAccountID},
		{name: "lock store error", locker: func(l *testLocker) { l.tryErr = fmt.Errorf("down") }, exists: true, expectAccountID: testAccountID, expectTries: 1, expectReleases: 1},
		{name: "hanging lock store", locker: func(l *testLocker) { l.hang = true }, exists: true, expectAccountID: testAccountID, expectTries: 1, expectReleases: 1},
		{name: "release error", locker: func(l *testLocker) { l.releaseErr = fmt.Errorf("down") }, exists: true, expectAccountID: testAccountID, expectTries: 1, expectReleases: 1},
		{name: "duplicate lookup error", dupErr: fmt.Errorf("down"), exists: true, expectAccountID: testAccountID, expectTries: 1, expectReleases: 1},
		{name: "account update error", updateErr: fmt.Errorf("down"), expectAccountID: uuid.Nil, expectTries: 1, expectReleases: 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			req := requesthandler.NewMockRequestHandler(mc)
			locker := newTestLocker()
			if tt.locker != nil {
				tt.locker(locker)
			}
			h := NewLineHandler(req, locker, "", profileServer(t, http.StatusOK, 0)).(*lineHandler)
			h.budget = 50 * time.Millisecond
			h.lockStep = 10 * time.Millisecond
			h.lockTryTimeout = 20 * time.Millisecond

			req.EXPECT().ConversationV1MessageList(gomock.Any(), "", uint64(100), gomock.Any()).Return(nil, tt.dupErr)
			list := []conversation.Conversation{}
			if tt.exists {
				list = append(list, own)
			}
			req.EXPECT().ConversationV1ConversationList(gomock.Any(), "", uint64(100), gomock.Any()).Return(list, nil)
			if !tt.exists {
				created := testConversation("c3000000-0000-0000-0000-000000000002", uuid.Nil, "Utest-user")
				req.EXPECT().ConversationV1ConversationCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), conversation.TypeLine, "Utest-user", gomock.Any(), gomock.Any()).Return(&created, nil)
				req.EXPECT().ConversationV1ConversationUpdate(gomock.Any(), created.ID, gomock.Any()).Return(nil, tt.updateErr)
			}
			expectMessageCreate(req, gomock.Any(), "1", nil)

			res, err := hookSigned(context.Background(), h, testHookAccount(), []byte(textEventData))
			if err != nil || len(res) != 1 {
				t.Fatalf("Wrong match. res: %v, err: %v", res, err)
			}
			if res[0].Conversation.AccountID != tt.expectAccountID {
				t.Errorf("Wrong account id. expect: %s, got: %s", tt.expectAccountID, res[0].Conversation.AccountID)
			}

			for i := 0; i < tt.expectReleases; i++ {
				select {
				case <-locker.released:
				case <-time.After(time.Second):
					t.Fatalf("Wrong match. expect: release")
				}
			}
			locker.mu.Lock()
			defer locker.mu.Unlock()
			if tt.expectTries > 0 && locker.tries != tt.expectTries {
				t.Errorf("Wrong tries. expect: %d, got: %d", tt.expectTries, locker.tries)
			}
			if locker.releases != tt.expectReleases {
				t.Errorf("Wrong releases. expect: %d, got: %d", tt.expectReleases, locker.releases)
			}
		})
	}
}

// Test_Hook_profile checks that the first message is stored when the profile can not be read in time,
// and that the lookup follows the time limit.
func Test_Hook_profile(t *testing.T) {
	tests := []struct {
		name   string
		status int
		delay  time.Duration
		budget time.Duration

		expectName string
	}{
		{"profile", http.StatusOK, 0, time.Second, "Test User"},
		{"profile error", http.StatusNotFound, 0, time.Second, ""},
		{"slow profile", http.StatusOK, time.Minute, 100 * time.Millisecond, ""},
		{"no time left", http.StatusOK, 0, 0, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			req := requesthandler.NewMockRequestHandler(mc)
			locker := newTestLocker()
			h := NewLineHandler(req, locker, "", profileServer(t, tt.status, tt.delay)).(*lineHandler)
			h.budget = tt.budget

			created := testConversation("c4000000-0000-0000-0000-000000000001", uuid.Nil, "Utest-user")
			peer := commonaddress.Address{Type: commonaddress.TypeLine, Target: "Utest-user", TargetName: tt.expectName}
			req.EXPECT().ConversationV1MessageList(gomock.Any(), "", uint64(100), gomock.Any()).Return(nil, nil)
			req.EXPECT().ConversationV1ConversationList(gomock.Any(), "", uint64(100), gomock.Any()).Return(nil, nil)
			req.EXPECT().ConversationV1ConversationCreate(gomock.Any(), testHookAccount().CustomerID, gomock.Any(), gomock.Any(), conversation.TypeLine, "Utest-user", gomock.Any(), peer).Return(&created, nil)
			req.EXPECT().ConversationV1ConversationUpdate(gomock.Any(), created.ID, gomock.Any()).Return(&created, nil)
			req.EXPECT().ConversationV1MessageCreate(gomock.Any(), gomock.Any(), gomock.Any(), created.ID, message.DirectionIncoming, message.StatusDone, message.ReferenceTypeLine, gomock.Any(), "1", gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).
				DoAndReturn(func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, message.Direction, message.Status, message.ReferenceType, uuid.UUID, string, string, []media.Media, commonaddress.Address, commonaddress.Address) (*message.Message, error) {
					// the lock is held until the message is stored.
					if n := locker.heldCount(); n != 1 {
						t.Errorf("Wrong held locks. expect: 1, got: %d", n)
					}
					return &message.Message{}, nil
				})

			start := time.Now()
			res, err := hookSigned(context.Background(), h, testHookAccount(), []byte(textEventData))
			if err != nil || len(res) != 1 {
				t.Fatalf("Wrong match. res: %v, err: %v", res, err)
			}
			if d := time.Since(start); d > 5*time.Second {
				t.Errorf("Wrong duration. got: %s", d)
			}
			if n := locker.heldCount(); n != 0 {
				t.Errorf("Wrong held locks. expect: 0, got: %d", n)
			}
		})
	}
}

// Test_lock_budget checks that the events of one webhook share the waiting time.
func Test_lock_budget(t *testing.T) {
	locker := newTestLocker()
	locker.busy = true
	h := newTestHandler(nil, locker)
	h.lockStep = 10 * time.Millisecond
	budget := &waitBudget{left: 100 * time.Millisecond}

	start := time.Now()
	for range 5 {
		h.lock(context.Background(), budget, "key")()
	}

	if d := time.Since(start); d > time.Second {
		t.Errorf("Wrong duration. got: %s", d)
	}
	if budget.left > h.lockStep {
		t.Errorf("Wrong budget. got: %s", budget.left)
	}
	// every event tries at least once.
	if locker.tries < 5 {
		t.Errorf("Wrong tries. got: %d", locker.tries)
	}
	if locker.releases != 0 {
		t.Errorf("Wrong releases. got: %d", locker.releases)
	}
}

// Test_lock_wait checks that a busy lock is taken once it is free.
func Test_lock_wait(t *testing.T) {
	locker := newTestLocker()
	locker.held["key"] = "another"
	h := newTestHandler(nil, locker)
	h.lockStep = 10 * time.Millisecond

	go func() {
		time.Sleep(50 * time.Millisecond)
		_ = locker.HookLockRelease(context.Background(), "key", "another")
	}()

	release := h.lock(context.Background(), testBudget(), "key")
	locker.mu.Lock()
	_, held := locker.held["key"]
	locker.mu.Unlock()
	if !held {
		t.Errorf("Wrong match. expect: the lock is taken")
	}

	release()
	locker.mu.Lock()
	defer locker.mu.Unlock()
	if len(locker.held) != 0 {
		t.Errorf("Wrong match. expect: released, got: %v", locker.held)
	}
}

// Test_Hook_notStored checks the webhooks that store nothing.
func Test_Hook_notStored(t *testing.T) {
	own := testConversation("c5000000-0000-0000-0000-000000000001", testAccountID, "Utest-user")
	deletedTime := time.Now()

	tests := []struct {
		name    string
		account func() *account.Account
		data    string
		setup   func(req *requesthandler.MockRequestHandler)

		expectErr bool
	}{
		{
			name: "deleted account",
			account: func() *account.Account {
				ac := testHookAccount()
				ac.TMDelete = &deletedTime
				return ac
			},
			data:      textEventData,
			expectErr: true,
		},
		{
			name: "duplicate message",
			data: textEventData,
			setup: func(req *requesthandler.MockRequestHandler) {
				req.EXPECT().ConversationV1MessageList(gomock.Any(), "", uint64(100), gomock.Any()).Return([]message.Message{{TransactionID: "1"}}, nil)
			},
		},
		{
			name: "follow of an existing conversation",
			data: followEventData,
			setup: func(req *requesthandler.MockRequestHandler) {
				req.EXPECT().ConversationV1ConversationList(gomock.Any(), "", uint64(100), gomock.Any()).Return([]conversation.Conversation{own}, nil)
			},
		},
		{
			name: "follow of a group",
			data: `{"events":[{"type":"follow","source":{"type":"group","groupId":"Gtest"}}]}`,
		},
		{
			name: "conversation lookup error on follow",
			data: followEventData,
			setup: func(req *requesthandler.MockRequestHandler) {
				req.EXPECT().ConversationV1ConversationList(gomock.Any(), "", uint64(100), gomock.Any()).Return(nil, fmt.Errorf("down"))
			},
		},
		{
			name: "conversation create error",
			data: followEventData,
			setup: func(req *requesthandler.MockRequestHandler) {
				req.EXPECT().ConversationV1ConversationList(gomock.Any(), "", uint64(100), gomock.Any()).Return(nil, nil)
				req.EXPECT().ConversationV1ConversationCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, fmt.Errorf("down"))
			},
		},
		{
			name: "conversation create error on message",
			data: textEventData,
			setup: func(req *requesthandler.MockRequestHandler) {
				req.EXPECT().ConversationV1MessageList(gomock.Any(), "", uint64(100), gomock.Any()).Return(nil, nil)
				req.EXPECT().ConversationV1ConversationList(gomock.Any(), "", uint64(100), gomock.Any()).Return(nil, nil)
				req.EXPECT().ConversationV1ConversationCreate(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, fmt.Errorf("down"))
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			req := requesthandler.NewMockRequestHandler(mc)
			if tt.setup != nil {
				tt.setup(req)
			}
			// the account has no usable server: the profile lookup fails without leaving the process.
			locker := newTestLocker()
			h := NewLineHandler(req, locker, "", profileServer(t, http.StatusNotFound, 0))

			ac := testHookAccount()
			if tt.account != nil {
				ac = tt.account()
			}

			res, err := hookSigned(context.Background(), h, ac, []byte(tt.data))
			if (err != nil) != tt.expectErr {
				t.Errorf("Wrong error. expect: %v, got: %v", tt.expectErr, err)
			}
			if len(res) != 0 {
				t.Errorf("Wrong match. expect: no result, got: %v", res)
			}
			if n := locker.heldCount(); n != 0 {
				t.Errorf("Wrong held locks. expect: 0, got: %d", n)
			}
		})
	}
}

// Test_Hook_messageTypes checks that every message type is stored with its message id, and that only a
// text gives a result.
func Test_Hook_messageTypes(t *testing.T) {
	own := testConversation("c6000000-0000-0000-0000-000000000001", testAccountID, "Utest-user")

	tests := []struct {
		message      string
		expectResult int
	}{
		{`{"type":"text","id":"10","text":"hi"}`, 1},
		{`{"type":"image","id":"10","contentProvider":{"type":"line"}}`, 0},
		{`{"type":"video","id":"10","contentProvider":{"type":"line"}}`, 0},
		{`{"type":"audio","id":"10","contentProvider":{"type":"line"}}`, 0},
		{`{"type":"file","id":"10","fileName":"a.txt","fileSize":1}`, 0},
		{`{"type":"location","id":"10","latitude":1,"longitude":1}`, 0},
		{`{"type":"sticker","id":"10","packageId":"1","stickerId":"1"}`, 0},
	}

	for _, tt := range tests {
		t.Run(tt.message, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			req := requesthandler.NewMockRequestHandler(mc)
			h := newTestHandler(req, newTestLocker())

			req.EXPECT().ConversationV1MessageList(gomock.Any(), "", uint64(100), gomock.Any()).Return(nil, nil)
			req.EXPECT().ConversationV1ConversationList(gomock.Any(), "", uint64(100), gomock.Any()).Return([]conversation.Conversation{own}, nil)
			expectMessageCreate(req, own.ID, "10", nil)

			data := `{"events":[{"type":"message","source":{"type":"user","userId":"Utest-user"},"message":` + tt.message + `}]}`
			res, err := hookSigned(context.Background(), h, testHookAccount(), []byte(data))
			if err != nil || len(res) != tt.expectResult {
				t.Errorf("Wrong match. res: %v, err: %v", res, err)
			}
		})
	}
}

// Test_getMessageID_unknown checks that a message without an id gives none, which skips the duplicate check.
func Test_getMessageID_unknown(t *testing.T) {
	if res := getMessageID(&linebot.TemplateMessage{}); res != "" {
		t.Errorf("Wrong match. expect: empty, got: %s", res)
	}
}

// Test_lock_storeDown checks that a failed lock store is not waited for again by the same webhook.
func Test_lock_storeDown(t *testing.T) {
	locker := newTestLocker()
	locker.tryErr = fmt.Errorf("down")
	h := newTestHandler(nil, locker)
	budget := testBudget()

	h.lock(context.Background(), budget, "key1")()
	h.lock(context.Background(), budget, "key2")()

	select {
	case <-locker.released:
	case <-time.After(time.Second):
		t.Fatalf("Wrong match. expect: release")
	}
	locker.mu.Lock()
	defer locker.mu.Unlock()
	if locker.tries != 1 || locker.releases != 1 {
		t.Errorf("Wrong match. tries: %d, releases: %d", locker.tries, locker.releases)
	}
}

// Test_NewLineHandler_limits checks the default limits: the waiting of one webhook stays within the
// 3 seconds of the hook request, and the lock outlives the storage requests made under it.
func Test_NewLineHandler_limits(t *testing.T) {
	h := NewLineHandler(nil, nil, "").(*lineHandler)

	if h.budget != 2*time.Second || h.profileTimeout != time.Second || h.lockTryTimeout != 200*time.Millisecond || h.lockStep != 100*time.Millisecond {
		t.Errorf("Wrong limits. budget: %s, profile: %s, try: %s, step: %s", h.budget, h.profileTimeout, h.lockTryTimeout, h.lockStep)
	}
	if h.lockTTL != 2*time.Minute {
		t.Errorf("Wrong lock ttl. got: %s", h.lockTTL)
	}
}

// Test_Hook_sharedBudget checks that the events of one webhook wait for one budget together.
func Test_Hook_sharedBudget(t *testing.T) {
	mc := gomock.NewController(t)
	defer mc.Finish()
	req := requesthandler.NewMockRequestHandler(mc)
	locker := newTestLocker()
	locker.busy = true
	h := newTestHandler(req, locker)
	h.budget = 300 * time.Millisecond
	h.lockStep = 10 * time.Millisecond

	own := testConversation("c7000000-0000-0000-0000-000000000001", testAccountID, "Utest-user")
	req.EXPECT().ConversationV1ConversationList(gomock.Any(), "", uint64(100), gomock.Any()).Return([]conversation.Conversation{own}, nil).Times(6)

	event := `{"type":"follow","source":{"type":"user","userId":"Utest-user"}}`
	data := `{"events":[` + strings.Repeat(event+",", 5) + event + `]}`

	start := time.Now()
	if _, err := hookSigned(context.Background(), h, testHookAccount(), []byte(data)); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	// a budget for each event would take 1.8 seconds.
	if d := time.Since(start); d > time.Second {
		t.Errorf("Wrong duration. got: %s", d)
	}
}

// Test_getPeerWithinBudget checks that one lookup has its own limit and takes from the budget.
func Test_getPeerWithinBudget(t *testing.T) {
	h := NewLineHandler(nil, nil, "", profileServer(t, http.StatusOK, time.Minute)).(*lineHandler)
	h.profileTimeout = 100 * time.Millisecond
	budget := &waitBudget{left: 30 * time.Second}

	start := time.Now()
	res := h.getPeerWithinBudget(context.Background(), testHookAccount(), budget, "Utest-user")

	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("Wrong duration. got: %s", d)
	}
	if res.TargetName != "" || res.Target != "Utest-user" {
		t.Errorf("Wrong peer. got: %v", res)
	}
	if budget.left > 30*time.Second-100*time.Millisecond {
		t.Errorf("Wrong budget. got: %s", budget.left)
	}
}

// Test_lock_keyAndRelease checks the key of the lock, and that the release does not follow the
// cancellation of the request.
func Test_lock_keyAndRelease(t *testing.T) {
	locker := newTestLocker()
	h := newTestHandler(nil, locker)
	ctx, cancel := context.WithCancel(context.Background())

	release := h.lock(ctx, testBudget(), lockKey(testHookAccount(), "Utest-user"))
	cancel()
	release()

	if expect := "conversation:line:" + testAccountID.String() + ":Utest-user"; locker.lastKey != expect {
		t.Errorf("Wrong key. expect: %s, got: %s", expect, locker.lastKey)
	}
	if locker.lastTTL != defaultLockTTL {
		t.Errorf("Wrong ttl. got: %s", locker.lastTTL)
	}
	if locker.releaseCtxErr != nil {
		t.Errorf("Wrong release context. got: %v", locker.releaseCtxErr)
	}
}

// Test_lock_storeErrorDoesNotWait checks that the release after a failed try does not stall the request.
func Test_lock_storeErrorDoesNotWait(t *testing.T) {
	locker := newTestLocker()
	locker.tryErr = fmt.Errorf("down")
	locker.releaseBlock = make(chan struct{})
	h := newTestHandler(nil, locker)

	done := make(chan struct{})
	go func() {
		h.lock(context.Background(), testBudget(), "key")()
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Errorf("Wrong match. expect: the lock returns")
	}
	close(locker.releaseBlock)
	<-locker.released
}

// Test_isDuplicate checks that the message id is compared exactly, which the database does not.
func Test_isDuplicate(t *testing.T) {
	tests := []struct {
		name   string
		stored string
		expect bool
	}{
		{"same", "abc", true},
		{"other case", "ABC", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mc := gomock.NewController(t)
			defer mc.Finish()
			req := requesthandler.NewMockRequestHandler(mc)
			h := newTestHandler(req, newTestLocker())

			req.EXPECT().ConversationV1MessageList(gomock.Any(), "", uint64(100), gomock.Any()).Return([]message.Message{{TransactionID: tt.stored}}, nil)

			if res := h.isDuplicate(context.Background(), testHookAccount(), "abc"); res != tt.expect {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expect, res)
			}
		})
	}
}

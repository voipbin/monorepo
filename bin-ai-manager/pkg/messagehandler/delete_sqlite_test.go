package messagehandler

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	_ "github.com/mattn/go-sqlite3"
	"go.uber.org/mock/gomock"

	"monorepo/bin-ai-manager/models/aicall"
	"monorepo/bin-ai-manager/models/message"
	"monorepo/bin-ai-manager/pkg/cachehandler"
	"monorepo/bin-ai-manager/pkg/dbhandler"
	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/notifyhandler"
	"monorepo/bin-common-handler/pkg/requesthandler"
	"monorepo/bin-common-handler/pkg/utilhandler"
	cvmessage "monorepo/bin-conversation-manager/models/message"
	pmmessage "monorepo/bin-pipecat-manager/models/message"
	pmpipecatcall "monorepo/bin-pipecat-manager/models/pipecatcall"
)

// deleteHarness runs the message handler on a real dbhandler, so the tests see
// what the queries do with soft deleted rows.
type deleteHarness struct {
	t   *testing.T
	h   *messageHandler
	req *requesthandler.MockRequestHandler

	customerID uuid.UUID
	aicallID   uuid.UUID
}

func newDeleteHarness(t *testing.T) *deleteHarness {
	t.Helper()
	mc := gomock.NewController(t)

	script, err := os.ReadFile("../../scripts/database_scripts_test/table_ai_messages.sql")
	if err != nil {
		t.Fatalf("could not read the test schema. err: %v", err)
	}
	conn, err := sql.Open("sqlite3", fmt.Sprintf("file:delete_%s?mode=memory&cache=shared", strings.ReplaceAll(uuid.Must(uuid.NewV4()).String(), "-", "")))
	if err != nil {
		t.Fatalf("could not open sqlite. err: %v", err)
	}
	conn.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = conn.Close() })
	if _, errExec := conn.Exec(string(script)); errExec != nil {
		t.Fatalf("could not create the schema. err: %v", errExec)
	}

	mockCache := cachehandler.NewMockCacheHandler(mc)
	mockCache.EXPECT().MessageGet(gomock.Any(), gomock.Any()).Return(nil, errors.New("cache miss")).AnyTimes()
	mockCache.EXPECT().MessageSet(gomock.Any(), gomock.Any()).Return(nil).AnyTimes()
	mockNotify := notifyhandler.NewMockNotifyHandler(mc)
	mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).AnyTimes()
	mockReq := requesthandler.NewMockRequestHandler(mc)

	return &deleteHarness{
		t:   t,
		req: mockReq,
		h: &messageHandler{
			utilHandler:   utilhandler.NewUtilHandler(),
			notifyHandler: mockNotify,
			db:            dbhandler.NewHandler(conn, mockCache),
			reqHandler:    mockReq,
		},
		customerID: uuid.Must(uuid.NewV4()),
		aicallID:   uuid.Must(uuid.NewV4()),
	}
}

func (x *deleteHarness) newRow(role message.Role, content string, opts ...CreateOption) *message.Message {
	x.t.Helper()
	res, err := x.h.Create(context.Background(), uuid.Nil, x.customerID, x.aicallID, uuid.Nil, message.DirectionIncoming, role, content, nil, "", opts...)
	if err != nil {
		x.t.Fatalf("could not create the row. err: %v", err)
	}
	// keep tm_create strictly increasing between rows.
	time.Sleep(time.Millisecond)
	return res
}

func (x *deleteHarness) deleteRow(id uuid.UUID) {
	x.t.Helper()
	if _, err := x.h.Delete(context.Background(), id); err != nil {
		x.t.Fatalf("could not delete the row. err: %v", err)
	}
}

func (x *deleteHarness) countRows() int {
	x.t.Helper()
	res, err := x.h.List(context.Background(), 100, "", map[message.Field]any{message.FieldAIcallID: x.aicallID})
	if err != nil {
		x.t.Fatalf("could not list rows. err: %v", err)
	}
	return len(res)
}

func isMessageNotFound(err error) bool {
	var ve *cerrors.VoipbinError
	return errors.As(err, &ve) && ve.Status == cerrors.StatusNotFound && ve.Reason == "MESSAGE_NOT_FOUND"
}

func Test_Delete_flow(t *testing.T) {
	x := newDeleteHarness(t)
	ctx := context.Background()
	m := x.newRow(message.RoleUser, "hello")

	res, err := x.h.Delete(ctx, m.ID)
	if err != nil {
		t.Fatalf("Delete() err = %v", err)
	}
	if res.ID != m.ID || res.Content != "hello" || res.TMDelete == nil {
		t.Errorf("Delete() = %+v, want the deleted row", res)
	}

	if _, err := x.h.Get(ctx, m.ID); !isMessageNotFound(err) {
		t.Errorf("Get() after delete err = %v, want MESSAGE_NOT_FOUND", err)
	}
	if _, err := x.h.Delete(ctx, m.ID); !isMessageNotFound(err) {
		t.Errorf("second Delete() err = %v, want MESSAGE_NOT_FOUND", err)
	}
	if _, err := x.h.Delete(ctx, uuid.Must(uuid.NewV4())); !isMessageNotFound(err) {
		t.Errorf("Delete() of an unknown id err = %v, want MESSAGE_NOT_FOUND", err)
	}
	// soft delete: the row is still there.
	if got := x.countRows(); got != 1 {
		t.Errorf("rows = %d, want 1", got)
	}
}

func Test_EventPMPipecatcallTerminated_deletedReply(t *testing.T) {
	tests := []struct {
		name     string
		status   message.DeliveryStatus
		wantSend int
	}{
		{"deleted delivered reply sends nothing", message.DeliveryStatusDelivered, 0},
		{"deleted pending reply still gets the fallback", message.DeliveryStatusPending, 1},
	}

	sleep := backstopGraceSleep
	backstopGraceSleep = func(time.Duration) {}
	t.Cleanup(func() { backstopGraceSleep = sleep })

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			x := newDeleteHarness(t)
			pipecatcallID := uuid.Must(uuid.NewV4())
			reply := x.newRow(message.RoleAssistant, "answer", WithPipecatcallID(pipecatcallID), WithDeliveryStatus(tt.status))
			x.deleteRow(reply.ID)

			ac := &aicall.AIcall{
				Identity:      identity.Identity{ID: x.aicallID, CustomerID: x.customerID},
				ReferenceType: aicall.ReferenceTypeConversation,
				ReferenceID:   uuid.Must(uuid.NewV4()),
				Status:        aicall.StatusProgressing,
			}
			x.req.EXPECT().AIV1AIcallGet(gomock.Any(), ac.ID).Return(ac, nil)
			x.req.EXPECT().ConversationV1MessageSend(gomock.Any(), ac.ReferenceID, backstopReplyText, gomock.Any()).Return(&cvmessage.Message{}, nil).Times(tt.wantSend)

			if err := x.h.EventPMPipecatcallTerminated(context.Background(), &pmpipecatcall.Pipecatcall{
				Identity:      identity.Identity{ID: pipecatcallID},
				ReferenceType: pmpipecatcall.ReferenceTypeAICall,
				ReferenceID:   ac.ID,
			}); err != nil {
				t.Fatalf("EventPMPipecatcallTerminated() err = %v", err)
			}

			if got := x.countRows(); got != 1+tt.wantSend {
				t.Errorf("rows = %d, want %d", got, 1+tt.wantSend)
			}
		})
	}
}

// The turn ended with a tool row. Deleting that row must not make the older
// question look like the end of the turn.
func Test_userMessageUnanswered_deletedLatestRow(t *testing.T) {
	x := newDeleteHarness(t)
	x.newRow(message.RoleUser, "question")
	toolRow := x.newRow(message.RoleTool, "result")
	x.deleteRow(toolRow.ID)

	res, err := x.h.userMessageUnanswered(context.Background(), x.aicallID, uuid.Must(uuid.NewV4()))
	if err != nil {
		t.Fatalf("userMessageUnanswered() err = %v", err)
	}
	if res {
		t.Errorf("userMessageUnanswered() = true, want false")
	}
}

func Test_pipelineErrorNoticeDedup_deletedNotice(t *testing.T) {
	x := newDeleteHarness(t)
	ctx := context.Background()
	pipecatcallID := uuid.Must(uuid.NewV4())
	if err := x.h.createPipelineErrorNotice(ctx, x.customerID, x.aicallID, uuid.Nil, pipecatcallID, pmmessage.ErrorCategoryTimeout, true, uuid.Nil); err != nil {
		t.Fatalf("could not create the notice. err: %v", err)
	}
	rows, err := x.h.List(ctx, 1, "", map[message.Field]any{message.FieldAIcallID: x.aicallID})
	if err != nil || len(rows) != 1 {
		t.Fatalf("could not get the notice. rows: %d, err: %v", len(rows), err)
	}
	x.deleteRow(rows[0].ID)

	if !x.h.pipelineErrorNoticeBlocks(ctx, x.aicallID, pipecatcallID, pmmessage.ErrorCategoryTimeout) {
		t.Errorf("pipelineErrorNoticeBlocks() = false, want true for a deleted notice")
	}
	if !x.h.pipelineErrorNoticeRecent(ctx, x.aicallID, pmmessage.ErrorCategoryTimeout) {
		t.Errorf("pipelineErrorNoticeRecent() = false, want true for a deleted notice")
	}
}

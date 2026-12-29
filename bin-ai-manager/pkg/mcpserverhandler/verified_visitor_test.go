package mcpserverhandler

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"
	"go.uber.org/mock/gomock"

	"monorepo/bin-ai-manager/models/mcpserver"
	"monorepo/bin-ai-manager/pkg/dbhandler"
	"monorepo/bin-common-handler/pkg/notifyhandler"
)

// A PUT that omits require_verified_visitor keeps the stored value; a given value, false included, is written.
func Test_Update_requireVerifiedVisitor(t *testing.T) {
	enabled, disabled, name := true, false, "n"

	for _, value := range []*bool{&enabled, &disabled, nil} {
		id := uuid.Must(uuid.NewV4())
		mc := gomock.NewController(t)
		mockDB := dbhandler.NewMockDBHandler(mc)
		mockNotify := notifyhandler.NewMockNotifyHandler(mc)
		h := newTestHandlerWithCrypto(t, mockDB, mockNotify)

		var got map[mcpserver.Field]any
		mockDB.EXPECT().McpServerGet(gomock.Any(), id).Return(&mcpserver.McpServer{}, nil).Times(2)
		mockDB.EXPECT().McpServerUpdate(gomock.Any(), id, gomock.Any()).DoAndReturn(
			func(_ context.Context, _ uuid.UUID, fields map[mcpserver.Field]any) error {
				got = fields
				return nil
			})
		mockNotify.EXPECT().PublishWebhookEvent(gomock.Any(), gomock.Any(), mcpserver.EventTypeUpdated, gomock.Any())

		if _, err := h.Update(context.Background(), id, &name, nil, nil, nil, nil, nil, nil, value); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		written, ok := got[mcpserver.FieldRequireVerifiedVisitor]
		if ok != (value != nil) || (ok && written != *value) {
			t.Errorf("value: %v, fields: %v", value, got)
		}
	}
}

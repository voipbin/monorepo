package dbhandler

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/gofrs/uuid"
	gomock "go.uber.org/mock/gomock"

	commonidentity "monorepo/bin-common-handler/models/identity"
	commonutil "monorepo/bin-common-handler/pkg/utilhandler"
	"monorepo/bin-talk-manager/models/message"
)

func Test_MessageList_excludeDeletedWithoutReply(t *testing.T) {
	chatID := uuid.FromStringOrNil("c1d0a0f2-1855-11f0-9a00-000000000001")
	otherChatID := uuid.FromStringOrNil("c1d0a0f2-1855-11f0-9a00-000000000002")
	id := func(name string) uuid.UUID {
		return uuid.NewV5(chatID, name)
	}

	// listed oldest first; the list returns them newest first.
	messages := []struct {
		name    string
		chatID  uuid.UUID
		parent  string
		deleted bool
	}{
		{name: "live", chatID: chatID},
		{name: "deleted-alone", chatID: chatID, deleted: true},
		{name: "deleted-with-live-reply", chatID: chatID, deleted: true},
		{name: "live-reply", chatID: chatID, parent: "deleted-with-live-reply"},
		{name: "deleted-with-deleted-reply", chatID: chatID, deleted: true},
		{name: "deleted-reply", chatID: chatID, parent: "deleted-with-deleted-reply", deleted: true},
		{name: "deleted-with-reply-in-other-chat", chatID: chatID, deleted: true},
		{name: "reply-in-other-chat", chatID: otherChatID, parent: "deleted-with-reply-in-other-chat"},
		{name: "live-newest", chatID: chatID},
	}

	mc := gomock.NewController(t)
	defer mc.Finish()

	mockUtil := commonutil.NewMockUtilHandler(mc)
	h := &dbHandler{db: dbTest, utilHandler: mockUtil}
	ctx := context.Background()

	base := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for i, m := range messages {
		now := base.Add(time.Duration(i) * time.Second)
		mockUtil.EXPECT().TimeNow().Return(&now)

		msg := &message.Message{
			Identity: commonidentity.Identity{ID: id(m.name)},
			ChatID:   m.chatID,
			Type:     message.TypeNormal,
			Text:     m.name,
		}
		if m.parent != "" {
			parentID := id(m.parent)
			msg.ParentID = &parentID
		}
		if err := h.MessageCreate(ctx, msg); err != nil {
			t.Fatalf("Could not create the message. err: %v", err)
		}
		if m.deleted {
			mockUtil.EXPECT().TimeNow().Return(&now)
			if err := h.MessageDelete(ctx, msg.ID); err != nil {
				t.Fatalf("Could not delete the message. err: %v", err)
			}
		}
	}

	names := func(res []*message.Message) []string {
		out := []string{}
		for _, m := range res {
			out = append(out, m.Text)
		}
		return out
	}

	all := []string{"live-newest", "deleted-with-reply-in-other-chat", "deleted-reply", "deleted-with-deleted-reply", "live-reply", "deleted-with-live-reply", "deleted-alone", "live"}
	filtered := []string{"live-newest", "live-reply", "deleted-with-live-reply", "live"}

	tests := []struct {
		name string

		filters map[message.Field]any

		expectRes []string
	}{
		{
			name:      "true",
			filters:   map[message.Field]any{message.FieldChatID: chatID, message.FieldExcludeDeletedWithoutReply: true},
			expectRes: filtered,
		},
		{
			name:      "false",
			filters:   map[message.Field]any{message.FieldChatID: chatID, message.FieldExcludeDeletedWithoutReply: false},
			expectRes: all,
		},
		{
			name:      "absent",
			filters:   map[message.Field]any{message.FieldChatID: chatID},
			expectRes: all,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			count := len(tt.filters)

			res, err := h.MessageList(ctx, tt.filters, "", 100)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if !reflect.DeepEqual(names(res), tt.expectRes) {
				t.Errorf("Wrong match.\nexpect: %v\ngot: %v", tt.expectRes, names(res))
			}
			if len(tt.filters) != count {
				t.Errorf("The caller's filters changed. filters: %v", tt.filters)
			}

			// reading every page returns the same messages, without gaps or repeats
			paged := []string{}
			token := ""
			for i := 0; i <= len(messages); i++ {
				page, err := h.MessageList(ctx, tt.filters, token, 2)
				if err != nil {
					t.Fatalf("Wrong match. expect: ok, got: %v", err)
				}
				paged = append(paged, names(page)...)
				if len(page) < 2 {
					break
				}
				// sqlite compares the stored text, so the token uses the stored form
				token = page[len(page)-1].TMCreate.UTC().Format("2006-01-02 15:04:05.999999999-07:00")
			}
			if !reflect.DeepEqual(paged, tt.expectRes) {
				t.Errorf("Wrong paged match.\nexpect: %v\ngot: %v", tt.expectRes, paged)
			}
		})
	}
}

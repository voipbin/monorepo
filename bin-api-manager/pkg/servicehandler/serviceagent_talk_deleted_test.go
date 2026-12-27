package servicehandler

import (
	"context"
	"reflect"
	"testing"
	"time"

	tkmessage "monorepo/bin-talk-manager/models/message"
)

// A deleted talk message is returned without its content; a live one is unchanged.
func Test_ServiceAgentTalkMessage_deletedContent(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

	messages := func() (*tkmessage.Message, *tkmessage.Message) {
		live := h3TalkMsg()
		deleted := h3TalkMsg()
		deleted.TMDelete = &now
		for _, m := range []*tkmessage.Message{live, deleted} {
			m.Medias = []tkmessage.Media{{Type: tkmessage.MediaTypeLink, LinkURL: "https://example.com/a"}}
			m.Metadata = tkmessage.Metadata{Reactions: []tkmessage.Reaction{{Emoji: "a"}}}
		}
		return live, deleted
	}

	live, deleted := messages()
	expectLive := h3TalkMsgWM(live)
	expectDeleted := h3TalkMsgWM(deleted)
	expectDeleted.Text = ""
	expectDeleted.Medias = []tkmessage.Media{}
	expectDeleted.Metadata = tkmessage.Metadata{Reactions: []tkmessage.Reaction{}}

	ctx := context.Background()

	t.Run("list", func(t *testing.T) {
		mc := h3NewController(t)
		h, m, _ := h3NewHandler(mc)
		live, deleted := messages()
		h3TalkAccessOK(m, ctx)
		m.EXPECT().TalkV1MessageListWithFilters(ctx, map[string]any{"chat_id": h3ResourceID.String(), "exclude_deleted_without_reply": true}, "tok", uint64(10)).Return([]*tkmessage.Message{live, deleted}, nil)

		res, err := h.ServiceAgentTalkMessageList(ctx, h3Admin(), h3ResourceID, 10, "tok")
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		expect := []*tkmessage.WebhookMessage{expectLive, expectDeleted}
		if !reflect.DeepEqual(res, expect) {
			t.Errorf("Wrong match.\nexpect: %v\ngot: %v", expect, res)
		}
	})

	t.Run("get", func(t *testing.T) {
		mc := h3NewController(t)
		h, m, _ := h3NewHandler(mc)
		_, deleted := messages()
		m.EXPECT().TalkV1MessageGet(ctx, h3TalkMessageID).Return(deleted, nil)
		h3TalkAccessOK(m, ctx)

		res, err := h.ServiceAgentTalkMessageGet(ctx, h3Admin(), h3TalkMessageID)
		if err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if !reflect.DeepEqual(res, expectDeleted) {
			t.Errorf("Wrong match.\nexpect: %v\ngot: %v", expectDeleted, res)
		}
	})
}

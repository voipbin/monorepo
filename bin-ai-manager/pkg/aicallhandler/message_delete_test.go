package aicallhandler

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gofrs/uuid"

	"monorepo/bin-ai-manager/models/message"
)

// These tests run the real message handler and database (see draftHarness), so
// they prove what a deleted row does, not only which filter is passed.

func (x *draftHarness) newRow(role message.Role, content string) *message.Message {
	x.t.Helper()
	res, err := x.msg.Create(context.Background(), uuid.Must(uuid.NewV4()), x.c.CustomerID, x.c.ID, x.c.ActiveflowID, message.DirectionOutgoing, role, content, nil, "")
	if err != nil {
		x.t.Fatalf("could not create the row. err: %v", err)
	}
	// keep tm_create strictly increasing between rows.
	time.Sleep(time.Millisecond)
	return res
}

func (x *draftHarness) deleteRow(id uuid.UUID) {
	x.t.Helper()
	if _, err := x.msg.Delete(context.Background(), id); err != nil {
		x.t.Fatalf("could not delete the row. err: %v", err)
	}
}

func Test_DraftDecision_deletedDraft(t *testing.T) {
	tests := []struct {
		name     string
		decision message.DraftDecision
	}{
		{"approve", message.DraftDecisionApprove},
		{"reject", message.DraftDecisionReject},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			x := newDraftHarness(t)
			x.expectSend(nil)
			d := x.newDraft("+1415"+"5550100", "hello")
			x.setNow(d.TMCreate.Add(time.Second))
			x.deleteRow(d.ID)
			// the cache still holds the row as it was before the delete.
			x.stale[d.ID] = d

			_, err := x.h.DraftDecision(context.Background(), x.c.ID, d.ID, tt.decision)
			if reasonOf(err) != "DRAFT_NOT_FOUND" {
				t.Fatalf("DraftDecision() err = %v, want DRAFT_NOT_FOUND", err)
			}
			if got := atomic.LoadInt32(x.sends); got != 0 {
				t.Errorf("send calls = %d, want 0", got)
			}
			if x.countRole(message.RoleNotification) != 0 || len(x.rows()) != 1 {
				t.Errorf("a refused decision must not write rows. rows: %d", len(x.rows()))
			}
		})
	}
}

// The claim row is a message like any other. Deleting it must not allow a
// second decision: the soft deleted row keeps the primary key.
func Test_DraftDecision_deletedClaimRow(t *testing.T) {
	x := newDraftHarness(t)
	x.expectSend(nil)
	d := x.newDraft("+1415"+"5550100", "hello")
	x.setNow(d.TMCreate.Add(time.Second))

	if _, err := x.h.DraftDecision(context.Background(), x.c.ID, d.ID, message.DraftDecisionApprove); err != nil {
		t.Fatalf("first decision err = %v", err)
	}
	x.deleteRow(draftDecisionClaimID(d.ID))

	_, err := x.h.DraftDecision(context.Background(), x.c.ID, d.ID, message.DraftDecisionApprove)
	if reasonOf(err) != "DRAFT_ALREADY_DECIDED" {
		t.Fatalf("second decision err = %v, want DRAFT_ALREADY_DECIDED", err)
	}
	if got := atomic.LoadInt32(x.sends); got != 1 {
		t.Errorf("send calls = %d, want 1", got)
	}
}

func Test_getPipecatcallMessages_deletedRows(t *testing.T) {
	x := newDraftHarness(t)
	system := x.newRow(message.RoleSystem, "system instruction")
	x.newRow(message.RoleUser, "kept question")
	removed := x.newRow(message.RoleUser, "removed question")
	x.deleteRow(system.ID)
	x.deleteRow(removed.ID)

	res, err := x.h.getPipecatcallMessages(context.Background(), x.c)
	if err != nil {
		t.Fatalf("getPipecatcallMessages() err = %v", err)
	}

	got := []any{}
	for _, m := range res {
		got = append(got, m["content"])
	}
	// the deleted system row stays, the deleted question is gone.
	if len(got) != 2 || got[0] != "system instruction" || got[1] != "kept question" {
		t.Errorf("history = %v, want [system instruction, kept question]", got)
	}
}

func Test_toolHandleGetAIcallMessages_deletedRows(t *testing.T) {
	x := newDraftHarness(t)
	system := x.newRow(message.RoleSystem, "removed instruction")
	x.newRow(message.RoleUser, "kept question")
	removed := x.newRow(message.RoleAssistant, "removed answer")
	x.deleteRow(system.ID)
	x.deleteRow(removed.ID)

	args, _ := json.Marshal(map[string]any{"aicall_id": x.c.ID})
	res := x.h.toolHandleGetAIcallMessages(context.Background(), x.c, &message.ToolCall{
		ID:       "tc-get",
		Function: message.FunctionCall{Arguments: string(args)},
	})

	var messages []*message.Message
	if err := json.Unmarshal([]byte(res.Message), &messages); err != nil {
		t.Fatalf("could not decode the tool result %+v. err: %v", res, err)
	}
	if len(messages) != 1 || messages[0].Content != "kept question" {
		t.Errorf("tool result = %s, want the kept question only", res.Message)
	}
}

// A deleted question still counts as activity: deleting it must not age the
// Insight session.
func Test_insightSessionLastActivity_deletedQuestion(t *testing.T) {
	x := newDraftHarness(t)
	created := time.Now().UTC().Add(-48 * time.Hour)
	x.c.TMCreate = &created
	question := x.newRow(message.RoleUser, "recent question")
	x.deleteRow(question.ID)

	last, found, err := x.h.insightSessionLastActivity(context.Background(), x.c)
	if err != nil {
		t.Fatalf("insightSessionLastActivity() err = %v", err)
	}
	if !found || !last.Equal(question.TMCreate.UTC()) {
		t.Errorf("last activity = %v (found %v), want the time of the deleted question %v", last, found, question.TMCreate)
	}
}

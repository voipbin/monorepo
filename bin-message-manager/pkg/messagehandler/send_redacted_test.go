package messagehandler

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	bmbilling "monorepo/bin-billing-manager/models/billing"
	commonaddress "monorepo/bin-common-handler/models/address"
	cerrors "monorepo/bin-common-handler/models/errors"
	"monorepo/bin-common-handler/pkg/logtest"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-message-manager/models/message"
	"monorepo/bin-message-manager/models/target"
)

const (
	testRedactDest = "+15550100002"
	// testRedactCode is the text of a sign-in message; it is distinct enough to be searched for in a log or a payload.
	testRedactCode = "Your sign-in code is 482913 for the test."
)

// redactRun is what a send test keeps for the checks.
type redactRun struct {
	created *message.Message // the argument of MessageCreate
	res     *message.Message // the result of the send
	events  []string         // json of every published message event
	logs    *logtest.Capture
}

// runSend drives one send of one destination to its final write. redact selects SendRedacted or Send, promoted expects
// a text of more than one segment (sent as a text only mms), and rejectFirst makes the first sms provider (telnyx)
// refuse the target so that the second (messagebird) takes it.
func runSend(t *testing.T, redact bool, text string, promoted bool, rejectFirst bool) (*sendFixture, *redactRun) {
	t.Helper()

	f := newSendFixture(t)
	ctx := context.Background()
	run := &redactRun{logs: logtest.New(t)}

	source := &commonaddress.Address{Type: commonaddress.TypeTel, Target: testSourceOwned}
	destinations := []commonaddress.Address{{Type: commonaddress.TypeTel, Target: testRedactDest}}

	f.expectVerified()
	f.expectSourceOwned()

	expectRef, expectParts := bmbilling.ReferenceTypeSMS, 1
	if promoted {
		expectRef, expectParts = bmbilling.ReferenceTypeMMS, 2
	}
	f.req.EXPECT().BillingV1AccountIsValidBalanceByCustomerID(gomock.Any(), testCustomerID, expectRef, "", 1).Return(true, nil)

	stored := storedMessage(testTargets(testRedactDest))
	newMemDB(f.db, stored)
	f.db.EXPECT().MessageCreate(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, m *message.Message) error {
		run.created = m
		// the stored row of the final write is the row that was created
		stored.Text = m.Text
		stored.Type = m.Type
		return nil
	})
	f.db.EXPECT().MessageGet(ctx, testMessageID).DoAndReturn(func(_ context.Context, _ uuid.UUID) (*message.Message, error) {
		return run.created, nil
	})

	var mu sync.Mutex
	record := func(_ context.Context, _ uuid.UUID, _ string, body any) {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Errorf("Could not marshal the event: %v", err)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		run.events = append(run.events, string(raw))
	}
	f.notify.EXPECT().PublishWebhookEvent(ctx, testCustomerID, message.EventTypeMessageCreated, gomock.Any()).Do(record)
	done := make(chan struct{})
	f.notify.EXPECT().PublishWebhookEvent(gomock.Any(), testCustomerID, message.EventTypeMessageUpdated, gomock.Any()).Do(func(c context.Context, id uuid.UUID, ty string, body any) {
		record(c, id, ty, body)
		close(done)
	})

	// every provider call must carry the real text, even after a refusal of the first provider.
	accept := []SendResult{{Outcome: SendOutcomeAccepted}}
	refuse := []SendResult{{Outcome: SendOutcomeRejected}}
	switch {
	case rejectFirst:
		f.smsTelnyx.EXPECT().SendSMS(gomock.Any(), testMessageID, gomock.Any(), gomock.Any(), text, gomock.Any()).Return(refuse)
		f.smsBird.EXPECT().SendSMS(gomock.Any(), testMessageID, gomock.Any(), gomock.Any(), text, gomock.Any()).Return(accept)
	case promoted:
		f.mmsTelnyx.EXPECT().SendMMS(gomock.Any(), testMessageID, gomock.Any(), gomock.Any(), text, gomock.Nil(), gomock.Any()).Return(accept)
	default:
		f.smsTelnyx.EXPECT().SendSMS(gomock.Any(), testMessageID, gomock.Any(), gomock.Any(), text, gomock.Any()).Return(accept)
	}

	var err error
	if redact {
		run.res, err = f.handler.SendRedacted(ctx, testMessageID, testCustomerID, source, destinations, text)
	} else {
		run.res, err = f.handler.Send(ctx, testMessageID, testCustomerID, source, destinations, text)
	}
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("The dispatch did not finish")
	}

	// the dispatch writes one more line after the final event; the log is read only after it, so the read does not
	// run against the goroutine.
	waitLogged(t, run.logs, "Dispatched the message")

	if run.created == nil {
		t.Fatalf("The message was not created")
	}
	if len(run.created.Targets) != 1 || run.created.Targets[0].Parts != expectParts || run.created.Targets[0].Status != target.StatusQueued {
		t.Errorf("Wrong targets. expect parts: %d, got: %v", expectParts, run.created.Targets)
	}

	return f, run
}

// waitLogged waits until an entry that starts with the prefix is captured.
func waitLogged(t *testing.T, c *logtest.Capture, prefix string) {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, e := range c.Entries() {
			if strings.HasPrefix(e.Message, prefix) {
				return
			}
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("The log line was not written: %s", prefix)
}

func Test_SendRedacted_storesPlaceholder(t *testing.T) {
	tests := []struct {
		name string

		text     string
		promoted bool
		reject   bool

		expectType message.Type
	}{
		{"one segment", testRedactCode, false, false, message.TypeSMS},
		{"promoted text of two segments", testRedactCode + strings.Repeat("a", 160), true, false, message.TypeMMS},
		{"first provider refuses and the second takes it", testRedactCode, false, true, message.TypeSMS},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, run := runSend(t, true, tt.text, tt.promoted, tt.reject)

			// the real text and the exact length are in no record, event, response or log
			if run.created.Text != message.TextRedacted || run.res.Text != message.TextRedacted {
				t.Errorf("Wrong text. expect: %s, created: %s, result: %s", message.TextRedacted, run.created.Text, run.res.Text)
			}
			if run.created.Type != tt.expectType {
				t.Errorf("Wrong type. expect: %s, got: %s", tt.expectType, run.created.Type)
			}
			if len(run.events) < 2 {
				t.Fatalf("Wrong events. expect: created and updated, got: %v", run.events)
			}
			raw, _ := json.Marshal(run.res)
			all := strings.Join(append(run.events, string(raw)), "\n")
			if strings.Contains(all, "482913") || strings.Contains(all, "sign-in code") {
				t.Errorf("A payload carries the text: %s", all)
			}
			if !strings.Contains(all, message.TextRedacted) {
				t.Errorf("The payloads do not carry the placeholder: %s", all)
			}

			run.logs.AssertAbsent(t, "482913", "sign-in code", "message_len")
		})
	}
}

// Test_Send_notRedacted keeps the ordinary send as it was: the text is stored and the length is logged.
func Test_Send_notRedacted(t *testing.T) {
	_, run := runSend(t, false, testRedactCode, false, false)

	if run.created.Text != testRedactCode || run.res.Text != testRedactCode {
		t.Errorf("Wrong text. expect: %s, created: %s, result: %s", testRedactCode, run.created.Text, run.res.Text)
	}
	if !strings.Contains(run.logs.Dump(), "message_len") {
		t.Errorf("The length of the text is no longer logged: %s", run.logs.Dump())
	}
}

// Test_SendRedacted_rejected checks that a refused request is refused like Send does and stores nothing.
func Test_SendRedacted_rejected(t *testing.T) {
	source := &commonaddress.Address{Type: commonaddress.TypeTel, Target: testSourceOwned}

	t.Run("no destination", func(t *testing.T) {
		f := newSendFixture(t)
		f.expectVerified()

		res, err := f.handler.SendRedacted(context.Background(), testMessageID, testCustomerID, source, nil, testRedactCode)
		if res != nil {
			t.Errorf("Wrong match. expect: nil, got: %v", res)
		}
		assertVoipbinError(t, err, cerrors.StatusInvalidArgument, "DESTINATION_REQUIRED")
	})

	t.Run("text too long", func(t *testing.T) {
		f := newSendFixture(t)
		f.expectVerified()

		dests := []commonaddress.Address{{Type: commonaddress.TypeTel, Target: testRedactDest}}
		res, err := f.handler.SendRedacted(context.Background(), testMessageID, testCustomerID, source, dests, strings.Repeat("a", 1531))
		if res != nil {
			t.Errorf("Wrong match. expect: nil, got: %v", res)
		}
		assertVoipbinError(t, err, cerrors.StatusInvalidArgument, "TEXT_TOO_LONG")
	})
}

// Test_SendRedacted_createFails checks the error logs of a message that could not be created: the message that dbCreate
// puts into its log fields already holds the placeholder.
func Test_SendRedacted_createFails(t *testing.T) {
	lg := logtest.New(t)
	f := newSendFixture(t)
	ctx := context.Background()

	source := &commonaddress.Address{Type: commonaddress.TypeTel, Target: testSourceOwned}
	destinations := []commonaddress.Address{{Type: commonaddress.TypeTel, Target: testRedactDest}}

	f.expectVerified()
	f.expectSourceOwned()
	f.req.EXPECT().BillingV1AccountIsValidBalanceByCustomerID(gomock.Any(), testCustomerID, bmbilling.ReferenceTypeSMS, "", 1).Return(true, nil)

	var created *message.Message
	f.db.EXPECT().MessageCreate(ctx, gomock.Any()).DoAndReturn(func(_ context.Context, m *message.Message) error {
		created = m
		return errTestRPC
	})

	res, err := f.handler.SendRedacted(ctx, testMessageID, testCustomerID, source, destinations, testRedactCode)
	if err == nil || res != nil {
		t.Fatalf("Wrong match. expect: error, got: %v, %v", res, err)
	}
	if created == nil || created.Text != message.TextRedacted {
		t.Errorf("Wrong match. the message that was given to the database must hold the placeholder, got: %v", created)
	}

	lg.AssertAbsent(t, "482913", "sign-in code", "message_len")
	if !lg.HasLevel(logrus.ErrorLevel) {
		t.Errorf("Wrong match. expect: an error log line to check")
	}

	// the log of the send names the redacted function, and the line of the failed create is written by it
	found := false
	for _, e := range lg.Entries() {
		if strings.HasPrefix(e.Message, "Could not create a new message") && e.Data["func"] == "SendRedacted" {
			found = true
		}
	}
	if !found {
		t.Errorf("Wrong match. expect: the failed create logged by SendRedacted, got: %s", lg.Dump())
	}
}

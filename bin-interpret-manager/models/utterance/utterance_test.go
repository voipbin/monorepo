package utterance

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"

	"monorepo/bin-common-handler/models/eventtopic"
	commonidentity "monorepo/bin-common-handler/models/identity"

	"github.com/gofrs/uuid"
)

func testUtterance() *Utterance {
	now := time.Date(2026, time.December, 4, 10, 0, 0, 0, time.UTC)

	return &Utterance{
		Identity: commonidentity.Identity{
			ID:         uuid.FromStringOrNil("a0000000-0000-4000-8000-000000000001"),
			CustomerID: uuid.FromStringOrNil("a0000000-0000-4000-8000-000000000002"),
		},
		InterpretID:      uuid.FromStringOrNil("a0000000-0000-4000-8000-000000000003"),
		SpeakerCallID:    uuid.FromStringOrNil("a0000000-0000-4000-8000-000000000004"),
		ListenerCallID:   uuid.FromStringOrNil("a0000000-0000-4000-8000-000000000005"),
		SpeakerLanguage:  "en-US",
		ListenerLanguage: "es-ES",
		SpeechText:       "synthetic speech",
		TranslatedText:   "synthetic translation",
		TMSpeechStart:    &now,
		TMSpeechEnd:      &now,
		TMPlayStartEst:   &now,
		LatencyMS:        2400,
		TMCreate:         &now,
	}
}

func Test_ConvertWebhookMessage(t *testing.T) {
	u := testUtterance()

	res := u.ConvertWebhookMessage()
	expect := &WebhookMessage{
		Identity:         u.Identity,
		InterpretID:      u.InterpretID,
		SpeakerCallID:    u.SpeakerCallID,
		ListenerCallID:   u.ListenerCallID,
		SpeakerLanguage:  "en-US",
		ListenerLanguage: "es-ES",
		SpeechText:       "synthetic speech",
		TranslatedText:   "synthetic translation",
		TMSpeechStart:    u.TMSpeechStart,
		TMSpeechEnd:      u.TMSpeechEnd,
		TMPlayStartEst:   u.TMPlayStartEst,
		LatencyMS:        2400,
		TMCreate:         u.TMCreate,
	}
	if !reflect.DeepEqual(expect, res) {
		t.Errorf("Wrong match.\nexpect: %+v\ngot: %+v", expect, res)
	}

	m, err := u.CreateWebhookEvent()
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(m, &got); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	for _, key := range []string{"interpret_id", "speaker_call_id", "listener_call_id", "speaker_language", "listener_language", "speech_text", "translated_text", "tm_speech_start", "tm_speech_end", "tm_play_start_est", "latency_ms"} {
		if _, ok := got[key]; !ok {
			t.Errorf("Wrong match. %s must be in the payload", key)
		}
	}
	if _, ok := got["tm_delete"]; ok {
		t.Errorf("Wrong match. tm_delete must not be in the payload")
	}
}

func Test_dbFields(t *testing.T) {
	expect := []string{
		"id", "customer_id",
		"interpret_id", "speaker_call_id", "listener_call_id",
		"speaker_language", "listener_language", "speech_text", "translated_text",
		"tm_speech_start", "tm_speech_end", "tm_play_start_est", "latency_ms",
		"tm_create", "tm_delete",
	}

	res := commondatabasehandler.GetDBFields(&Utterance{})
	if !reflect.DeepEqual(expect, res) {
		t.Errorf("Wrong match.\nexpect: %v\ngot: %v", expect, res)
	}

	fields := map[Field]bool{
		FieldID: true, FieldCustomerID: true, FieldInterpretID: true, FieldSpeakerCallID: true,
		FieldListenerCallID: true, FieldSpeakerLanguage: true, FieldListenerLanguage: true,
		FieldSpeechText: true, FieldTranslatedText: true, FieldTMSpeechStart: true, FieldTMSpeechEnd: true,
		FieldTMPlayStartEst: true, FieldLatencyMS: true, FieldTMCreate: true, FieldTMDelete: true,
	}
	for _, column := range expect {
		if !fields[Field(column)] {
			t.Errorf("Wrong match. no Field constant for the column %s", column)
		}
	}
	if len(fields) != len(expect) {
		t.Errorf("Wrong match. expect %d fields, got: %d", len(expect), len(fields))
	}
}

// the utterance events are addressed by the parent session, so one binding follows the whole session
var _ eventtopic.SubscriptionIdentifier = (*Utterance)(nil)
var _ eventtopic.SubscriptionIdentifier = (*WebhookMessage)(nil)

func Test_EventSubscriptionID(t *testing.T) {
	u := testUtterance()

	if res := u.EventSubscriptionID(); res != u.InterpretID.String() {
		t.Errorf("Wrong match. expect: %s, got: %s", u.InterpretID, res)
	}
	if res := u.ConvertWebhookMessage().EventSubscriptionID(); res != u.InterpretID.String() {
		t.Errorf("Wrong match. expect: %s, got: %s", u.InterpretID, res)
	}
}

func Test_constants(t *testing.T) {
	if EventTypeUtteranceCreated != "interpret_utterance_created" || EventTypeUtteranceFailed != "interpret_utterance_failed" {
		t.Errorf("Wrong match. event types: %s, %s", EventTypeUtteranceCreated, EventTypeUtteranceFailed)
	}
	for stage, expect := range map[Stage]string{StageSTT: "stt", StageTranslate: "translate", StageTTS: "tts", StageQueue: "queue"} {
		if string(stage) != expect {
			t.Errorf("Wrong match. expect: %s, got: %s", expect, stage)
		}
	}
}

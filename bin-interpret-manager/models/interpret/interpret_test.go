package interpret

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	commondatabasehandler "monorepo/bin-common-handler/pkg/databasehandler"

	"monorepo/bin-common-handler/models/eventtopic"
	commonidentity "monorepo/bin-common-handler/models/identity"

	"github.com/gofrs/uuid"
)

func testInterpret() *Interpret {
	now := time.Date(2026, time.December, 4, 10, 0, 0, 0, time.UTC)

	return &Interpret{
		Identity: commonidentity.Identity{
			ID:         uuid.FromStringOrNil("a0000000-0000-4000-8000-000000000001"),
			CustomerID: uuid.FromStringOrNil("a0000000-0000-4000-8000-000000000002"),
		},
		ActiveflowID:          uuid.FromStringOrNil("a0000000-0000-4000-8000-000000000003"),
		ConfbridgeID:          uuid.FromStringOrNil("a0000000-0000-4000-8000-000000000004"),
		CallID:                uuid.FromStringOrNil("a0000000-0000-4000-8000-000000000005"),
		PeerCallID:            uuid.FromStringOrNil("a0000000-0000-4000-8000-000000000006"),
		Language:              "en-US",
		PeerLanguage:          "es-ES",
		KeepOriginalAudio:     true,
		OriginalAttenuationDB: 12,
		Provider:              "elevenlabs",
		PeerVoiceID:           "voice-peer",
		Direction:             DirectionOut,
		Status:                StatusProgressing,
		EndReason:             EndReasonCallHangup,
		ErrorMessage:          "internal detail",
		TranscribeID:          uuid.FromStringOrNil("a0000000-0000-4000-8000-000000000007"),
		SpeakingID:            uuid.FromStringOrNil("a0000000-0000-4000-8000-000000000009"),
		SpeakingPodID:         "pod-a",
		TranscribeGeneration:  3,
		TMRotate:              &now,
		PrevTranscribeID:      uuid.FromStringOrNil("a0000000-0000-4000-8000-00000000000b"),
		UtteranceCount:        4,
		TranslateInChars:      100,
		TranslateOutChars:     110,
		TTSChars:              120,
		TMStart:               &now,
		TMEnd:                 &now,
		TMCreate:              &now,
		TMUpdate:              &now,
		TMDelete:              nil,
	}
}

func Test_ConvertWebhookMessage(t *testing.T) {
	i := testInterpret()

	res := i.ConvertWebhookMessage()
	expect := &WebhookMessage{
		Identity:              i.Identity,
		ActiveflowID:          i.ActiveflowID,
		ConfbridgeID:          i.ConfbridgeID,
		CallID:                i.CallID,
		PeerCallID:            i.PeerCallID,
		Language:              "en-US",
		PeerLanguage:          "es-ES",
		KeepOriginalAudio:     true,
		OriginalAttenuationDB: 12,
		Provider:              "elevenlabs",
		PeerVoiceID:           "voice-peer",
		Direction:             DirectionOut,
		Status:                StatusProgressing,
		EndReason:             EndReasonCallHangup,
		UtteranceCount:        4,
		TranslateInChars:      100,
		TranslateOutChars:     110,
		TTSChars:              120,
		TMStart:               i.TMStart,
		TMEnd:                 i.TMEnd,
		TMCreate:              i.TMCreate,
		TMUpdate:              i.TMUpdate,
	}
	if !reflect.DeepEqual(expect, res) {
		t.Errorf("Wrong match.\nexpect: %+v\ngot: %+v", expect, res)
	}
}

// Test_WebhookMessage_noInternalFields pins that the media ids, the pod ids, the rotation
// fields and the error message never reach a customer.
func Test_WebhookMessage_noInternalFields(t *testing.T) {
	m, err := testInterpret().CreateWebhookEvent()
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	var got map[string]any
	if err := json.Unmarshal(m, &got); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	for _, key := range []string{
		"transcribe_id", "speaking_id", "speaking_pod_id", "transcribe_generation", "tm_rotate",
		"prev_transcribe_id", "error_message",
		"in_transcribe_id", "in_prev_transcribe_id", "in_speaking_id", "in_speaking_pod_id",
		"in_transcribe_generation", "in_tm_rotate",
		// the legacy pair columns are never exposed
		"origin_call_id", "origin_language", "origin_voice_id",
	} {
		if _, ok := got[key]; ok {
			t.Errorf("Wrong match. %s must not be in the webhook payload", key)
		}
	}
	for _, key := range []string{"id", "customer_id", "call_id", "peer_call_id", "language", "peer_language", "status", "end_reason", "original_attenuation_db", "utterance_count", "direction"} {
		if _, ok := got[key]; !ok {
			t.Errorf("Wrong match. %s must be in the webhook payload", key)
		}
	}
}

// Test_dbFields pins the stored columns of the session table against the design (section 3 and
// the rotation fields of section 6). The migration, the sqlite test schema and this list change together.
func Test_dbFields(t *testing.T) {
	expect := []string{
		"id", "customer_id",
		"activeflow_id", "confbridge_id", "call_id", "peer_call_id",
		"language", "peer_language", "keep_original_audio", "attenuation_db",
		"provider", "stt_provider", "peer_voice_id", "voice_id", "direction",
		"status", "end_reason", "error_message",
		"transcribe_id", "speaking_id", "speaking_pod_id",
		"transcribe_generation", "tm_rotate", "prev_transcribe_id",
		"in_transcribe_id", "in_prev_transcribe_id", "in_speaking_id", "in_speaking_pod_id",
		"in_transcribe_generation", "in_tm_rotate",
		"utterance_count", "translate_in_chars", "translate_out_chars", "tts_chars",
		"tm_start", "tm_end", "tm_create", "tm_update", "tm_delete",
	}

	res := commondatabasehandler.GetDBFields(&Interpret{})
	if !reflect.DeepEqual(expect, res) {
		t.Errorf("Wrong match.\nexpect: %v\ngot: %v", expect, res)
	}

	// every column has a Field constant
	fields := map[Field]bool{
		FieldID: true, FieldCustomerID: true, FieldActiveflowID: true, FieldConfbridgeID: true,
		FieldCallID: true, FieldPeerCallID: true, FieldLanguage: true, FieldPeerLanguage: true,
		FieldKeepOriginalAudio: true, FieldAttenuationDB: true, FieldProvider: true, FieldSTTProvider: true,
		FieldPeerVoiceID: true, FieldVoiceID: true, FieldDirection: true, FieldStatus: true, FieldEndReason: true,
		FieldErrorMessage: true, FieldTranscribeID: true, FieldSpeakingID: true, FieldSpeakingPodID: true,
		FieldTranscribeGeneration: true, FieldTMRotate: true, FieldPrevTranscribeID: true,
		FieldInTranscribeID: true, FieldInPrevTranscribeID: true, FieldInSpeakingID: true, FieldInSpeakingPodID: true,
		FieldInTranscribeGeneration: true, FieldInTMRotate: true,
		FieldUtteranceCount: true, FieldTranslateInChars: true, FieldTranslateOutChars: true, FieldTTSChars: true,
		FieldTMStart: true, FieldTMEnd: true, FieldTMCreate: true, FieldTMUpdate: true, FieldTMDelete: true,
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

func Test_StatusAndReasonValues(t *testing.T) {
	statuses := map[Status]string{
		StatusInitiating: "initiating", StatusStarting: "starting", StatusProgressing: "progressing",
		StatusEnding: "ending", StatusEnded: "ended", StatusFailed: "failed",
	}
	for s, expect := range statuses {
		if string(s) != expect {
			t.Errorf("Wrong match. expect: %s, got: %s", expect, s)
		}
	}

	reasons := map[EndReason]string{
		EndReasonAPIStop: "api_stop", EndReasonFlowStop: "flow_stop", EndReasonCallHangup: "call_hangup",
		EndReasonStructureChanged: "structure_changed", EndReasonFailure: "failure", EndReasonStartFailed: "start_failed",
	}
	for r, expect := range reasons {
		if string(r) != expect {
			t.Errorf("Wrong match. expect: %s, got: %s", expect, r)
		}
	}

	events := map[string]string{
		EventTypeInterpretCreated: "interpret_created",
		EventTypeInterpretEnded:   "interpret_ended",
		EventTypeInterpretDeleted: "interpret_deleted",
	}
	for got, expect := range events {
		if got != expect {
			t.Errorf("Wrong match. expect: %s, got: %s", expect, got)
		}
	}
}

func Test_StatusHelpers(t *testing.T) {
	tests := []struct {
		status   Status
		active   bool
		terminal bool
	}{
		{StatusInitiating, true, false},
		{StatusStarting, true, false},
		{StatusProgressing, true, false},
		{StatusEnding, true, false},
		{StatusEnded, false, true},
		{StatusFailed, false, true},
		{Status(""), false, false},
	}

	for _, tt := range tests {
		if res := tt.status.IsActive(); res != tt.active {
			t.Errorf("Wrong match. status: %q, expect active: %v, got: %v", tt.status, tt.active, res)
		}
		if res := tt.status.IsTerminal(); res != tt.terminal {
			t.Errorf("Wrong match. status: %q, expect terminal: %v, got: %v", tt.status, tt.terminal, res)
		}
	}

	for _, s := range ActiveStatuses() {
		if !s.IsActive() {
			t.Errorf("Wrong match. %s is listed as active", s)
		}
	}
	if len(ActiveStatuses()) != 4 {
		t.Errorf("Wrong match. expect 4 active statuses, got: %d", len(ActiveStatuses()))
	}
}

// Test_Interpret_json pins the stored shape of the session: the legacy pair fields are gone.
func Test_Interpret_json(t *testing.T) {
	m, err := json.Marshal(testInterpret())
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	var got map[string]any
	if err := json.Unmarshal(m, &got); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	for _, key := range []string{"call_id", "language", "transcribe_id", "prev_transcribe_id", "speaking_id", "speaking_pod_id"} {
		if _, ok := got[key]; !ok {
			t.Errorf("Wrong match. %s must be in the session json", key)
		}
	}
	for _, key := range []string{"origin_call_id", "origin_language", "origin_voice_id", "origin_transcribe_id", "peer_transcribe_id"} {
		if _, ok := got[key]; ok {
			t.Errorf("Wrong match. %s must not be in the session json", key)
		}
	}
}

func Test_Options_json(t *testing.T) {
	o := Options{
		Language:              "en-US",
		PeerLanguage:          "es-ES",
		KeepOriginalAudio:     true,
		OriginalAttenuationDB: 12,
		Provider:              "gcp",
		PeerVoiceID:           "v2",
	}

	m, err := json.Marshal(o)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	// the keys are the contract with the flow and api services
	expect := `{"language":"en-US","peer_language":"es-ES","keep_original_audio":true,"original_attenuation_db":12,"provider":"gcp","peer_voice_id":"v2"}`
	if string(m) != expect {
		t.Errorf("Wrong match.\nexpect: %s\ngot: %s", expect, m)
	}

	var back Options
	if err := json.Unmarshal(m, &back); err != nil || back != o {
		t.Errorf("Wrong match. got: %+v, err: %v", back, err)
	}
}

func Test_ReapCandidates_IsEmpty(t *testing.T) {
	if !(&ReapCandidates{}).IsEmpty() {
		t.Errorf("Wrong match. an empty scan is empty")
	}
	if (&ReapCandidates{Stuck: []*Interpret{{}}}).IsEmpty() || (&ReapCandidates{RotateDue: []*Interpret{{}}}).IsEmpty() || (&ReapCandidates{Initiating: []*Interpret{{}}}).IsEmpty() {
		t.Errorf("Wrong match. a scan with rows is not empty")
	}
}

// the session event data resolves to its own id as the subscription address
var _ eventtopic.SubscriptionIdentifier = (*Interpret)(nil)

func Test_EventSubscriptionID(t *testing.T) {
	i := testInterpret()
	if res := i.EventSubscriptionID(); res != i.ID.String() {
		t.Errorf("Wrong match. expect: %s, got: %s", i.ID, res)
	}
}

func Test_Filters_tags(t *testing.T) {
	typ := reflect.TypeOf(FieldStruct{})
	for i := 0; i < typ.NumField(); i++ {
		tag := typ.Field(i).Tag.Get("filter")
		if tag == "" || strings.Contains(tag, " ") {
			t.Errorf("Wrong match. field %s has the filter tag %q", typ.Field(i).Name, tag)
		}
	}
}

func Test_Direction(t *testing.T) {
	tests := []struct {
		direction Direction

		expectNormalize Direction
		expectValid     bool
		expectFlows     []Flow
		expectWeight    int
	}{
		{"", DirectionOut, true, []Flow{FlowOut}, 1},
		{DirectionOut, DirectionOut, true, []Flow{FlowOut}, 1},
		{DirectionIn, DirectionIn, true, []Flow{FlowIn}, 1},
		{DirectionBoth, DirectionBoth, true, []Flow{FlowOut, FlowIn}, 2},
		{"sideways", "sideways", false, []Flow{}, 1},
		{"BOTH", "BOTH", false, []Flow{}, 1},
	}

	for _, tt := range tests {
		t.Run(string(tt.direction), func(t *testing.T) {
			if got := tt.direction.Normalize(); got != tt.expectNormalize {
				t.Errorf("Wrong match. expect: %q, got: %q", tt.expectNormalize, got)
			}
			if got := tt.direction.Valid(); got != tt.expectValid {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectValid, got)
			}
			if got := tt.direction.Flows(); !reflect.DeepEqual(got, tt.expectFlows) {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectFlows, got)
			}
			if got := tt.direction.Weight(); got != tt.expectWeight {
				t.Errorf("Wrong match. expect: %d, got: %d", tt.expectWeight, got)
			}
		})
	}
}

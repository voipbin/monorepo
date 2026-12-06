package sock

import (
	"encoding/json"
	"testing"
)

func Test_Event_EventID_json(t *testing.T) {
	tests := []struct {
		name string

		event Event

		expectJSON string
	}{
		{
			name:       "empty event id is omitted",
			event:      Event{Type: "call_created", Publisher: "p", DataType: "application/json", Data: json.RawMessage(`{"a":1}`)},
			expectJSON: `{"type":"call_created","publisher":"p","data_type":"application/json","data":{"a":1}}`,
		},
		{
			name:       "event id is carried",
			event:      Event{Type: "call_created", Publisher: "p", DataType: "application/json", Data: json.RawMessage(`{"a":1}`), EventID: "e1"},
			expectJSON: `{"type":"call_created","publisher":"p","data_type":"application/json","data":{"a":1},"event_id":"e1"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, err := json.Marshal(tt.event)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if string(b) != tt.expectJSON {
				t.Errorf("Wrong match.\nexpect: %s\ngot: %s", tt.expectJSON, b)
			}

			got := Event{}
			if err := json.Unmarshal(b, &got); err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}
			if got.EventID != tt.event.EventID {
				t.Errorf("Wrong event id. expect: %q, got: %q", tt.event.EventID, got.EventID)
			}
		})
	}
}

// a payload written by a publisher that does not know the field decodes with an empty id.
func Test_Event_EventID_oldPublisher(t *testing.T) {
	got := Event{}
	if err := json.Unmarshal([]byte(`{"type":"t","publisher":"p","data_type":"application/json","data":{}}`), &got); err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	if got.EventID != "" {
		t.Errorf("Wrong event id. expect: empty, got: %q", got.EventID)
	}
}

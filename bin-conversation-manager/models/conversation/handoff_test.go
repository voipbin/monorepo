package conversation

import (
	"encoding/json"
	"testing"

	"github.com/gofrs/uuid"

	commonidentity "monorepo/bin-common-handler/models/identity"
)

func Test_HandoffEvent(t *testing.T) {
	cv := &Conversation{
		Identity: commonidentity.Identity{ID: uuid.FromStringOrNil("6b0d9f70-0000-4000-8000-000000000001")},
		Type:     TypePoppy,
		Metadata: &Metadata{},
	}
	ev := NewHandoffEvent(cv, "pending", "agent", HandoffReasonRequested)

	webhook, err := ev.CreateWebhookEvent()
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}
	internal, err := json.Marshal(ev)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	// the added fields have the same keys in the webhook and in the internal event.
	for name, raw := range map[string][]byte{"webhook": webhook, "internal": internal} {
		got := map[string]any{}
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatalf("Wrong match. expect: ok, got: %v", err)
		}
		if got["id"] != cv.ID.String() || got["type"] != "poppy" || got["handoff"] != "pending" || got["responder"] != "agent" || got["reason"] != "requested" {
			t.Errorf("Wrong %s payload. got: %s", name, raw)
		}
		if _, ok := got["metadata"]; name == "webhook" && ok {
			t.Errorf("Wrong match. expect: no internal field in the webhook, got: %s", raw)
		}
	}
}

package webhookhandler

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	commonidentity "monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/pkg/requesthandler"

	"monorepo/bin-webhook-manager/models/webhook"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"
)

// webhookOwnerData mirrors bin-api-manager's commonWebhookData struct (ported per VOIP-1258 §6
// harder part 1). Used to extract customer_id/agent_id (owner) from the event data payload
// BEFORE publish, so the routing key can be computed at publish time instead of at consumption
// time.
type webhookOwnerData struct {
	commonidentity.Identity
	commonidentity.Owner
	AIcallID       uuid.UUID `json:"aicall_id"`
	ChatID         uuid.UUID `json:"chat_id"`
	ConversationID uuid.UUID `json:"conversation_id"`
}

// parseWebhookOwnerData unmarshals the event data payload to extract customer_id/owner_id/
// aicall_id/chat_id. Best-effort: returns zero-value fields (not an error) if optional fields
// are absent, matching createTopics()'s existing tolerance for partial data.
func parseWebhookOwnerData(data json.RawMessage) (*webhookOwnerData, error) {
	d := &webhookOwnerData{}
	if err := json.Unmarshal(data, d); err != nil {
		return nil, err
	}
	return d, nil
}

// createRoutingKeys generates AMQP routing keys for the given event, scope-first
// (VOIP-1258 §5): "<scope>.<scope_id>.<resource>.<message_type>.<resource_id>".
// The agent_id wire prefix is unchanged (an agent_id -> owner_id rename was considered and
// reverted, see design doc §5).
func createRoutingKeys(d *webhookOwnerData, resource string, messageType string) []string {
	res := []string{}

	if d.CustomerID != uuid.Nil {
		res = append(res, fmt.Sprintf("customer_id.%s.%s.%s.%s", d.CustomerID, resource, messageType, d.ID))
	}
	if d.OwnerID != uuid.Nil {
		res = append(res, fmt.Sprintf("agent_id.%s.%s.%s.%s", d.OwnerID, resource, messageType, d.ID))
	}

	return res
}

// createRoutingKeysForChat generates routing keys for chat/chatmessage/chatparticipant events,
// including one agent_id key per chat participant (fan-out). This RPC call was moved here from
// bin-api-manager's createTopics() per VOIP-1258 §6 harder part 2 -- it now runs ONCE at publish
// time regardless of subscriber count, instead of once per pod after the fact.
func (h *webhookHandler) createRoutingKeysForChat(ctx context.Context, d *webhookOwnerData, messageType string) []string {
	log := logrus.WithFields(logrus.Fields{"func": "createRoutingKeysForChat"})

	res := []string{}

	chatID := d.ChatID
	if chatID == uuid.Nil {
		chatID = d.ID
	}
	if chatID == uuid.Nil {
		return res
	}

	if d.CustomerID != uuid.Nil {
		res = append(res, fmt.Sprintf("customer_id.%s.talk.%s.%s", d.CustomerID, messageType, chatID))
	}
	if d.OwnerID != uuid.Nil {
		res = append(res, fmt.Sprintf("agent_id.%s.talk.%s.%s", d.OwnerID, messageType, chatID))
	}

	participants, err := h.reqHandler.TalkV1ParticipantList(ctx, chatID)
	if err != nil {
		log.Errorf("Could not get chat participants, publishing customer/agent-scoped keys only. err: %v", err)
		return res
	}

	// NOTE: participants is []*tkparticipant.Participant (pointer slice) -- verified against
	// bin-common-handler/pkg/requesthandler/main.go:1394. p is a pointer here, not a value.
	for _, p := range participants {
		if p.OwnerID == d.OwnerID {
			continue // already added above
		}
		res = append(res, fmt.Sprintf("agent_id.%s.talk.%s.%s", p.OwnerID, messageType, chatID))
	}

	return res
}

// conversationMessageEventPrefix is the event type prefix of the conversation message events
// (conversation_message_created/updated/deleted). Their resource segment is "conversation", the
// same as the conversation events, so they need the prefix to be told apart.
const conversationMessageEventPrefix = "conversation_message_"

// resolveConversationMessageOwner looks up the owner of the conversation the message belongs to.
// The message payload carries no owner, so without this the agent routing key and the agent
// topic of api-manager are never created for a message. It returns false (customer-scoped keys
// only) when the conversation_id is absent, the lookup fails (including the RPC timeout), the conversation
// belongs to another customer, or it is not owned by an agent.
func (h *webhookHandler) resolveConversationMessageOwner(ctx context.Context, d *webhookOwnerData) (commonidentity.Owner, bool) {
	log := logrus.WithFields(logrus.Fields{"func": "resolveConversationMessageOwner"})

	if d.ConversationID == uuid.Nil {
		return commonidentity.Owner{}, false
	}

	cv, err := h.reqHandler.ConversationV1ConversationGet(ctx, d.ConversationID)
	if err != nil {
		if errors.Is(err, requesthandler.ErrNotFound) {
			log.Warnf("The conversation of the message does not exist, publishing customer-scoped keys only. err: %v", err)
		} else {
			log.Errorf("Could not get the conversation of the message, publishing customer-scoped keys only. err: %v", err)
		}
		return commonidentity.Owner{}, false
	}

	if cv.CustomerID != d.CustomerID {
		log.Errorf("The conversation belongs to another customer, publishing customer-scoped keys only.")
		return commonidentity.Owner{}, false
	}

	if cv.OwnerType != commonidentity.OwnerTypeAgent || cv.OwnerID == uuid.Nil {
		return commonidentity.Owner{}, false
	}

	return cv.Owner, true
}

// injectOwner adds owner_type and owner_id to the JSON object payload so that api-manager, which
// sees only the payload and not the routing key, creates the agent topics too. The other keys are
// kept as they are. It returns the payload unchanged when it is not a JSON object.
func injectOwner(data json.RawMessage, owner commonidentity.Owner) json.RawMessage {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(data, &obj); err != nil || obj == nil {
		return data
	}

	tmpType, err := json.Marshal(owner.OwnerType)
	if err != nil {
		return data
	}
	tmpID, err := json.Marshal(owner.OwnerID)
	if err != nil {
		return data
	}
	obj["owner_type"] = tmpType
	obj["owner_id"] = tmpID

	buf := &bytes.Buffer{}
	enc := json.NewEncoder(buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(obj); err != nil {
		return data
	}

	return json.RawMessage(bytes.TrimSuffix(buf.Bytes(), []byte("\n")))
}

// publishRoutingKeyedEvent computes routing keys for the given event data and publishes to the
// topic exchange with each key. Best-effort: logs and returns on parse/RPC failure without
// blocking the caller (the customer webhook HTTP delivery, dispatched separately via goroutine
// above). The old fanout exchange publish that used to run alongside this was removed in
// VOIP-1296 (final cutover); this is now the sole publish path.
//
// CRITICAL (envelope unwrapping): `data` is the SAME json.RawMessage that
// SendWebhookToCustomer/SendWebhookToURI receive. For the primary system-event path -- every
// call originating from processV1WebhooksPost (bin-api-manager's ~30 domain services calling
// POST /v1/webhooks) -- this is ALWAYS a nested wire envelope,
// `{"type":"<resource>_<verb>","data":{...actual resource fields incl. customer_id/owner_id...}}`,
// because that handler builds it via `json.Marshal(webhook.Data{Type, Data})` (see
// bin-webhook-manager/models/webhook/webhook.go and
// bin-webhook-manager/pkg/listenhandler/v1_webhooks.go). This was the actual production bug
// found during VOIP-1258 post-deploy verification (2026-07-14): an earlier version of this
// function unmarshaled `data` directly into webhookOwnerData, so customer_id/owner_id were
// always absent at the top level and always parsed as uuid.Nil -- createRoutingKeys then
// returned an empty slice and NOTHING was ever published to the topic exchange, even though the
// fanout (old-path) delivery succeeded and looked completely fine. The pre-VOIP-1258
// consumer-side code (bin-api-manager's processEventWebhookManagerWebhookPublished/createTopics,
// now deleted) did this unwrap correctly: unmarshal into webhook.Data{Type, Data}, use .Type as
// the message type, and parse owner fields from .Data (not from the outer envelope). This
// function now does the same.
//
// Besides the chat family, conversation message events (conversation_message_*) also issue one
// synchronous reqHandler RPC: the conversation lookup that supplies the owner (see
// resolveConversationMessageOwner). The payload is the only thing that changes for them, and only
// on the topic exchange: the customer HTTP delivery keeps the original data.
//
// NOT universal, however (round-1 review finding, 2026-07-15): SendWebhookToURI is ALSO reached
// via a second, unrelated path -- the flow-designer's webhook_send action
// (bin-flow-manager/pkg/actionhandler/actionhandle.go's WebhookSend, via
// processV1WebhookDestinationsPost) -- where the payload is arbitrary flow-designer-authored
// string data (action.OptionWebhookSend.Data), never enveloped as webhook.Data{Type,Data}. That
// is expected and handled: unmarshaling arbitrary data into webhook.Data is a lenient decode
// (envelope.Type ends up ""), so the length check below returns early via the `default:` no-op
// path (silently, not as an error -- see the check below) rather than misinterpreting
// arbitrary user content as a routing-key-bearing system event.
func (h *webhookHandler) publishRoutingKeyedEvent(ctx context.Context, _ string, data json.RawMessage) {
	log := logrus.WithFields(logrus.Fields{"func": "publishRoutingKeyedEvent"})

	envelope := &webhook.Data{}
	if err := json.Unmarshal(data, envelope); err != nil {
		// Not necessarily a system-event wire-format bug: SendWebhookToURI/SendWebhookToCustomer
		// are also reached via the flow-designer's webhook_send action with arbitrary
		// caller-authored data that was never meant to be a {"type":...,"data":...} envelope
		// (round-1 review finding, 2026-07-15 -- see this function's doc comment). Debug, not
		// Error: an unmarshal failure here is an EXPECTED outcome for that path, not a defect.
		log.Debugf("Could not unmarshal data as a routing-keyed event envelope (likely a non-enveloped caller such as webhook_send); skipping topic-exchange publish. err: %v", err)
		return
	}
	eventType := envelope.Type
	log = log.WithField("event_type", eventType)

	d, err := parseWebhookOwnerData(envelope.Data)
	if err != nil {
		log.Errorf("Could not parse owner data for routing key computation. err: %v", err)
		return
	}

	// messageType/resource parsing: eventType is the wire event type e.g. "call_updated".
	// resource = first underscore-delimited segment, matching createTopics()'s existing
	// convention (webhookmanager.go:111-120 in the pre-migration bin-api-manager code).
	//
	// An empty/malformed eventType is the EXPECTED shape for the webhook_send flow-action path
	// (see doc comment above) -- not a system event at all, just arbitrary caller data that was
	// never meant to carry a routing-key-bearing envelope. Skip silently (Debug, not Error) in
	// that case; only warn when eventType is non-empty but still malformed (missing "_"),
	// since that DOES indicate a genuine system-event wire-format problem worth surfacing.
	tmps := strings.SplitN(eventType, "_", 2)
	if len(tmps) < 2 {
		if eventType == "" {
			log.Debug("No routing-keyed event type present (likely a non-enveloped caller such as webhook_send); skipping topic-exchange publish.")
		} else {
			log.Errorf("Wrong event type format for routing key. event_type: %s", eventType)
		}
		return
	}
	resource := tmps[0]

	// payload is published as it is, except for the conversation message events below.
	payload := envelope.Data

	var keys []string
	switch {
	case resource == "chat" || resource == "chatmessage" || resource == "chatparticipant":
		keys = h.createRoutingKeysForChat(ctx, d, eventType)

	case strings.HasPrefix(eventType, conversationMessageEventPrefix):
		// the message payload has no owner. The owner of its conversation decides the agent key.
		// The owner is injected once, so every key of the event carries the same payload.
		if owner, ok := h.resolveConversationMessageOwner(ctx, d); ok {
			d.Owner = owner
			payload = injectOwner(payload, owner)
		}
		keys = createRoutingKeys(d, resource, eventType)

	default:
		keys = createRoutingKeys(d, resource, eventType)
	}

	// One logical event published under several routing keys is one message per key with the
	// same payload. Give them one event id so that a consumer that receives several of them
	// (api-manager does, for the keys bound to its pod queue) can tell they are the same event.
	// A single key needs none. When the id cannot be generated the messages carry no id and the
	// consumer delivers every one of them.
	eventID := ""
	if len(keys) >= 2 {
		if id, errUUID := uuid.NewV4(); errUUID != nil {
			log.Errorf("Could not generate the event id, publishing without it. err: %v", errUUID)
		} else {
			eventID = id.String()
		}
	}

	for _, key := range keys {
		h.topicNotifyHandler.PublishEventWithRoutingKeyAndEventID(ctx, eventType, key, eventID, payload)
	}
}

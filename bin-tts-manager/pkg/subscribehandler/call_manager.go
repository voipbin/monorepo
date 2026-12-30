package subscribehandler

import (
	"context"
	"encoding/json"
	"fmt"

	cmcall "monorepo/bin-call-manager/models/call"
	cmconfbridge "monorepo/bin-call-manager/models/confbridge"
	"monorepo/bin-common-handler/models/sock"
	"monorepo/bin-tts-manager/models/streaming"
)

// processEventCMCallHangup ends the speaking sessions of a call that has been hung up.
func (h *subscribeHandler) processEventCMCallHangup(ctx context.Context, m *sock.Event) error {
	var c cmcall.Call
	if err := json.Unmarshal(m.Data, &c); err != nil {
		return fmt.Errorf("could not unmarshal the data. err: %w", err)
	}

	types := []streaming.ReferenceType{streaming.ReferenceTypeCall, streaming.ReferenceTypeCallJoin}

	return h.speakingHandler.EndByReference(ctx, types, c.ID, c.TMHangup)
}

// processEventCMConfbridgeTerminated ends the speaking sessions of a terminated confbridge.
func (h *subscribeHandler) processEventCMConfbridgeTerminated(ctx context.Context, m *sock.Event) error {
	var cb cmconfbridge.Confbridge
	if err := json.Unmarshal(m.Data, &cb); err != nil {
		return fmt.Errorf("could not unmarshal the data. err: %w", err)
	}

	tmEnd := cb.TMUpdate
	if cb.TMDelete != nil && (tmEnd == nil || cb.TMDelete.Before(*tmEnd)) {
		tmEnd = cb.TMDelete
	}

	types := []streaming.ReferenceType{streaming.ReferenceTypeConfbridge}

	return h.speakingHandler.EndByReference(ctx, types, cb.ID, tmEnd)
}

package servicehandler

import (
	"context"

	"github.com/gofrs/uuid"
	"github.com/sirupsen/logrus"

	amagent "monorepo/bin-agent-manager/models/agent"
	"monorepo/bin-api-manager/models/auth"
	"monorepo/bin-api-manager/pkg/serviceerrors"
	commonaddress "monorepo/bin-common-handler/models/address"
	cmkase "monorepo/bin-contact-manager/models/kase"
	cvconversation "monorepo/bin-conversation-manager/models/conversation"
	cvmessage "monorepo/bin-conversation-manager/models/message"
	nmnumber "monorepo/bin-number-manager/models/number"
)

// caseMessagePeerTypeToConversationType maps a Case's Peer.Type (design
// §3.1, commonaddress.Type -- the vocabulary Case.Peer.Type is stored in)
// to the conversation Type ConversationV1ConversationGetOrCreateBySelfAndPeer
// expects (design §4.5 step 1 / round-12 correction). Only the address
// types that are actually reachable through a Case today are mapped;
// anything else (e.g. commonaddress.TypeAgent, TypeConference -- types
// that can never be a Case's PeerType per the design's channel scope)
// falls through to cvconversation.TypeMessage as the conservative default,
// since design §4.5 restricts this endpoint to genuinely message-capable
// channels in the first place.
func caseMessagePeerTypeToConversationType(peerType commonaddress.Type) cvconversation.Type {
	switch peerType {
	case commonaddress.TypeLine:
		return cvconversation.TypeLine
	case commonaddress.TypeWhatsApp:
		return cvconversation.TypeWhatsApp
	case commonaddress.TypeEmail:
		return cvconversation.TypeEmail
	case commonaddress.TypePoppy:
		// a poppy conversation is not created here, so the request fails. The mapping only keeps the
		// peer out of the sms default.
		return cvconversation.TypePoppy
	case commonaddress.TypeKakaoTalk:
		// no account is attached to a conversation created here, so a send is rejected by the
		// conversation-manager. The mapping only keeps the peer out of the sms default.
		return cvconversation.TypeKakaoTalk
	default:
		// commonaddress.TypeTel and any other/unknown value default to
		// TypeMessage (sms/mms) -- the common case for a phone-number
		// peer_target.
		return cvconversation.TypeMessage
	}
}

// CaseMessageSend implements design §4.5: send a message from a known,
// open Case with an explicit source/destination, validated in the exact
// 6-step order specified by the design (case validation, destination-to-
// case binding, source-ownership validation, conversation resolution,
// fail-open metadata write, send). Each step's rationale/security
// invariant is documented inline at its call site below.
func (h *serviceHandler) CaseMessageSend(
	ctx context.Context,
	a *auth.AuthIdentity,
	caseID uuid.UUID,
	source string,
	destination string,
	text string,
) (*cvmessage.WebhookMessage, error) {
	log := logrus.WithFields(logrus.Fields{
		"func":        "CaseMessageSend",
		"customer_id": a.CustomerID,
		"case_id":     caseID,
	})

	if a.IsDirect() {
		return nil, serviceerrors.ErrDirectAccessNotSupported
	}

	// Step 1: case validation. caseGet tenant-checks automatically (a
	// cross-tenant caseID returns the same not-found error a genuinely
	// missing case would -- see case.go's caseGet doc comment).
	c, err := h.caseGet(ctx, a.CustomerID, caseID)
	if err != nil {
		log.Errorf("Could not get the case info. err: %v", err)
		return nil, err
	}

	// Permission check: design §4.5's 6-step validation sequence does not
	// enumerate an explicit permission-check step, but every other Case
	// endpoint in this package (case.go, case_note.go) gates on
	// PermissionCustomerAdmin|PermissionCustomerManager immediately after
	// caseGet, and skipping it here would let any authenticated agent of
	// this customer (not just admins/managers) send messages through
	// Cases -- inconsistent with the rest of the Case surface. Conservative
	// judgment call: apply the same gate here, before step 1's status
	// check, mirroring case.go's ordering.
	if !h.hasPermission(ctx, a, c.CustomerID, amagent.PermissionCustomerAdmin|amagent.PermissionCustomerManager) {
		return nil, serviceerrors.ErrPermissionDenied
	}

	if c.Status != cmkase.StatusOpen {
		log.Infof("Case is not open, status: %s", c.Status)
		return nil, serviceerrors.ErrCaseClosed
	}

	// Step 2: destination-to-case binding (design §4.5's anti-oracle
	// property). Both sub-checks below MUST return the exact same
	// serviceerrors.ErrCaseDestinationNotAssociated sentinel on failure --
	// no branch-specific error or log message is allowed to leak which
	// branch failed via the returned error itself. (Debug logging here is
	// server-side only and never reaches the client; the client only ever
	// sees the single generic sentinel via error_translate.go.)
	if c.ContactID != nil {
		addresses, errAddr := h.reqHandler.ContactV1AddressGet(ctx, *c.ContactID)
		if errAddr != nil {
			log.Errorf("Could not get contact addresses. err: %v", errAddr)
			return nil, serviceerrors.ErrCaseDestinationNotAssociated
		}

		matched := false
		for _, addr := range addresses {
			if addr.Target == destination {
				matched = true
				break
			}
		}
		if !matched {
			return nil, serviceerrors.ErrCaseDestinationNotAssociated
		}
	} else if destination != c.Peer.Target {
		return nil, serviceerrors.ErrCaseDestinationNotAssociated
	}

	// Step 3: source-ownership validation (round-17 correction). Queries
	// against case.CustomerID (the case's own, already tenant-verified
	// customer_id) -- not a.CustomerID directly, though the two are
	// identical by this point since caseGet already tenant-checked the
	// case against a.CustomerID.
	//
	// Design §4.5's round-17 correction specifies this single mechanism
	// (NumberV1NumberList) unconditionally, with no per-channel branching.
	// For non-tel channels (WhatsApp/LINE), "source" is a business account
	// identifier, not a bin-number-manager-issued PSTN number, so this
	// check will legitimately reject those sends -- an accepted v1 scope
	// limitation inherited directly from the design, not an
	// implementation gap: extending source-ownership validation to
	// non-tel channels would require a design change (e.g. querying the
	// relevant Account resource in bin-conversation-manager), which is
	// out of scope for this phase.
	numbers, err := h.reqHandler.NumberV1NumberList(ctx, "", 1, map[nmnumber.Field]any{
		nmnumber.FieldCustomerID: c.CustomerID,
		nmnumber.FieldNumber:     source,
		nmnumber.FieldType:       nmnumber.TypeNormal,
		nmnumber.FieldStatus:     nmnumber.StatusActive,
		nmnumber.FieldDeleted:    false,
	})
	if err != nil {
		log.Errorf("Could not list numbers. err: %v", err)
		return nil, err
	}
	if len(numbers) == 0 {
		return nil, serviceerrors.ErrCaseSourceNotOwned
	}

	// Step 4: resolve conversationID via get-or-create. self and peer each
	// independently mirror the Case's own Local/Peer -- they are NOT
	// required to share a Type. ConversationGetBySelfAndPeer's lookup
	// matches the customer, and self.type/target and peer.type/target as
	// four INDEPENDENT WHERE clauses (see bin-conversation-manager/pkg/dbhandler/
	// conversation.go), so self.Type != peer.Type is a fully supported,
	// correct shape (webchat's own construction already proves this --
	// bin-conversation-manager/pkg/conversationhandler/event_webchat.go
	// builds self=TypeWebchat/peer=TypeWebSession). c.Local/c.Peer are
	// read from the SAME Conversation-derived Case
	// (bin-flow-manager/pkg/activeflowhandler/actionhandle.go's
	// actionHandleCaseCreate, `peer, self = cv.Peer, cv.Self`), so they
	// already match whatever the originating Conversation's actual
	// self/peer types are -- the lookup hits correctly by construction,
	// not by a hardcoded-equality trick. See design doc
	// 2026-07-23-webchat-conversation-self-peer-type-unification-design.md §4.C.
	selfAddr := commonaddress.Address{
		Type:   c.Local.Type,
		Target: source,
	}
	peerAddr := commonaddress.Address{
		Type:   c.Peer.Type,
		Target: destination,
	}
	conversationType := caseMessagePeerTypeToConversationType(c.Peer.Type)

	conv, err := h.reqHandler.ConversationV1ConversationGetOrCreateBySelfAndPeer(ctx, c.CustomerID, conversationType, "", selfAddr, peerAddr)
	if err != nil {
		log.Errorf("Could not get or create conversation. err: %v", err)
		return nil, err
	}

	// Step 5: metadata write, FAIL-OPEN. If this RPC errors, log it and
	// continue to step 6 regardless -- the message must still be sent.
	if _, errMeta := h.reqHandler.ConversationV1ConversationUpdateMetadata(ctx, conv.ID, cvconversation.Metadata{ContactCaseID: &caseID}); errMeta != nil {
		log.Errorf("Could not update conversation metadata, continuing to send anyway (fail-open). err: %v", errMeta)
	}

	// Step 6: send. Uses the existing private no-permission-check helper
	// directly -- permission for this endpoint was already verified
	// against the Case's own customer_id (via caseGet's tenant check
	// above), not the conversation's, so ConversationMessageSend's own
	// permission check (against the conversation's customer_id) would be
	// redundant/wrong here.
	msg, err := h.conversationMessageSend(ctx, a, conv, text, nil)
	if err != nil {
		log.Errorf("Could not send the message. err: %v", err)
		return nil, err
	}

	return msg.ConvertWebhookMessage(), nil
}

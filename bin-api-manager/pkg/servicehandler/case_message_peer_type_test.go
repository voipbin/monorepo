package servicehandler

import (
	"testing"

	commonaddress "monorepo/bin-common-handler/models/address"
	cvconversation "monorepo/bin-conversation-manager/models/conversation"
)

func Test_caseMessagePeerTypeToConversationType(t *testing.T) {
	tests := []struct {
		name     string
		peerType commonaddress.Type
		expect   cvconversation.Type
	}{
		{"line", commonaddress.TypeLine, cvconversation.TypeLine},
		{"whatsapp", commonaddress.TypeWhatsApp, cvconversation.TypeWhatsApp},
		{"email", commonaddress.TypeEmail, cvconversation.TypeEmail},
		{"kakaotalk", commonaddress.TypeKakaoTalk, cvconversation.TypeKakaoTalk},
		{"poppy is not sent as an sms", commonaddress.TypePoppy, cvconversation.TypePoppy},
		{"tel", commonaddress.TypeTel, cvconversation.TypeMessage},
		{"unknown", commonaddress.Type("unknown"), cvconversation.TypeMessage},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := caseMessagePeerTypeToConversationType(tt.peerType); got != tt.expect {
				t.Errorf("Wrong match. expect: %s, got: %s", tt.expect, got)
			}
		})
	}
}

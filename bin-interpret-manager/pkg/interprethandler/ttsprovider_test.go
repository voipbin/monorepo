package interprethandler

import (
	"context"
	"testing"

	cmcall "monorepo/bin-call-manager/models/call"

	gomock "go.uber.org/mock/gomock"

	"monorepo/bin-interpret-manager/models/interpret"
)

func Test_baseLanguage(t *testing.T) {
	tests := []struct {
		in     string
		expect string
	}{
		{"en-US", "en"},
		{"en-GB", "en"},
		{"ES_es", "es"},
		{" es-ES ", "es"},
		{"es", "es"},
		{"ko-KR", "ko"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := baseLanguage(tt.in); got != tt.expect {
			t.Errorf("Wrong match. in: %q, expect: %q, got: %q", tt.in, tt.expect, got)
		}
	}
}

func Test_flow_ttsProvider(t *testing.T) {
	tests := []struct {
		name string

		requested string
		voiceID   string
		language  string

		expect string
	}{
		{"empty provider, en-US", "", "", "en-US", "piper"},
		{"empty provider, en-GB", "", "", "en-GB", "piper"},
		{"empty provider, es-ES", "", "", "es-ES", "piper"},
		{"empty provider, upper case and underscore", "", "", "ES_es", "piper"},
		{"empty provider, another language", "", "", "ko-KR", ""},
		{"empty provider, french", "", "", "fr-FR", ""},
		{"empty provider, no language", "", "", "", ""},
		{"empty provider with a voice", "", "voice-1", "en-US", ""},
		{"explicit elevenlabs", "elevenlabs", "", "en-US", "elevenlabs"},
		{"explicit gcp", "gcp", "", "es-ES", "gcp"},
		{"explicit aws", "aws", "", "en-US", "aws"},
		{"explicit piper", "piper", "", "ko-KR", "piper"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := flow{listenerLang: tt.language, voiceID: tt.voiceID}
			if got := f.ttsProvider(tt.requested); got != tt.expect {
				t.Errorf("Wrong match. expect: %q, got: %q", tt.expect, got)
			}
		})
	}
}

// The provider of the speaking is derived for each flow, on the three entry paths, and the row keeps the requested
// (empty) provider.
func Test_Create_ttsProviderPerFlow(t *testing.T) {
	tests := []struct {
		name string

		opts interpret.Options

		expectOut string // provider of the speaking in the language of the peer (out flow)
		expectIn  string // provider of the speaking in the language of the call (in flow)
	}{
		{
			name:      "en and es listeners are local",
			opts:      interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Direction: interpret.DirectionBoth},
			expectOut: "piper", expectIn: "piper",
		},
		{
			name:      "only the en listener is local",
			opts:      interpret.Options{Language: "en-GB", PeerLanguage: "ko-KR", Direction: interpret.DirectionBoth},
			expectOut: "", expectIn: "piper",
		},
		{
			name:      "only the es listener is local",
			opts:      interpret.Options{Language: "ko-KR", PeerLanguage: "es-ES", Direction: interpret.DirectionBoth},
			expectOut: "piper", expectIn: "",
		},
		{
			name:      "a voice keeps its own flow as it was",
			opts:      interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Direction: interpret.DirectionBoth, VoiceID: "voice-in"},
			expectOut: "piper", expectIn: "",
		},
		{
			name:      "an explicit provider is kept on both flows",
			opts:      interpret.Options{Language: "en-US", PeerLanguage: "es-ES", Direction: interpret.DirectionBoth, Provider: "aws"},
			expectOut: "aws", expectIn: "aws",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fx := newFixture(t)
			fx.stubPair(mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing), cbPair())
			fx.sequenceUUIDs(idSession, idOriginTr, idInTr)
			fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil)
			fx.useFakeDB()
			fx.useFakeCache()
			fm := fx.useFakeMedia()

			res, err := fx.h.Create(context.Background(), idCustomer, idActiveflow, idOriginCall, tt.opts)
			if err != nil || res == nil {
				t.Fatalf("Wrong match. expect: ok, got: %v, %v", res, err)
			}
			if res.Provider != tt.opts.Provider {
				t.Errorf("Wrong match. the row must keep the requested provider %q, got: %q", tt.opts.Provider, res.Provider)
			}

			if len(fm.speakings) != 2 {
				t.Fatalf("Wrong match. expect: 2 speakings, got: %+v", fm.speakings)
			}
			for _, sp := range fm.speakings {
				expect := tt.expectOut
				if sp.language == tt.opts.Language {
					expect = tt.expectIn
				}
				if sp.provider != expect {
					t.Errorf("Wrong match. language: %s, expect: %q, got: %q", sp.language, expect, sp.provider)
				}
			}
		})
	}
}

// The connect path (CreateForConfbridge) and the default of the other flows are the same: the rule lives in the
// start of the flow, not in the entry path.
func Test_CreateForConfbridge_ttsProvider(t *testing.T) {
	fx := newFixture(t)
	fx.sequenceUUIDs(idSession, idPeerSession, idOriginTr, idPeerTr)
	fx.db.EXPECT().InterpretCountActiveByCustomer(gomock.Any(), idCustomer).Return(0, nil)
	fx.useFakeDB()
	fx.useFakeCache()
	fm := fx.useFakeMedia()
	fx.stubCalls(cbPair(), mkCall(idOriginCall, cmcall.StatusProgressing), mkCall(idPeerCall, cmcall.StatusProgressing))

	origin := interpret.Options{Language: "en-US", PeerLanguage: "ko-KR"}
	peer := interpret.Options{Language: "ko-KR", PeerLanguage: "es-ES"}

	res, err := fx.h.CreateForConfbridge(context.Background(), idCustomer, idActiveflow, idConfbridge, idOriginCall, &origin, &peer)
	if err != nil || len(res) != 2 {
		t.Fatalf("Wrong match. got: %v, %v", res, err)
	}
	for _, r := range res {
		if r.Provider != "" {
			t.Errorf("Wrong match. the row must keep the requested provider, got: %q", r.Provider)
		}
	}

	if len(fm.speakings) != 2 {
		t.Fatalf("Wrong match. expect: 2 speakings, got: %+v", fm.speakings)
	}
	for _, sp := range fm.speakings {
		expect := ""
		if sp.language == "es-ES" {
			expect = "piper"
		}
		if sp.provider != expect {
			t.Errorf("Wrong match. language: %s, expect: %q, got: %q", sp.language, expect, sp.provider)
		}
	}
}

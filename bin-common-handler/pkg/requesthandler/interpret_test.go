package requesthandler

import (
	"context"
	"testing"

	"github.com/gofrs/uuid"

	"monorepo/bin-common-handler/models/identity"
	"monorepo/bin-common-handler/models/sock"

	"monorepo/bin-interpret-manager/models/interpret"
	"monorepo/bin-interpret-manager/models/utterance"
)

const interpretQueue = "bin-manager.interpret-manager.request"

func Test_InterpretV1Wrappers(t *testing.T) {
	id := uuid.FromStringOrNil("3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18")
	customerID := uuid.FromStringOrNil("7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30")
	activeflowID := uuid.FromStringOrNil("b1d3f5a7-9c6e-4f08-9a4a-6c8e0a2c4e52")
	callID := uuid.FromStringOrNil("5d7f9b1c-3e4a-4c68-8a0e-2c4e6a8c0e11")
	confbridgeID := uuid.FromStringOrNil("9b1d3f5a-7c8e-4a20-8c6c-8e0a2c4e6a84")
	originCallID := uuid.FromStringOrNil("2c4e6a8c-0e1f-4b32-9d5a-1b3d5f7a9c0e")

	opts := interpret.Options{
		Language:              "en-US",
		PeerLanguage:          "ko-KR",
		KeepOriginalAudio:     true,
		OriginalAttenuationDB: 12,
		Provider:              "test-provider",
		PeerVoiceID:           "voice-b",
	}
	const optsJSON = `{"language":"en-US","peer_language":"ko-KR","keep_original_audio":true,"original_attenuation_db":12,"provider":"test-provider","peer_voice_id":"voice-b"}`

	peerOpts := interpret.Options{Language: "ko-KR", PeerLanguage: "en-US", PeerVoiceID: "voice-a"}
	const peerOptsJSON = `{"language":"ko-KR","peer_language":"en-US","peer_voice_id":"voice-a"}`

	const resJSON = `{"id":"3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18","customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30","language":"en-US","status":"progressing"}`
	want := interpret.Interpret{
		Identity: identity.Identity{ID: id, CustomerID: customerID},
		Language: "en-US",
		Status:   interpret.StatusProgressing,
	}

	cases := []rpcCase{
		{
			name: "create", queue: interpretQueue,
			expectURI: "/v1/interprets", expectMethod: sock.RequestMethodPost, expectDataType: ContentTypeJSON,
			expectData:   `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30","activeflow_id":"b1d3f5a7-9c6e-4f08-9a4a-6c8e0a2c4e52","call_id":"5d7f9b1c-3e4a-4c68-8a0e-2c4e6a8c0e11","options":` + optsJSON + `}`,
			responseData: resJSON,
			call: func(h *requestHandler) (any, error) {
				return h.InterpretV1InterpretCreate(context.Background(), customerID, activeflowID, callID, opts)
			},
			expectRes: &want,
		},
		{
			name: "create_for_confbridge", queue: interpretQueue,
			expectURI: "/v1/interprets/confbridge", expectMethod: sock.RequestMethodPost, expectDataType: ContentTypeJSON,
			expectData:   `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30","activeflow_id":"b1d3f5a7-9c6e-4f08-9a4a-6c8e0a2c4e52","confbridge_id":"9b1d3f5a-7c8e-4a20-8c6c-8e0a2c4e6a84","origin_call_id":"2c4e6a8c-0e1f-4b32-9d5a-1b3d5f7a9c0e","origin_options":` + optsJSON + `,"peer_options":` + peerOptsJSON + `}`,
			responseData: `[` + resJSON + `]`,
			call: func(h *requestHandler) (any, error) {
				return h.InterpretV1InterpretCreateForConfbridge(context.Background(), customerID, activeflowID, confbridgeID, originCallID, &opts, &peerOpts)
			},
			expectRes: []*interpret.Interpret{&want},
		},
		{
			name: "create_for_confbridge_origin_only", queue: interpretQueue,
			expectURI: "/v1/interprets/confbridge", expectMethod: sock.RequestMethodPost, expectDataType: ContentTypeJSON,
			expectData:   `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30","activeflow_id":"b1d3f5a7-9c6e-4f08-9a4a-6c8e0a2c4e52","confbridge_id":"9b1d3f5a-7c8e-4a20-8c6c-8e0a2c4e6a84","origin_call_id":"2c4e6a8c-0e1f-4b32-9d5a-1b3d5f7a9c0e","origin_options":` + optsJSON + `,"peer_options":null}`,
			responseData: `[` + resJSON + `]`,
			call: func(h *requestHandler) (any, error) {
				return h.InterpretV1InterpretCreateForConfbridge(context.Background(), customerID, activeflowID, confbridgeID, originCallID, &opts, nil)
			},
			expectRes: []*interpret.Interpret{&want},
		},
		{
			name: "get", queue: interpretQueue,
			expectURI: "/v1/interprets/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18", expectMethod: sock.RequestMethodGet, expectDataType: ContentTypeNone,
			responseData: resJSON,
			call: func(h *requestHandler) (any, error) {
				return h.InterpretV1InterpretGet(context.Background(), id)
			},
			expectRes: &want,
		},
		{
			name: "list", queue: interpretQueue,
			expectURI: "/v1/interprets?page_token=2026-01-01T00%3A00%3A00.000000Z&page_size=10", expectMethod: sock.RequestMethodGet, expectDataType: ContentTypeJSON,
			expectData:   `{"customer_id":"7c9e1a3b-5d4f-4d86-a028-4a6c8e0a2d30"}`,
			responseData: `[` + resJSON + `]`,
			call: func(h *requestHandler) (any, error) {
				return h.InterpretV1InterpretList(context.Background(), "2026-01-01T00:00:00.000000Z", 10, map[interpret.Field]any{interpret.FieldCustomerID: customerID})
			},
			expectRes: []interpret.Interpret{want},
		},
		{
			name: "stop", queue: interpretQueue,
			expectURI: "/v1/interprets/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/stop", expectMethod: sock.RequestMethodPost, expectDataType: ContentTypeNone,
			responseData: resJSON,
			call: func(h *requestHandler) (any, error) {
				return h.InterpretV1InterpretStop(context.Background(), id)
			},
			expectRes: &want,
		},
		{
			name: "stop_by_call", queue: interpretQueue,
			expectURI: "/v1/interprets/stop", expectMethod: sock.RequestMethodPost, expectDataType: ContentTypeJSON,
			expectData:   `{"call_id":"5d7f9b1c-3e4a-4c68-8a0e-2c4e6a8c0e11"}`,
			responseData: resJSON,
			call: func(h *requestHandler) (any, error) {
				return h.InterpretV1InterpretStopByCall(context.Background(), callID)
			},
			expectRes: &want,
		},
		{
			name: "stop_by_confbridge", queue: interpretQueue,
			expectURI: "/v1/interprets/stop", expectMethod: sock.RequestMethodPost, expectDataType: ContentTypeJSON,
			expectData:   `{"confbridge_id":"9b1d3f5a-7c8e-4a20-8c6c-8e0a2c4e6a84"}`,
			responseData: `[` + resJSON + `]`,
			call: func(h *requestHandler) (any, error) {
				return h.InterpretV1InterpretStopByConfbridge(context.Background(), confbridgeID)
			},
			expectRes: []*interpret.Interpret{&want},
		},
		{
			name: "delete", queue: interpretQueue,
			expectURI: "/v1/interprets/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18", expectMethod: sock.RequestMethodDelete, expectDataType: ContentTypeNone,
			responseData: resJSON,
			call: func(h *requestHandler) (any, error) {
				return h.InterpretV1InterpretDelete(context.Background(), id)
			},
			expectRes: &want,
		},
		{
			name: "utterance_list", queue: interpretQueue,
			expectURI: "/v1/interprets/3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18/utterances?page_token=tok&page_size=5", expectMethod: sock.RequestMethodGet, expectDataType: ContentTypeNone,
			responseData: `[{"id":"3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18","interpret_id":"3a5c7e9b-1d2f-4b64-8c06-2e4a6c8e0b18"}]`,
			call: func(h *requestHandler) (any, error) {
				return h.InterpretV1UtteranceList(context.Background(), id, "tok", 5)
			},
			expectRes: []utterance.Utterance{{Identity: identity.Identity{ID: id}, InterpretID: id}},
		},
		{
			name: "call_volume_set", queue: "bin-manager.call-manager.request",
			expectURI: "/v1/calls/5d7f9b1c-3e4a-4c68-8a0e-2c4e6a8c0e11/volume", expectMethod: sock.RequestMethodPost, expectDataType: ContentTypeJSON,
			expectData:   `{"rx_gain":-4.5}`,
			responseData: `{}`,
			call: func(h *requestHandler) (any, error) {
				return nil, h.CallV1CallVolumeSet(context.Background(), callID, -4.5)
			},
			expectRes: nil,
		},
		{
			name: "call_join_volume_set", queue: "bin-manager.call-manager.request",
			expectURI: "/v1/calls/5d7f9b1c-3e4a-4c68-8a0e-2c4e6a8c0e11/join_volume", expectMethod: sock.RequestMethodPost, expectDataType: ContentTypeJSON,
			expectData:   `{"rx_gain":-4}`,
			responseData: `{}`,
			call: func(h *requestHandler) (any, error) {
				return nil, h.CallV1CallJoinVolumeSet(context.Background(), callID, -4)
			},
			expectRes: nil,
		},
	}

	runRPCCases(t, cases)
}

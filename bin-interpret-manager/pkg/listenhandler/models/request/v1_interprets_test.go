package request

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/gofrs/uuid"

	"monorepo/bin-interpret-manager/models/interpret"
)

var (
	idA = uuid.FromStringOrNil("6f1c0a52-3d0e-4a0c-9d1a-0a1b2c3d4e21")
	idB = uuid.FromStringOrNil("6f1c0a52-3d0e-4a0c-9d1a-0a1b2c3d4e22")
	idC = uuid.FromStringOrNil("6f1c0a52-3d0e-4a0c-9d1a-0a1b2c3d4e23")
	idD = uuid.FromStringOrNil("6f1c0a52-3d0e-4a0c-9d1a-0a1b2c3d4e24")
)

func Test_V1DataInterpretsPost(t *testing.T) {
	raw := `{"customer_id":"` + idA.String() + `","activeflow_id":"` + idB.String() + `","call_id":"` + idC.String() + `",` +
		`"options":{"origin_language":"en-US","peer_language":"ko-KR","keep_original_audio":true,"original_attenuation_db":12,"provider":"gcp","origin_voice_id":"v1","peer_voice_id":"v2"}}`

	want := V1DataInterpretsPost{
		CustomerID: idA, ActiveflowID: idB, CallID: idC,
		Options: interpret.Options{OriginLanguage: "en-US", PeerLanguage: "ko-KR", KeepOriginalAudio: true, OriginalAttenuationDB: 12, Provider: "gcp", OriginVoiceID: "v1", PeerVoiceID: "v2"},
	}

	var got V1DataInterpretsPost
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}

	if err := json.Unmarshal([]byte(`{"call_id":123}`), &got); err == nil {
		t.Error("wrong type must fail")
	}
}

func Test_V1DataInterpretsConfbridgePost(t *testing.T) {
	raw := `{"customer_id":"` + idA.String() + `","activeflow_id":"` + idB.String() + `","confbridge_id":"` + idC.String() + `","origin_call_id":"` + idD.String() + `","options":{"origin_language":"en-US"}}`

	var got V1DataInterpretsConfbridgePost
	if err := json.Unmarshal([]byte(raw), &got); err != nil {
		t.Fatal(err)
	}
	want := V1DataInterpretsConfbridgePost{CustomerID: idA, ActiveflowID: idB, ConfbridgeID: idC, OriginCallID: idD, Options: interpret.Options{OriginLanguage: "en-US"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func Test_V1DataInterpretsStopPost(t *testing.T) {
	tests := []struct {
		name        string
		raw         string
		wantCall    *uuid.UUID
		wantConf    *uuid.UUID
		wantMarshal string
	}{
		{"call only", `{"call_id":"` + idA.String() + `"}`, &idA, nil, `{"call_id":"` + idA.String() + `"}`},
		{"confbridge only", `{"confbridge_id":"` + idB.String() + `"}`, nil, &idB, `{"confbridge_id":"` + idB.String() + `"}`},
		{"empty", `{}`, nil, nil, `{}`},
		{"null values", `{"call_id":null,"confbridge_id":null}`, nil, nil, `{}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got V1DataInterpretsStopPost
			if err := json.Unmarshal([]byte(tt.raw), &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got.CallID, tt.wantCall) || !reflect.DeepEqual(got.ConfbridgeID, tt.wantConf) {
				t.Errorf("got %+v", got)
			}
			out, _ := json.Marshal(got)
			if string(out) != tt.wantMarshal {
				t.Errorf("marshal = %s, want %s", out, tt.wantMarshal)
			}
		})
	}
}

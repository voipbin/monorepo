package websockhandler

import (
	"errors"
	"testing"

	"monorepo/bin-api-manager/pkg/serviceerrors"
	cmexternalmedia "monorepo/bin-call-manager/models/externalmedia"
	"monorepo/bin-call-manager/pkg/streamrelay"
)

func Test_validateMediaStreamPullOption(t *testing.T) {
	tests := []struct {
		name    string
		refType cmexternalmedia.ReferenceType
		mode    string
		listen  string
		speak   string

		wantMode   streamrelay.MediaMode
		wantListen streamrelay.Direction
		wantSpeak  streamrelay.Direction
		wantErr    bool
	}{
		{"call defaults", cmexternalmedia.ReferenceTypeCall, "", "", "", streamrelay.MediaModeJSON, streamrelay.DirectionIn, streamrelay.DirectionOut, false},
		{"call explicit", cmexternalmedia.ReferenceTypeCall, "binary", "both", "none", streamrelay.MediaModeBinary, streamrelay.DirectionBoth, streamrelay.DirectionNone, false},
		{"call bad mode", cmexternalmedia.ReferenceTypeCall, "rtp", "", "", "", "", "", true},
		{"call bad direction", cmexternalmedia.ReferenceTypeCall, "", "left", "", "", "", "", true},
		{"call both none", cmexternalmedia.ReferenceTypeCall, "", "none", "none", "", "", "", true},
		{"conference fixed both", cmexternalmedia.ReferenceTypeConfbridge, "binary", "in", "in", streamrelay.MediaModeBinary, streamrelay.DirectionBoth, streamrelay.DirectionBoth, false},
		{"conference bad mode", cmexternalmedia.ReferenceTypeConfbridge, "audiosocket", "", "", "", "", "", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, l, s, err := validateMediaStreamPullOption(tt.refType, tt.mode, tt.listen, tt.speak)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil && !errors.Is(err, serviceerrors.ErrInvalidArgument) {
				t.Errorf("the error must map to a 400: %v", err)
			}
			if err == nil && (m != tt.wantMode || l != tt.wantListen || s != tt.wantSpeak) {
				t.Errorf("got %s %s %s, want %s %s %s", m, l, s, tt.wantMode, tt.wantListen, tt.wantSpeak)
			}
		})
	}
}

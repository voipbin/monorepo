package streamrelay

import (
	"testing"

	"monorepo/bin-call-manager/models/externalmedia"
)

func Test_IsValidMarkName(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want bool
	}{
		{"simple", "mark1", true},
		{"with punctuation", "step-1.part:2_a", true},
		{"empty", "", false},
		{"too long", makeLongPath(65), false},
		{"exactly max", makeLongPath(64), true},
		{"invalid char space", "mark 1", false},
		{"invalid char slash", "mark/1", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isValidMarkName(tt.in); got != tt.want {
				t.Errorf("isValidMarkName(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func Test_MediaModeIsValid(t *testing.T) {
	if !MediaModeJSON.IsValid() {
		t.Error("json should be valid")
	}
	if !MediaModeBinary.IsValid() {
		t.Error("binary should be valid")
	}
	if MediaMode("bogus").IsValid() {
		t.Error("bogus should not be valid")
	}
}

func Test_DirectionIsValid(t *testing.T) {
	for _, d := range []Direction{DirectionNone, DirectionIn, DirectionOut, DirectionBoth} {
		if !d.IsValid() {
			t.Errorf("%s should be valid", d)
		}
	}
	if Direction("bogus").IsValid() {
		t.Error("bogus should not be valid")
	}
}

func Test_ParseCustomerEvent(t *testing.T) {
	tests := []struct {
		name    string
		data    string
		want    Event
		wantErr bool
	}{
		{"clear", `{"event":"clear"}`, EventClear, false},
		{"mark", `{"event":"mark","name":"m1"}`, EventMark, false},
		{"media", `{"event":"media","payload":"abcd"}`, EventMedia, false},
		{"no event", `{"foo":"bar"}`, "", true},
		{"invalid json", `not json`, "", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseCustomerEvent([]byte(tt.data))
			if tt.wantErr {
				if err == nil {
					t.Errorf("expected an error, got nil")
				}
				return
			}
			if err != nil {
				t.Errorf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func Test_Direction_ExternalMediaDirection(t *testing.T) {
	tests := []struct {
		in   Direction
		want externalmedia.Direction
	}{
		{DirectionNone, externalmedia.DirectionNone},
		{DirectionIn, externalmedia.DirectionIn},
		{DirectionOut, externalmedia.DirectionOut},
		{DirectionBoth, externalmedia.DirectionBoth},
	}
	for _, tt := range tests {
		if got := tt.in.ExternalMediaDirection(); got != tt.want {
			t.Errorf("ExternalMediaDirection(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

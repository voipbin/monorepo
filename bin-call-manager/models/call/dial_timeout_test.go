package call

import "testing"

func Test_IsValidDialTimeout(t *testing.T) {
	tests := []struct {
		name string
		ms   int
		want bool
	}{
		{"default", 0, true},
		{"minimum", 5000, true},
		{"maximum", 120000, true},
		{"not a whole second", 5001, true},
		{"below minimum", 4999, false},
		{"above maximum", 120001, false},
		{"seconds by mistake", 30, false},
		{"negative", -1, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsValidDialTimeout(tt.ms); got != tt.want {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.want, got)
			}
		})
	}
}

func Test_DialTimeoutSeconds(t *testing.T) {
	tests := []struct {
		name string
		ms   int
		want int
	}{
		{"default", 0, 60},
		{"minimum", 5000, 5},
		{"rounded up", 5001, 6},
		{"rounded up from just below", 29999, 30},
		{"maximum", 120000, 120},
		{"below minimum", 4999, 60},
		{"above maximum", 120001, 60},
		{"seconds by mistake", 30, 60},
		{"negative", -5000, 60},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := DialTimeoutSeconds(tt.ms, 60); got != tt.want {
				t.Errorf("Wrong match. expect: %d, got: %d", tt.want, got)
			}
		})
	}
}

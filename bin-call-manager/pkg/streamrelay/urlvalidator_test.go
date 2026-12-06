package streamrelay

import "testing"

func Test_ValidateCustomerURLSyntax(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		wantErr bool
	}{
		{"valid wss", "wss://example.com/stream", false},
		{"valid wss with port", "wss://example.com:9443/stream", false},
		{"empty", "", true},
		{"wrong scheme ws", "ws://example.com/stream", true},
		{"wrong scheme https", "https://example.com/stream", true},
		{"userinfo", "wss://user:pass@example.com/stream", true},
		{"no host", "wss:///stream", true},
		{"literal loopback ipv4", "wss://127.0.0.1/stream", true},
		{"literal private ipv4 10/8", "wss://10.1.2.3/stream", true},
		{"literal private ipv4 172.16", "wss://172.16.0.5/stream", true},
		{"literal private ipv4 192.168", "wss://192.168.1.1/stream", true},
		{"literal link-local", "wss://169.254.169.254/stream", true},
		{"literal cgn", "wss://100.64.0.1/stream", true},
		{"literal public ipv4", "wss://8.8.8.8/stream", false},
		{"literal loopback ipv6", "wss://[::1]/stream", true},
		{"literal unique local ipv6", "wss://[fc00::1]/stream", true},
		{"literal link-local ipv6", "wss://[fe80::1]/stream", true},
		{"literal public ipv6", "wss://[2606:4700:4700::1111]/stream", false},
		{"ipv4 mapped ipv6 loopback", "wss://[::ffff:127.0.0.1]/stream", true},
		{"6to4 embedding private", "wss://[2002:0a01:0203::]/stream", true},
		{"nat64 embedding private", "wss://[64:ff9b::0a01:0203]/stream", true},
		{"too long", "wss://example.com/" + makeLongPath(3000), true},
		{"invalid port", "wss://example.com:999999/stream", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateCustomerURLSyntax(tt.raw)
			if tt.wantErr && err == nil {
				t.Errorf("expected an error, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Errorf("expected no error, got: %v", err)
			}
		})
	}
}

func makeLongPath(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = 'a'
	}
	return string(b)
}

func Test_DialControlCheck(t *testing.T) {
	tests := []struct {
		name    string
		address string
		wantErr bool
	}{
		{"public ipv4", "8.8.8.8:443", false},
		{"private ipv4", "10.0.0.1:443", true},
		{"loopback ipv4", "127.0.0.1:443", true},
		{"link-local ipv4 metadata", "169.254.169.254:443", true},
		{"public ipv6", "[2606:4700:4700::1111]:443", false},
		{"loopback ipv6", "[::1]:443", true},
		{"ipv4-mapped private", "[::ffff:10.0.0.1]:443", true},
		{"ipv4-compatible loopback", "[::7f00:1]:443", true},
		{"unique local ipv6", "[fd00::1]:443", true},
		{"zone id is rejected", "[fe80::1%eth0]:443", true},
		{"6to4 embedding private", "[2002:0a00:0001::1]:443", true},
		{"nat64 embedding loopback", "[64:ff9b::7f00:1]:443", true},
		{"site-local", "[fec0::1]:443", true},
		{"malformed", "not-an-address", true},
		{"hostname not literal ip", "example.com:443", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := dialControlCheck(tt.address)
			if tt.wantErr && err == nil {
				t.Errorf("expected an error, got nil")
			}
			if !tt.wantErr && err != nil {
				t.Errorf("expected no error, got: %v", err)
			}
		})
	}
}

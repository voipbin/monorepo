package netguard

import (
	"errors"
	"strings"
	"testing"
)

func Test_ParseURL(t *testing.T) {
	tests := []struct {
		name string
		url  string

		expectErr error
	}{
		{name: "https", url: "https://example.com/a.wav?x=1#y"},
		{name: "http with port", url: "http://example.com:8080/a.wav"},
		{name: "upper case scheme", url: "HTTPS://Example.com/a.wav"},
		{name: "user and password", url: "https://user:secret@example.com/a.wav"},
		{name: "at sign in the path", url: "https://example.com/a@b@c.wav"},
		{name: "public address", url: "http://8.8.8.8/a.wav"},
		{name: "public ipv6", url: "http://[2606:4700:4700::1111]:80/a.wav"},
		{name: "punycode and underscore", url: "http://xn--bj0bj06e.my_host.example./a"},
		{name: "empty port", url: "http://example.com:/a"},

		{name: "no scheme", url: "example.com/a.wav", expectErr: ErrInvalidURL},
		{name: "protocol relative", url: "//example.com/a.wav", expectErr: ErrInvalidURL},
		{name: "local sound name", url: "hello-world", expectErr: ErrInvalidURL},
		{name: "ftp", url: "ftp://example.com/a.wav", expectErr: ErrInvalidURL},
		{name: "file", url: "file:///etc/passwd", expectErr: ErrInvalidURL},
		{name: "opaque", url: "http:example.com", expectErr: ErrInvalidURL},
		{name: "no host", url: "http:///a.wav", expectErr: ErrInvalidURL},
		{name: "port only", url: "http://:80/a.wav", expectErr: ErrInvalidURL},
		{name: "backslash", url: "http://example.com\\@127.0.0.1/", expectErr: ErrInvalidURL},
		{name: "line break", url: "http://example.com/a\r\nb", expectErr: ErrInvalidURL},
		{name: "space in the host", url: "http://exa mple.com/", expectErr: ErrInvalidURL},
		{name: "two at signs", url: "http://a@b@example.com/", expectErr: ErrInvalidURL},
		{name: "encoded host", url: "http://%31%32%37.0.0.1/", expectErr: ErrInvalidURL},
		{name: "full width digits", url: "http://１２７.0.0.1/", expectErr: ErrInvalidURL},
		{name: "unicode name", url: "http://한글.example/", expectErr: ErrInvalidURL},
		{name: "sign in the host", url: "http://a!b.example.com/", expectErr: ErrInvalidURL},
		{name: "port zero", url: "http://example.com:0/", expectErr: ErrInvalidURL},
		{name: "port too large", url: "http://example.com:65536/", expectErr: ErrInvalidURL},
		{name: "decimal address", url: "http://2130706433/", expectErr: ErrInvalidURL},
		{name: "hexadecimal address", url: "http://0x7f000001/", expectErr: ErrInvalidURL},
		{name: "hexadecimal label", url: "http://127.0.0.0x1/", expectErr: ErrInvalidURL},
		{name: "octal address", url: "http://0177.0.0.1/", expectErr: ErrInvalidURL},
		{name: "short address", url: "http://127.1/", expectErr: ErrInvalidURL},
		{name: "trailing dot", url: "http://127.0.0.1./", expectErr: ErrInvalidURL},
		{name: "decimal with trailing dot", url: "http://2130706433./", expectErr: ErrInvalidURL},
		{name: "brackets around a name", url: "http://[example.com]/", expectErr: ErrInvalidURL},
		{name: "loopback", url: "http://127.0.0.1/", expectErr: ErrBlocked},
		{name: "private behind a user", url: "http://user@10.0.0.1/", expectErr: ErrBlocked},
		{name: "loopback ipv6", url: "http://[::1]/", expectErr: ErrBlocked},
		{name: "mapped", url: "http://[::ffff:169.254.169.254]/", expectErr: ErrBlocked},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, err := ParseURL(tt.url)
			if tt.expectErr == nil {
				if err != nil || res == nil {
					t.Errorf("Wrong match. expect: ok, got: %v", err)
				}
				return
			}
			if !errors.Is(err, tt.expectErr) {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
			}
			if err != nil && strings.Contains(err.Error(), "127.0.0.1") {
				t.Errorf("Wrong match. the error holds the url: %v", err)
			}
		})
	}
}

func Test_CheckSourceURL(t *testing.T) {
	tests := []struct {
		name string
		url  string

		expectErr error
	}{
		{name: "name", url: "https://docs.example.com/guide?token=1"},
		{name: "unicode name", url: "https://한글.example/guide"},
		{name: "public address", url: "http://8.8.8.8/a"},
		{name: "localhost is judged at connection time", url: "http://localhost/a"},

		{name: "ftp", url: "ftp://example.com/a", expectErr: ErrInvalidURL},
		{name: "file", url: "file:///etc/passwd", expectErr: ErrInvalidURL},
		{name: "no scheme", url: "example.com", expectErr: ErrInvalidURL},
		{name: "no host", url: "http:///a", expectErr: ErrInvalidURL},
		{name: "unparsable", url: "http://%zz", expectErr: ErrInvalidURL},
		{name: "private", url: "http://192.168.1.100:8000/a", expectErr: ErrBlocked},
		{name: "metadata", url: "http://169.254.169.254/latest", expectErr: ErrBlocked},
		{name: "ipv6 loopback", url: "http://[::1]/", expectErr: ErrBlocked},
		{name: "zone", url: "http://[fe80::1%25eth0]/", expectErr: ErrBlocked},
		{name: "decimal", url: "http://2130706433/", expectErr: ErrBlocked},
		{name: "hexadecimal", url: "http://0x7f.0.0.1/", expectErr: ErrBlocked},
		{name: "trailing dot", url: "http://127.0.0.1./", expectErr: ErrBlocked},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckSourceURL(tt.url)
			if tt.expectErr == nil {
				if err != nil {
					t.Errorf("Wrong match. expect: ok, got: %v", err)
				}
				return
			}
			if !errors.Is(err, tt.expectErr) {
				t.Errorf("Wrong match. expect: %v, got: %v", tt.expectErr, err)
			}
		})
	}
}

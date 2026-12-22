package poppysession

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"testing"
	"time"
)

func Test_isAllowedIP(t *testing.T) {
	tests := []struct {
		ip     string
		expect bool
	}{
		// allowed: public addresses
		{"93.184.216.34", true},
		{"8.8.8.8", true},
		{"1.1.1.1", true},
		{"2606:4700:4700::1111", true},
		{"2a00:1450:4001:81b::200e", true},

		// refused: loopback, unspecified, link-local, multicast, broadcast
		{"127.0.0.1", false},
		{"127.255.255.255", false},
		{"::1", false},
		{"0.0.0.0", false},
		{"::", false},
		{"169.254.169.254", false},
		{"169.254.0.1", false},
		{"fe80::1", false},
		{"224.0.0.1", false},
		{"239.255.255.255", false},
		{"ff02::1", false},
		{"255.255.255.255", false},

		// refused: private
		{"10.0.0.1", false},
		{"10.255.255.255", false},
		{"172.16.0.1", false},
		{"172.31.255.255", false},
		{"192.168.0.1", false},
		{"192.168.255.255", false},
		{"fc00::1", false},
		{"fd12:3456:789a::1", false},

		// refused ranges, boundary values (first and last address, and the address next to the range)
		{"0.0.0.1", false},
		{"0.255.255.255", false},
		{"100.64.0.0", false},
		{"100.127.255.255", false},
		{"100.63.255.255", true},
		{"100.128.0.0", true},
		{"192.0.0.1", false},
		{"192.0.1.1", true},
		{"192.0.2.1", false},
		{"192.88.99.1", false},
		{"198.18.0.1", false},
		{"198.19.255.255", false},
		{"198.20.0.1", true},
		{"198.51.100.7", false},
		{"203.0.113.7", false},
		{"240.0.0.1", false},
		{"254.255.255.255", false},

		// refused: IPv6 ranges
		{"::2", false},
		{"64:ff9b::808:808", false},
		{"::ffff:0:7f00:1", false},
		{"::ffff:0:808:808", false},
		{"64:ff9b:1::1", false},
		{"100::1", false},
		{"2001::1", false},
		{"2001:2::1", false},
		{"2001:10::1", false},
		{"2001:20::1", false},
		{"2001:db8::1", false},
		{"2002:c000:204::1", false},
		{"3fff::1", false},
		{"5f00::1", false},
		{"fec0::1", false},

		// refused ranges of the special-purpose address registries, boundary values (first and last address, and the address next to the range)
		{"192.31.195.255", true},
		{"192.31.196.0", false},
		{"192.31.196.255", false},
		{"192.31.197.0", true},
		{"192.52.192.255", true},
		{"192.52.193.0", false},
		{"192.52.193.255", false},
		{"192.52.194.0", true},
		{"192.175.47.255", true},
		{"192.175.48.0", false},
		{"192.175.48.255", false},
		{"192.175.49.0", true},
		{"100:0:0:1::", false},
		{"100:0:0:1:ffff:ffff:ffff:ffff", false},
		{"100:0:0:2::", true},
		{"2620:4f:7fff:ffff:ffff:ffff:ffff:ffff", true},
		{"2620:4f:8000::", false},
		{"2620:4f:8000:ffff:ffff:ffff:ffff:ffff", false},
		{"2620:4f:8001::", true},
		{"2000:ffff:ffff:ffff:ffff:ffff:ffff:ffff", true},
		{"2001::", false},
		{"2001:1::1", false},
		{"2001:1::2", false},
		{"2001:1::3", false},
		{"2001:3::1", false},
		{"2001:4:112::1", false},
		{"2001:30::1", false},
		{"2001:40::1", false},
		{"2001:1ff::", false},
		{"2001:1ff:ffff:ffff:ffff:ffff:ffff:ffff", false},
		{"2001:200::", true},
		{"2001:db7:ffff:ffff:ffff:ffff:ffff:ffff", true},
		{"2001:db8::", false},
		{"2001:db8:ffff:ffff:ffff:ffff:ffff:ffff", false},
		{"2001:db9::", true},
		{"::ffff:192.31.196.1", false},
		{"::ffff:192.52.193.1", false},
		{"::ffff:192.175.48.1", false},
		{"::ffff:192.31.195.255", true},

		// IPv4-mapped IPv6 addresses are judged as the IPv4 address they carry
		{"::ffff:10.0.0.1", false},
		{"::ffff:127.0.0.1", false},
		{"::ffff:169.254.169.254", false},
		{"::ffff:93.184.216.34", true},
		{"::ffff:100.64.0.1", false},
		{"::ffff:192.0.2.1", false},
		{"::ffff:198.18.0.1", false},
		{"::ffff:203.0.113.9", false},
		{"::ffff:240.0.0.1", false},
	}

	for _, tt := range tests {
		t.Run(tt.ip, func(t *testing.T) {
			ip, err := netip.ParseAddr(tt.ip)
			if err != nil {
				t.Fatalf("Wrong match. could not parse the test address: %v", err)
			}

			if got := isAllowedIP(ip); got != tt.expect {
				t.Errorf("Wrong match. ip: %s, expect: %v, got: %v", tt.ip, tt.expect, got)
			}
		})
	}
}

func Test_isAllowedIP_zone(t *testing.T) {
	ip, err := netip.ParseAddr("2606:4700:4700::1111%eth0")
	if err != nil {
		t.Fatalf("Wrong match. could not parse the test address: %v", err)
	}
	if isAllowedIP(ip) {
		t.Errorf("Wrong match. an address with a zone must be refused")
	}
}

func Test_checkAddress(t *testing.T) {
	tests := []struct {
		name    string
		address string
		allowed bool
	}{
		{"public address on 443", "93.184.216.34:443", true},
		{"public IPv6 address on 443", "[2606:4700:4700::1111]:443", true},
		{"public address on 80", "93.184.216.34:80", false},
		{"public address on 8443", "93.184.216.34:8443", false},
		{"loopback on 443", "127.0.0.1:443", false},
		{"private on 443", "10.0.0.5:443", false},
		{"metadata address on 443", "169.254.169.254:443", false},
		{"IPv4-mapped private on 443", "[::ffff:10.0.0.5]:443", false},
		{"IPv4-mapped carrier-grade NAT on 443", "[::ffff:100.64.0.1]:443", false},
		{"IPv4-mapped documentation range on 443", "[::ffff:192.0.2.1]:443", false},
		{"host name instead of an address", "example.com:443", false},
		{"no port", "93.184.216.34", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkAddress("tcp", tt.address, nil)
			if tt.allowed {
				if err != nil {
					t.Errorf("Wrong match. expect: allowed, got: %v", err)
				}
				return
			}

			if !errors.Is(err, errBlockedAddress) {
				t.Errorf("Wrong match. expect: errBlockedAddress, got: %v", err)
			}
		})
	}
}

// Test_productionClient_refusesLoopback sends a request through the production client to a name that
// resolves to loopback addresses: the dial is refused by the address guard before any connection.
func Test_productionClient_refusesLoopback(t *testing.T) {
	client := newProductionClient(3 * time.Second)

	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://localhost/.well-known/poppy.json", nil)
	if err != nil {
		t.Fatalf("Wrong match. expect: ok, got: %v", err)
	}

	resp, err := client.Do(req)
	if err == nil {
		_ = resp.Body.Close()
		t.Fatalf("Wrong match. expect: a refused request, got a response")
	}
	if !errors.Is(err, errBlockedAddress) {
		t.Errorf("Wrong match. expect: errBlockedAddress, got: %v", err)
	}
}

// Test_productionClient_refusesLiteralAddresses covers literal addresses, other ports and other schemes.
func Test_productionClient_refusesLiteralAddresses(t *testing.T) {
	tests := []struct {
		name string
		url  string
	}{
		{"private address", "https://10.0.0.5/.well-known/poppy.json"},
		{"loopback address", "https://127.0.0.1/.well-known/poppy.json"},
		{"metadata address", "https://169.254.169.254/.well-known/poppy.json"},
		{"IPv6 loopback", "https://[::1]/.well-known/poppy.json"},
		{"other port on a public address", "https://93.184.216.34:8443/.well-known/poppy.json"},
		{"other port on loopback", "https://127.0.0.1:8443/.well-known/poppy.json"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := newProductionClient(3 * time.Second)

			req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, tt.url, nil)
			if err != nil {
				t.Fatalf("Wrong match. expect: ok, got: %v", err)
			}

			resp, err := client.Do(req)
			if err == nil {
				_ = resp.Body.Close()
				t.Fatalf("Wrong match. expect: a refused request, got a response")
			}
			if !errors.Is(err, errBlockedAddress) {
				t.Errorf("Wrong match. expect: errBlockedAddress, got: %v", err)
			}
		})
	}
}

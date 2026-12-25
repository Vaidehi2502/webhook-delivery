package safedial

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestIsDisallowedIP(t *testing.T) {
	cases := []struct {
		ip      string
		blocked bool
	}{
		// Allowed public addresses.
		{"8.8.8.8", false},
		{"1.1.1.1", false},
		{"93.184.216.34", false}, // example.com
		{"2606:4700:4700::1111", false},

		// Loopback.
		{"127.0.0.1", true},
		{"127.5.6.7", true},
		{"::1", true},

		// Private.
		{"10.0.0.1", true},
		{"172.16.0.1", true},
		{"172.31.255.255", true},
		{"192.168.1.1", true},
		{"fd00::1", true},

		// Link-local, incl. cloud metadata.
		{"169.254.169.254", true},
		{"169.254.1.1", true},
		{"fe80::1", true},

		// Unspecified / broadcast / multicast.
		{"0.0.0.0", true},
		{"::", true},
		{"255.255.255.255", true},
		{"224.0.0.1", true},
		{"ff02::1", true},

		// Reserved ranges.
		{"100.64.0.1", true}, // CGNAT
		{"192.0.2.1", true},  // TEST-NET-1
		{"240.0.0.1", true},  // class E

		// IPv4-mapped IPv6 must be judged as its IPv4.
		{"::ffff:127.0.0.1", true},
		{"::ffff:10.0.0.1", true},
		{"::ffff:8.8.8.8", false},
	}
	for _, c := range cases {
		ip := net.ParseIP(c.ip)
		if ip == nil {
			t.Fatalf("bad test IP %q", c.ip)
		}
		if got := IsDisallowedIP(ip); got != c.blocked {
			t.Errorf("IsDisallowedIP(%s) = %v, want %v", c.ip, got, c.blocked)
		}
	}
}

func TestIsDisallowedIPNil(t *testing.T) {
	if !IsDisallowedIP(nil) {
		t.Fatal("nil IP must be disallowed")
	}
}

// TestTransportBlocksLoopback proves the dialer refuses a real connection to a
// loopback server even though the request would otherwise succeed.
func TestTransportBlocksLoopback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	client := &http.Client{Transport: NewTransport(2 * time.Second), Timeout: 2 * time.Second}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, srv.URL, nil)
	resp, err := client.Do(req)
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("expected loopback connection to be blocked")
	}
	if !strings.Contains(err.Error(), "internal address") {
		t.Fatalf("error = %v, want it to mention an internal address", err)
	}
}

// TestTransportAllowsPublic confirms a non-internal target is dialed (the
// connection may still fail to complete, but not because we blocked it).
func TestTransportAllowsPublic(t *testing.T) {
	// Resolve a public hostname to an address and dial via the control hook
	// directly, avoiding real network egress from the test environment.
	if err := control("tcp", "93.184.216.34:443", nil); err != nil {
		t.Fatalf("public address wrongly blocked: %v", err)
	}
}

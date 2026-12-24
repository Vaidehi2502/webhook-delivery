package api

import "testing"

func TestValidateWebhookURL(t *testing.T) {
	cases := []struct {
		name string
		url  string
		ok   bool
	}{
		{"https public", "https://example.com/hook", true},
		{"http public host", "http://hooks.example.org:8080/path", true},
		{"public ip", "https://93.184.216.34/hook", true},
		{"empty", "", false},
		{"no scheme", "example.com/hook", false},
		{"ftp scheme", "ftp://example.com", false},
		{"no host", "https://", false},
		{"loopback name allowed structurally", "http://localhost/hook", true}, // caught at dial time
		{"loopback ip", "http://127.0.0.1/hook", false},
		{"private ip", "http://10.0.0.5/hook", false},
		{"link-local metadata", "http://169.254.169.254/latest/meta-data", false},
		{"ipv6 loopback", "http://[::1]/hook", false},
		{"unspecified", "http://0.0.0.0/hook", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := validateWebhookURL(c.url)
			if c.ok && err != nil {
				t.Fatalf("validateWebhookURL(%q) = %v, want nil", c.url, err)
			}
			if !c.ok && err == nil {
				t.Fatalf("validateWebhookURL(%q) = nil, want error", c.url)
			}
		})
	}
}

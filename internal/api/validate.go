package api

import (
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/Vaidehi2502/webhook-delivery/internal/safedial"
)

// validateWebhookURL performs structural validation of a user-supplied endpoint
// URL and rejects obvious SSRF targets given as literal internal IPs. It is the
// fast-feedback layer; the worker's SSRF-safe dialer is the authoritative
// defense, re-checking the resolved IP at connect time to also cover hostnames
// that resolve to internal addresses (DNS rebinding).
func validateWebhookURL(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fmt.Errorf("url is required")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("url is not valid: %w", err)
	}
	switch u.Scheme {
	case "http", "https":
	default:
		return fmt.Errorf("url scheme must be http or https")
	}
	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("url must include a host")
	}
	if ip := net.ParseIP(host); ip != nil && safedial.IsDisallowedIP(ip) {
		return fmt.Errorf("url must not point to an internal address")
	}
	return nil
}

package api

import (
	"fmt"
	"net/url"
	"strings"
)

// validateWebhookURL performs structural validation of a user-supplied
// endpoint URL. The network-level SSRF defenses (rejecting private, loopback
// and link-local addresses, and re-checking the resolved IP at connect time)
// are added in M4; this guards the obvious malformed cases at registration.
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
	if u.Host == "" {
		return fmt.Errorf("url must include a host")
	}
	return nil
}

package main

import (
	"net/url"
	"strings"

	"github.com/rectcircle/fn-connect-private-network/internal/client"
)

// parseAuthorizationURI parses external fncpn://authorize/<fnId>?request=<id>
// deep links, matching apps/macos/FnCPNApp.swift and apps/windows/main.cpp.
func parseAuthorizationURI(raw string) (fnID, requestID string, ok bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.Contains(trimmed, "#") {
		return "", "", false
	}
	u, err := url.Parse(trimmed)
	if err != nil || !strings.EqualFold(u.Scheme, "fncpn") || !strings.EqualFold(u.Host, "authorize") {
		return "", "", false
	}
	rawFNID := strings.Trim(u.Path, "/")
	normalized, err := client.NormalizeFNID(rawFNID)
	if err != nil || normalized == "" {
		return "", "", false
	}
	values := u.Query()["request"]
	if len(values) != 1 {
		return "", "", false
	}
	req := values[0]
	if req == "" || len(req) > 128 {
		return "", "", false
	}
	for _, r := range req {
		if !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return "", "", false
		}
	}
	return normalized, req, true
}

// parseLaunchArgs extracts --background and any fncpn:// authorization URIs.
func parseLaunchArgs(args []string) (background bool, authURIs []string) {
	for _, arg := range args {
		if arg == "--background" {
			background = true
			continue
		}
		if _, _, ok := parseAuthorizationURI(arg); ok {
			authURIs = append(authURIs, arg)
		}
	}
	return background, authURIs
}

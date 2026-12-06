package privileged

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

const fnConnectSocket = "/run/trim-connect.sock"

// NewFNConnectIDReader queries only the fixed metadata endpoint on a local Unix socket.
func NewFNConnectIDReader(socketPath string) func(context.Context) (string, error) {
	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", socketPath)
			},
			DisableKeepAlives: true,
		},
		Timeout:       time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return func(ctx context.Context) (string, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost/trimfn", nil)
		if err != nil {
			return "", err
		}
		resp, err := client.Do(req)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(io.LimitReader(resp.Body, 1025))
		if err != nil || len(data) > 1024 || resp.StatusCode != http.StatusOK {
			return "", errors.New("invalid FN Connect metadata response")
		}
		id := strings.TrimSpace(string(data))
		if id != "" && !validFNOSID(id) {
			return "", errors.New("invalid FN Connect ID")
		}
		return strings.ToLower(id), nil
	}
}

func validFNOSID(id string) bool {
	// FN ID is a single ASCII DNS label. Reject HTML/error responses and URLs.
	if len(id) < 1 || len(id) > 63 || id[0] == '-' || id[len(id)-1] == '-' {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

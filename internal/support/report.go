// Package support creates an allowlisted report, never an archive of raw files.
package support

import (
	"bufio"
	"encoding/json"
	"strings"
)

// Unknown fields and free-form error text are omitted deliberately. Identity,
// endpoint, credential and request/response payload fields are never exported.
var fields = map[string]bool{}

func init() {
	for _, key := range strings.Fields("time level platform event errorType msg state path reason code operation retryable http_status remote_code attempts ipv6_candidates local_public_ipv6 ipv6_forbidden elapsed_ms direct localPublicIPv6 candidateCount attemptCount retryAfter lastError status dns errors active healthy mtu MTU interface privilegedAvailable privilegedActive privilegedDegraded administrator checkedAt candidate_count screened_count available_count backoff_ms tx_bytes rx_bytes rtt_ms baseline_ms failure_count connected mode direction mbps bytes elapsed_ms upload requested_bytes received_bytes warmup_bytes sample_ms ttfb_ms protocol connection_reused duration_ms cache_hit network_identity_kind network_tag current_network_tag entry_observed metered ipv4_available ipv6_available address_family screen_id wss_rtt_ms candidate_ip probe_outcome wss_shortlisted candidate_colo candidate_country candidate_rank source_country reference_colo selected_colo entry_colo entry_ip preferred_ip") {
		fields[key] = true
	}
}

var events = map[string]bool{}

func init() {
	for _, event := range []string{"client network unhealthy", "tunnel health probe failed; retaining current path", "FN Connect discovery completed", "direct path unavailable", "direct connection attempted", "direct connection failed; trying next path", "client connected", "client reconnect requested", "WireGuard handshake waiting", "WireGuard handshake confirmed", "WireGuard handshake still pending", "extension started", "extension stopping", "extension stopped", "network settings applying", "network settings applied", "network settings failed", "platform operation failed", "automatic connection requested", "client configuration loaded"} {
		events[event] = true
	}
}

// Static protocol events only; do not admit arbitrary log messages.
func init() {
	for _, event := range []string{
		"Cloudflare DNS entry resolution failed",
		"Cloudflare DNS entry resolved",
		"Cloudflare WSS quality observed",
		"FN Connect discovery failed; using known relay address",
		"clean up network after relay failure",
		"download first byte",
		"download measurement finished",
		"download request rejected",
		"download response finished",
		"entry selection preference updated",
		"application network ready",
		"entry optimization started",
		"entry optimization finished",
		"entry network cache lookup",
		"entry network cache bypassed",
		"entry network cache write skipped",
		"entry network cache saved",
		"save connected entry failed",
		"cached entry connection failed; screening again",
		"quick entry screening finished",
		"quick entry candidate screened",
		"physical network changed during DNS",
		"quick entry screening found no candidates",
		"Cloudflare entry connected",
		"foreground entry screening finished",
		"connection evaluation started",
		"connection evaluation finished",
		"fnOS authentication recovery queued",
		"read entry history metrics",
		"relay WebSocket connecting",
		"relay WebSocket established",
		"relay WebSocket reconnected",
		"relay WebSocket reconnecting",
		"relay bridge ready",
		"relay bridge stopped",
		"relay connection failed",
		"relay path selected",
		"save entry history metrics",
		"save smart entry record",
		"throughput HTTP response",
		"tunnel health probe failed; retaining current path",
		"tunnel probe delayed; retaining authenticated traffic progress",
		"upload block finished",
		"upload measurement finished",
	} {
		events[event] = true
	}
}
func clean(value any) any {
	switch v := value.(type) {
	case map[string]any:
		out := map[string]any{}
		for key, item := range v {
			if !fields[key] {
				continue
			}
			if key == "msg" {
				if text, ok := item.(string); !ok || !events[text] {
					continue
				}
			}
			if key == "operation" {
				if operation, ok := item.(string); ok && strings.Contains(operation, "://") {
					name, _, hasTarget := strings.Cut(operation, " ")
					if !hasTarget || strings.Contains(name, "://") {
						continue
					}
					item = name
				}
			}
			out[key] = clean(item)
		}
		return out
	case []any:
		out := make([]any, 0, len(v))
		for _, item := range v {
			out = append(out, clean(item))
		}
		return out
	default:
		return value
	}
}

func FilteredLog(text string) []byte {
	var output strings.Builder
	scan := bufio.NewScanner(strings.NewReader(text))
	scan.Buffer(make([]byte, 4096), 256*1024)
	for scan.Scan() {
		var row any
		if json.Unmarshal(scan.Bytes(), &row) == nil {
			data, err := json.Marshal(clean(row))
			if err == nil {
				output.Write(data)
				output.WriteByte('\n')
			}
		}
	}
	return []byte(output.String())
}
func Report(diagnostics []byte, logs map[string]string) ([]byte, error) {
	var report any
	if len(diagnostics) > 0 {
		if err := json.Unmarshal(diagnostics, &report); err != nil {
			return nil, err
		}
	}
	rows := map[string][]any{}
	for name, text := range logs {
		// Filenames are supplied by the fixed system adapter, not arbitrary paths.
		if !strings.HasPrefix(name, "client.log") && !strings.HasPrefix(name, "android.log") && !strings.HasPrefix(name, "privileged.log") {
			continue
		}
		scan := bufio.NewScanner(strings.NewReader(text))
		scan.Buffer(make([]byte, 4096), 256*1024)
		for scan.Scan() {
			var row any
			if json.Unmarshal(scan.Bytes(), &row) == nil {
				rows[name] = append(rows[name], clean(row))
			}
		}
	}
	return json.MarshalIndent(map[string]any{"format": 1, "diagnostics": clean(report), "logs": rows}, "", "  ")
}

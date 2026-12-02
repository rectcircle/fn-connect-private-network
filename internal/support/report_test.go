package support

import (
	"strings"
	"testing"
)

func TestReportDropsIdentitySecretsAndFreeFormErrors(t *testing.T) {
	raw := `{"direct":{"reason":"no_local_ipv6","localPublicIPv6":false,"endpoint":"sensitive-host"},"FNID":"secret-id","status":{"state":"RELAY"},"errors":[{"code":"NETWORK_ERROR","message":"password=secret-value"}]}`
	data, err := Report([]byte(raw), map[string]string{"client.log": `{"msg":"client connected","state":"RELAY","device_id":"secret-device","password":"secret-password"}` + "\n" + `{"msg":"secret-error-text","error":"secret-error"}`, "credentials": "secret-file"})
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, forbidden := range []string{"secret", "sensitive", "endpoint", "password", "device_id"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("export leaked %s: %s", forbidden, text)
		}
	}
	if !strings.Contains(text, "no_local_ipv6") || !strings.Contains(text, "client connected") {
		t.Fatal("lost useful diagnostic events")
	}
}

func TestCloudflareSupportKeepsConnectionEvidenceWithoutSecrets(t *testing.T) {
	data := string(FilteredLog(`{"msg":"relay WebSocket established","relay_url":"secret","token":"secret","elapsed_ms":123}` + "\n" + `{"msg":"Cloudflare WSS quality observed","rtt_ms":450,"tx_bytes":124,"rx_bytes":425,"healthy":true}` + "\n" + `{"msg":"throughput HTTP response","protocol":"HTTP/2.0","requested_bytes":1048576,"connection_reused":true}`))
	for _, want := range []string{"relay WebSocket established", "elapsed_ms", "Cloudflare WSS quality observed", "rtt_ms", "tx_bytes", "rx_bytes", "HTTP/2.0", "requested_bytes", "connection_reused"} {
		if !strings.Contains(data, want) {
			t.Fatal("missing", want, data)
		}
	}
	if strings.Contains(data, "secret") {
		t.Fatal(data)
	}
}

func TestFilteredLogRedactsOperationTarget(t *testing.T) {
	raw := `{"operation":"relay.handshake wss://sensitive.trycloudflare.com/relay/v1/wireguard","candidate_ip":"104.16.1.1","candidate_colo":"SIN"}`
	result := string(FilteredLog(raw))
	if strings.Contains(result, "sensitive") || !strings.Contains(result, "relay.handshake") ||
		!strings.Contains(result, "104.16.1.1") || !strings.Contains(result, "SIN") {
		t.Fatal(result)
	}
}

package wireguard

import (
	"strconv"
	"strings"
)

// TransferCounters returns WireGuard peer counters after authentication, not
// the untrusted UDP/WebSocket ingress byte counts. UAPI may contain private
// keys, so never log the input.
func TransferCounters(uapi string) (received, transmitted uint64) {
	for _, line := range strings.Split(uapi, "\n") {
		key, value, _ := strings.Cut(line, "=")
		if key != "rx_bytes" && key != "tx_bytes" {
			continue
		}
		n, err := strconv.ParseUint(value, 10, 64)
		if err != nil {
			continue
		}
		if key == "rx_bytes" {
			received += n
		} else {
			transmitted += n
		}
	}
	return
}

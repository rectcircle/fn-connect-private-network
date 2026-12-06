package server

import (
	"context"
	"encoding/json"
	"io"
	"os"

	"github.com/rectcircle/fn-connect-private-network/internal/dns"
)

const fnOSGatewaySettings = "/usr/trim/etc/network_gateway_setting.conf"

// fnOSInfo contains only the public identity and management endpoint metadata.
// These reads run as the ordinary application user; no credentials or root IPC.
type fnOSInfo struct {
	FNID             string `json:"fnId,omitempty"`
	DefaultDNSSuffix string `json:"defaultDNSSuffix,omitempty"`
	FNConnectState   string `json:"fnConnectState"`
	ManagementScheme string `json:"managementScheme,omitempty"`
	ManagementPort   uint16 `json:"managementPort,omitempty"`
	ManagementState  string `json:"managementState"`
}

type fnOSInfoReader struct {
	readFNID     func(context.Context) (string, error)
	settingsPath string
}

func newFNOSInfoReader(readFNID func(context.Context) (string, error), settingsPath string) *fnOSInfoReader {
	return &fnOSInfoReader{readFNID: readFNID, settingsPath: settingsPath}
}

func (r *fnOSInfoReader) read(ctx context.Context) fnOSInfo {
	result := fnOSInfo{FNConnectState: "unavailable", ManagementState: "unavailable"}
	if r.readFNID != nil {
		if id, err := r.readFNID(ctx); err == nil {
			if id == "" {
				result.FNConnectState = "not-configured"
			} else {
				result.FNID = id
				result.DefaultDNSSuffix = dns.DefaultSuffix(id)
				result.FNConnectState = "ready"
			}
		}
	}
	file, err := os.Open(r.settingsPath)
	if err != nil {
		return result
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 4097))
	if err != nil || len(data) > 4096 {
		return result
	}
	var settings struct {
		Schema struct {
			HTTP struct {
				Port int `json:"port"`
			} `json:"http"`
			HTTPS struct {
				Port int `json:"port"`
			} `json:"https"`
		} `json:"schema"`
		ForceHTTPS *bool `json:"force_https"`
	}
	if json.Unmarshal(data, &settings) != nil || settings.ForceHTTPS == nil {
		return result
	}
	scheme, port := "http", settings.Schema.HTTP.Port
	if *settings.ForceHTTPS {
		scheme, port = "https", settings.Schema.HTTPS.Port
	}
	if port < 1 || port > 65535 {
		return result
	}
	result.ManagementScheme = scheme
	result.ManagementPort = uint16(port)
	result.ManagementState = "ready"
	return result
}

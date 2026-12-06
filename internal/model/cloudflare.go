package model

import (
	"errors"
	"net/netip"
	"net/url"
	"regexp"
)

var quickTunnelHost = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?\.trycloudflare\.com$`)

func ValidateCloudflareRelayURL(value string) error {
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "wss" || u.User != nil || !quickTunnelHost.MatchString(u.Host) || u.Path != "/relay/v1/wireguard" || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" {
		return errors.New("invalid Cloudflare tunnel URL")
	}
	return nil
}

// WithDefaults preserves an explicitly selected auto mode. Missing fields in
// existing settings adopt the product defaults without changing the switch.
func (s CloudflareSettings) WithDefaults() CloudflareSettings {
	s.TCP = s.TCP.WithDefaults()
	if s.EdgeMode == "" {
		s.EdgeMode = "auto"
		if s.EdgeIP != "" {
			s.EdgeMode = "manual"
		}
	}
	if s.Protocol == "" {
		s.Protocol = "http2"
	}
	if s.IPVersion == "" {
		s.IPVersion = "4"
	}
	return s
}
func (s CloudflareSettings) Validate() error {
	s = s.WithDefaults()
	if s.EdgeMode != "auto" && s.EdgeMode != "manual" {
		return errors.New("invalid connector edge mode")
	}
	if err := s.TCP.Validate(); err != nil {
		return err
	}
	if s.EdgeIP != "" {
		a, err := netip.ParseAddr(s.EdgeIP)
		if err != nil || a.Zone() != "" || !a.IsGlobalUnicast() || a.IsUnspecified() || a.IsMulticast() || a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() || a.Is4In6() {
			return errors.New("invalid Cloudflare edge IP: use a public IPv4 or IPv6 address without a port")
		}
		if (s.IPVersion == "4" && !a.Is4()) || (s.IPVersion == "6" && !a.Is6()) {
			return errors.New("Cloudflare edge IP does not match the selected IP version")
		}
	}
	if s.Protocol != "auto" && s.Protocol != "quic" && s.Protocol != "http2" {
		return errors.New("invalid Cloudflare tunnel protocol")
	}
	if s.IPVersion != "auto" && s.IPVersion != "4" && s.IPVersion != "6" {
		return errors.New("invalid Cloudflare tunnel IP version")
	}
	return nil
}

// TCP settings are NAS-wide initialization baselines, not fixed runtime caps.
type CloudflareTCPSettings struct {
	Customized   bool   `json:"customized,omitempty"`
	Algorithm    string `json:"algorithm"`
	Source       string `json:"source"`
	WindowBytes  uint64 `json:"windowBytes"`
	PacingBPS    uint64 `json:"pacingBps"`
	CalibratedAt string `json:"calibratedAt,omitempty"`
}

func (s CloudflareTCPSettings) WithDefaults() CloudflareTCPSettings {
	if s.Source == "manual" {
		s.Customized = true
	}
	if s.Algorithm == "" {
		s.Algorithm = "system"
	}
	if s.Source == "" {
		s.Source = "default"
	}
	if s.WindowBytes == 0 && (s.Source == "default" || s.Source == "") {
		s.WindowBytes = 4 << 20
	}
	if s.PacingBPS == 0 && (s.Source == "default" || s.Source == "") {
		s.PacingBPS = 5000000
	}
	return s
}
func (s CloudflareTCPSettings) Validate() error {
	s = s.WithDefaults()
	if s.Algorithm != "system" && s.Algorithm != "fncpn" {
		return errors.New("unknown TCP algorithm")
	}
	if s.Source != "default" && s.Source != "manual" && s.Source != "calibrated" {
		return errors.New("invalid TCP baseline source")
	}
	if s.WindowBytes < 64<<10 || s.WindowBytes > 32<<20 {
		return errors.New("window baseline must be 64 KiB to 32 MiB")
	}
	if s.PacingBPS < 125000 || s.PacingBPS > 125000000 {
		return errors.New("pacing baseline must be 1 to 1000 Mbps")
	}
	return nil
}

type CloudflareTCPStatus struct {
	SampledConnections int    `json:"sampledConnections"`
	MaxTargetWindow    uint32 `json:"maxTargetWindow,omitempty"`
	MaxTargetPacing    uint32 `json:"maxTargetPacing,omitempty"`
	Algorithm          string `json:"algorithm"`
	State              string `json:"state"`
	WindowBytes        uint64 `json:"windowBytes"`
	PacingBPS          uint64 `json:"pacingBps"`
	Error              string `json:"error,omitempty"`
}
type CloudflareEntry struct {
	IPVersion string `json:"ipVersion"`
	IP        string `json:"ip,omitempty"`
	Source    string `json:"source,omitempty"`
	TestedAt  string `json:"testedAt,omitempty"`
}

func (s CloudflareEntry) WithDefaults() CloudflareEntry {
	if s.IPVersion == "" {
		s.IPVersion = "4"
	}
	return s
}
func (s CloudflareEntry) Validate() error {
	s = s.WithDefaults()
	if s.IPVersion != "4" && s.IPVersion != "6" && s.IPVersion != "auto" {
		return errors.New("invalid entry IP version")
	}
	if s.IP != "" {
		return (CloudflareSettings{EdgeIP: s.IP, IPVersion: s.IPVersion}).Validate()
	}
	return nil
}

// Policy IPC contains only live local relay ports. The privileged side resolves
// them against authenticated WireGuard peers before touching host TCP routes.
type CloudflarePolicy struct {
	Pressure   bool                  `json:"pressure,omitempty"`
	Reset      bool                  `json:"reset,omitempty"`
	TCP        CloudflareTCPSettings `json:"tcp"`
	RelayPorts []uint16              `json:"relayPorts"`
}

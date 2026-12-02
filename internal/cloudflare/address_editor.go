package cloudflare

import (
	"fmt"
	"net/netip"
	"strings"
)

type AddressDraft struct {
	Family string `json:"family"`
	Prefix string `json:"prefix"`
	Suffix string `json:"suffix"`
	IP     string `json:"ip"`
}
type AddressEditor struct {
	AddressDraft
	Pending     bool     `json:"pending"`
	Placeholder string   `json:"placeholder,omitempty"`
	Prefixes    []string `json:"prefixes"`
	Separator   string   `json:"separator"`
	Fixed       string   `json:"fixed"`
	Error       string   `json:"error,omitempty"`
}

func EditAddress(d AddressDraft) AddressEditor {
	if d.IP == "" {
		if a, e := netip.ParseAddr(strings.TrimSpace(d.Suffix)); e == nil && IsClientEdgeIP(a.String()) {
			d.IP = a.String()
			d.Suffix = ""
		}
	}
	out := AddressEditor{AddressDraft: d}
	if d.Family != "6" {
		out.Family = "4"
	}
	ranges := clientIPv4Ranges
	if out.Family == "6" {
		ranges = clientIPv6Ranges
	}
	for _, p := range ranges {
		out.Prefixes = append(out.Prefixes, p.String())
	}
	raw := strings.TrimSpace(d.IP)
	if raw != "" {
		a, e := netip.ParseAddr(raw)
		if e != nil || a.Is4In6() {
			out.Error = "请输入有效的 IPv4 或 IPv6 地址"
			return out
		}
		if !IsClientEdgeIP(a.String()) {
			out.Error = "入口 IP 不属于 Cloudflare 官方网段"
			return out
		}
		out.Family = "6"
		if a.Is4() {
			out.Family = "4"
		}
		if out.Family != d.Family {
			d.Family = out.Family
			out.Prefixes = nil
			rs := clientIPv6Ranges
			if a.Is4() {
				rs = clientIPv4Ranges
			}
			for _, p := range rs {
				out.Prefixes = append(out.Prefixes, p.String())
			}
		}
		for _, p := range append(append([]netip.Prefix{}, clientIPv4Ranges...), clientIPv6Ranges...) {
			if p.Contains(a) {
				out.Prefix = p.String()
				break
			}
		}
		out.IP = a.String()
	}
	if out.Prefix == "" {
		out.Prefix = out.Prefixes[0]
	}
	p, e := netip.ParsePrefix(out.Prefix)
	if e != nil || !containsPrefix(out.Prefixes, p.String()) {
		out.Error = "请选择对应 IP 版本的 Cloudflare 官方网段"
		return out
	}
	// Display only whole fixed octets/hextets; CIDR validation enforces partial bits.
	groups := strings.Split(p.Addr().String(), ".")
	fixed := p.Bits() / 8
	if out.Family == "6" {
		b := p.Addr().As16()
		groups = nil
		for i := 0; i < 16; i += 2 {
			groups = append(groups, fmt.Sprintf("%x", uint16(b[i])<<8|uint16(b[i+1])))
		}
		fixed = p.Bits() / 16
	}
	sep := "."
	if out.Family == "6" {
		sep = ":"
	}
	out.Fixed = strings.Join(groups[:fixed], sep)
	out.Separator = sep
	if out.IP != "" {
		a := netip.MustParseAddr(out.IP)
		if out.Family == "6" {
			b := a.As16()
			groups = nil
			for i := 0; i < 16; i += 2 {
				groups = append(groups, fmt.Sprintf("%x", uint16(b[i])<<8|uint16(b[i+1])))
			}
		} else {
			groups = strings.Split(a.String(), ".")
		}
		out.Suffix = strings.Join(groups[fixed:], sep)
		return out
	}
	if strings.TrimSpace(d.Suffix) == "" {
		out.Suffix = ""
		return out
	}
	out.Suffix = strings.TrimSpace(d.Suffix)
	tail := out.Suffix
	if out.Family == "6" && strings.HasPrefix(tail, ":") {
		tail = strings.TrimPrefix(tail, ":")
	}
	joined := out.Fixed + sep + tail
	a, e := netip.ParseAddr(joined)
	if e != nil || !p.Contains(a) || !IsClientEdgeIP(a.String()) {
		out.Error = "地址格式无效或超出所选网段范围"
		return out
	}
	out.IP = a.String()
	return out
}
func containsPrefix(values []string, key string) bool {
	for _, v := range values {
		if v == key {
			return true
		}
	}
	return false
}

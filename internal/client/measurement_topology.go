package client

// Runtime presentation only; never persisted or used as a connection policy.
type MeasurementNode struct {
	Kind  string `json:"kind"`
	Label string `json:"label"`
}
type MeasurementTopology struct {
	Nodes []MeasurementNode `json:"nodes"`
	Title string            `json:"title"`
	Flow  string            `json:"flow"`
}

func SpeedTestTopology(s SpeedTestStatus) MeasurementTopology {
	t := MeasurementTopology{Nodes: []MeasurementNode{{Kind: "device", Label: "当前设备"}}}
	switch s.Link {
	case "cloudflare", "cloudflare-http":
		t.Title = "Cloudflare 隧道"
		t.Nodes = append(t.Nodes, MeasurementNode{Kind: "cloudflare", Label: "Cloudflare 隧道"})
	case "fn-connect":
		t.Title = "FN Connect 中转"
		t.Nodes = append(t.Nodes, MeasurementNode{Kind: "relay", Label: "FN Connect 中转"})
	case "ipv6":
		t.Title = "IPv6 直连"
	}
	t.Nodes = append(t.Nodes, MeasurementNode{Kind: "nas", Label: "NAS"})
	if s.Active {
		switch s.Stage {
		case "latency":
			t.Flow = "bidirectional"
		case "download":
			t.Flow = "download"
		case "upload", "upload-warmup":
			t.Flow = "upload"
		}
	}
	return t
}

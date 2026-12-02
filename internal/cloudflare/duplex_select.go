package cloudflare

import (
	"errors"
	"slices"
)

// Both directions require a complete sample. Exact ties prefer the current entry.
func SelectDuplexSingle(downloads, uploads []Sample, current string) (string, error) {
	return selectDuplex(downloads, uploads, current, 1)
}

func selectDuplex(downloads, uploads []Sample, current string, minimum int) (string, error) {
	down, up := map[string][]Sample{}, map[string][]Sample{}
	for _, s := range downloads {
		down[s.IP] = append(down[s.IP], s)
	}
	for _, s := range uploads {
		up[s.IP] = append(up[s.IP], s)
	}
	type rates struct{ d, u float64 }
	valid := map[string]rates{}

	for ip, rows := range down {
		_, d, de := selectSamples(rows, "", minimum)
		_, u, ue := selectSamples(up[ip], "", minimum)
		if de != nil || ue != nil {
			continue
		}
		valid[ip] = rates{d, u}
	}
	if len(valid) == 0 {
		return "", errors.New("没有入口完成下载和上传，未修改配置。请查看各项失败原因。")
	}
	keys := []string{}
	for ip := range valid {
		keys = append(keys, ip)
	}
	slices.Sort(keys)
	best := ""
	bestScore := 0.0
	scores := map[string]float64{}
	for _, ip := range keys {
		r := valid[ip]
		score := DuplexScore(r.d, r.u)
		scores[ip] = score
		if score > bestScore {
			best = ip
			bestScore = score
		}
	}
	if score := scores[current]; score > 0 && score == bestScore {
		return current, nil
	}
	return best, nil
}

// DuplexScore uses raw Mbps for the shared 80/20 download-first preference.
func DuplexScore(download, upload float64) float64 { return download*0.8 + upload*0.2 }

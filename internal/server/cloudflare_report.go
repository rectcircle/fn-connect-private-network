package server

import (
	"encoding/json"
	"github.com/rectcircle/fn-connect-private-network/internal/model"
	"os"
	"path/filepath"
)

func (s *Service) loadCloudflareReport() {
	data, err := os.ReadFile(filepath.Join(s.store.dir, "cloudflare-last-test.json"))
	if err != nil || len(data) > 256<<10 {
		return
	}
	var document struct {
		Version int                    `json:"version"`
		Report  CloudflareOptimization `json:"report"`
	}
	if model.DecodeStrict(data, &document) == nil && document.Version == 1 {
		s.cfLastTest.Store(&document.Report)
	}
}
func (s *Service) saveCloudflareReport(report CloudflareOptimization) {
	s.cfLastTest.Store(&report)
	s.adminChanges.Notify()
	document := struct {
		Version int                    `json:"version"`
		Report  CloudflareOptimization `json:"report"`
	}{1, report}
	data, err := json.Marshal(document)
	if err == nil {
		_, err = writeRawAtomicWith(filepath.Join(s.store.dir, "cloudflare-last-test.json"), data, os.Rename, syncDirectory)
	}
	if err != nil {
		s.logger.Warn("save Cloudflare test result", "error", err)
	}
}

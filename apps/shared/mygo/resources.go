package main

import (
	"embed"
	"encoding/json"
	"strings"
)

//go:embed resources/en.json resources/Status-*.png
var embeddedResources embed.FS

// loadEmbeddedCatalog returns the English localization catalog synced from
// localization/messages.json by scripts/sync-localizations.py.
func loadEmbeddedCatalog() (map[string]string, error) {
	raw, err := embeddedResources.ReadFile("resources/en.json")
	if err != nil {
		return nil, err
	}
	var catalog map[string]string
	if err := json.Unmarshal(raw, &catalog); err != nil {
		return nil, err
	}
	return catalog, nil
}

// loadEmbeddedTrayIcons returns the embedded Retina/1x tray template icons
// synced from assets/branding/Status-*.png.
func loadEmbeddedTrayIcons() map[string][]byte {
	variants := []string{
		trayVariantConnected,
		trayVariantWorking,
		trayVariantAttention,
		trayVariantOffline,
	}
	icons := make(map[string][]byte, len(variants))
	for _, variant := range variants {
		for _, name := range []string{
			"resources/Status-" + variant + "@2x.png",
			"resources/Status-" + variant + ".png",
		} {
			if data, err := embeddedResources.ReadFile(name); err == nil && len(data) > 0 {
				icons[variant] = data
				break
			}
		}
	}
	return icons
}

// normalizeLocale maps BCP-47 / POSIX locale tags (e.g. "en-US", "en_US.UTF-8",
// "zh-Hans-CN") to "en" or "zh-Hans".
func normalizeLocale(tag string) string {
	clean := strings.ToLower(strings.TrimSpace(tag))
	if clean == "" {
		return "zh-Hans"
	}
	if strings.HasPrefix(clean, "en") {
		return "en"
	}
	return "zh-Hans"
}

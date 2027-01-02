package main

import (
	"embed"
	"encoding/json"
	"strings"
)

//go:embed resources/en.json resources/Status-*.png resources/icon.png
var embeddedResources embed.FS

// loadEmbeddedAppIcon returns the embedded FnCPN app icon PNG bytes.
func loadEmbeddedAppIcon() []byte {
	data, err := embeddedResources.ReadFile("resources/icon.png")
	if err != nil {
		return nil
	}
	return data
}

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

// matchSupportedLocale maps a BCP-47 or POSIX locale tag to one of the app's
// supported locales ("en" or "zh-Hans"). Unknown or generic tags (e.g. "", "C",
// "POSIX", "ja-JP") return ("", false) so callers can continue inspecting
// fallback candidates in the preferred language list.
func matchSupportedLocale(tag string) (string, bool) {
	clean := strings.ToLower(strings.TrimSpace(tag))
	if clean == "" || clean == "c" || clean == "posix" || strings.HasPrefix(clean, "c.") || strings.HasPrefix(clean, "posix.") {
		return "", false
	}
	if clean == "en" || strings.HasPrefix(clean, "en-") || strings.HasPrefix(clean, "en_") {
		return "en", true
	}
	if clean == "zh" || strings.HasPrefix(clean, "zh-") || strings.HasPrefix(clean, "zh_") {
		return "zh-Hans", true
	}
	return "", false
}

// normalizeLocale maps BCP-47 / POSIX locale tags (e.g. "en-US", "en_US.UTF-8",
// "zh-Hans-CN") to "en" or "zh-Hans".
func normalizeLocale(tag string) string {
	if lang, ok := matchSupportedLocale(tag); ok {
		return lang
	}
	return "zh-Hans"
}

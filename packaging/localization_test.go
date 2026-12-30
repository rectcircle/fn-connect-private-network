//go:build !windows

package packaging

import (
	"os/exec"
	"testing"
)

func TestLocalizationResourcesAreCurrent(t *testing.T) {
	command := exec.Command("python3", "../scripts/sync-localizations.py", "--check")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("localization resources: %v\n%s", err, output)
	}
}

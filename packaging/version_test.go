//go:build !windows

package packaging

import (
	"os/exec"
	"testing"
)

func TestVersionTemplatesAreCurrent(t *testing.T) {
	if output, err := exec.Command("python3", "../scripts/sync-version.py", "--check").CombinedOutput(); err != nil {
		t.Fatalf("version templates: %v\n%s", err, output)
	}
}

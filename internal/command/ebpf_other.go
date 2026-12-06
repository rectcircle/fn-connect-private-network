//go:build !linux || android || harmonyos

package command

import "errors"

func runServerEBPF([]string) error {
	return errors.New("optional server eBPF requires Linux")
}

package cftcp

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
)

//go:generate ../../scripts/build-cloudflare-tcp.sh
//go:embed bpf/algorithm_bpfel.o
var object []byte

//go:embed bpf/algorithm.bpf.c
var source []byte

//go:embed bpf/manifest.json
var manifest []byte

func VerifyObject() error {
	var expected struct {
		SourceSHA256 string `json:"sourceSHA256"`
		ObjectSHA256 string `json:"objectSHA256"`
	}
	if err := json.Unmarshal(manifest, &expected); err != nil {
		return err
	}
	src, obj := sha256.Sum256(source), sha256.Sum256(object)
	if hex.EncodeToString(src[:]) != expected.SourceSHA256 || hex.EncodeToString(obj[:]) != expected.ObjectSHA256 {
		return errors.New("embedded Cloudflare TCP object does not match its source manifest; regenerate it")
	}
	return nil
}

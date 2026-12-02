package cftcp

import "testing"

func TestEmbeddedObjectMatchesSources(t *testing.T) {
	if err := VerifyObject(); err != nil {
		t.Fatal(err)
	}
}

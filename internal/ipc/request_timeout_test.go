package ipc

import (
	"context"
	"testing"
	"time"
)

type timeoutPolicyHandler struct{}

func (timeoutPolicyHandler) Handle(context.Context, Request) Response { return Response{} }
func (timeoutPolicyHandler) RequestTimeout(r Request) time.Duration {
	if r.Method == "long" {
		return 6*time.Minute + 10*time.Second
	}
	return 0
}
func TestRequestTimeoutPolicyKeepsExplicitLimitsAndDefaults(t *testing.T) {
	h := timeoutPolicyHandler{}
	if got := requestHandlerTimeout(0, h, Request{Method: "long"}); got <= 6*time.Minute {
		t.Fatal(got)
	}
	if got := requestHandlerTimeout(time.Second, h, Request{Method: "long"}); got != time.Second {
		t.Fatal("explicit limit overridden", got)
	}
	if got := requestHandlerTimeout(0, h, Request{Method: "status"}); got != defaultHandlerTimeout {
		t.Fatal("ordinary request changed", got)
	}
}

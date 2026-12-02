package ipc

import "time"

// A handler may extend a known long-running operation. Explicit server limits
// still win; callers cannot supply arbitrary timeout values in their payload.
func requestHandlerTimeout(configured time.Duration, handler Handler, request Request) time.Duration {
	if configured > 0 {
		return configured
	}
	if policy, ok := handler.(interface{ RequestTimeout(Request) time.Duration }); ok {
		if timeout := policy.RequestTimeout(request); timeout > 0 {
			return timeout
		}
	}
	return defaultHandlerTimeout
}

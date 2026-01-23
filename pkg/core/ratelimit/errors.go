package ratelimit

import "errors"

var (
	// ErrRateLimitExceeded возвращается когда превышен rate limit.
	ErrRateLimitExceeded = errors.New("rate limit exceeded")
)

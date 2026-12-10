package providers

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"syscall"
)

type ErrorClass string

const (
	ErrorClassRetryable ErrorClass = "retryable"
	ErrorClassRateLimit ErrorClass = "rate_limit"
	ErrorClassAuth      ErrorClass = "auth"
	ErrorClassModel     ErrorClass = "model"
	ErrorClassContext   ErrorClass = "context_length"
	ErrorClassServer    ErrorClass = "server"
	ErrorClassTimeout   ErrorClass = "timeout"
	ErrorClassNetwork   ErrorClass = "network"
	ErrorClassCanceled  ErrorClass = "canceled"
	ErrorClassPermanent ErrorClass = "permanent"
	ErrorClassUnknown   ErrorClass = "unknown"
)

type ErrorRule struct {
	StatusCodes []int
	Substrings  []string
	Class       ErrorClass
	Retryable   bool
}

var defaultErrorRules = []ErrorRule{
	{
		// 408: the upstream gave up waiting for the request; another attempt (or channel) may succeed.
		StatusCodes: []int{408},
		Class:       ErrorClassTimeout,
		Retryable:   true,
	},
	{
		StatusCodes: []int{429},
		Class:       ErrorClassRateLimit,
		Retryable:   true,
	},
	{
		StatusCodes: []int{401, 403},
		Class:       ErrorClassAuth,
		Retryable:   false,
	},
	{
		StatusCodes: []int{404},
		Substrings:  []string{"model", "not found"},
		Class:       ErrorClassModel,
		Retryable:   false,
	},
	{
		StatusCodes: []int{400},
		Substrings:  []string{"context", "token", "length", "too many"},
		Class:       ErrorClassContext,
		Retryable:   false,
	},
	{
		StatusCodes: []int{400},
		Class:       ErrorClassPermanent,
		Retryable:   false,
	},
	{
		StatusCodes: []int{500, 502, 503, 504},
		Class:       ErrorClassServer,
		Retryable:   true,
	},
}

type ErrorClassifier struct {
	rules []ErrorRule
}

func NewErrorClassifier() *ErrorClassifier {
	return &ErrorClassifier{rules: defaultErrorRules}
}

// Classify maps an upstream HTTP status (0 when the request never got a response) and error
// message to an error class and whether the failure is worth retrying on another candidate.
// Status 0 is a transport failure: DNS, dial, TLS, reset or timeout messages are retryable.
func (ec *ErrorClassifier) Classify(statusCode int, message string) (ErrorClass, bool) {
	lowerMsg := strings.ToLower(message)
	if statusCode == 0 {
		return classifyTransportMessage(lowerMsg)
	}

	for _, rule := range ec.rules {
		statusMatch := false
		for _, code := range rule.StatusCodes {
			if statusCode == code {
				statusMatch = true
				break
			}
		}
		if !statusMatch {
			continue
		}

		if len(rule.Substrings) > 0 {
			substringMatch := false
			for _, sub := range rule.Substrings {
				if strings.Contains(lowerMsg, sub) {
					substringMatch = true
					break
				}
			}
			if !substringMatch {
				continue
			}
		}

		return rule.Class, rule.Retryable
	}

	if statusCode >= 500 {
		return ErrorClassServer, true
	}

	return ErrorClassUnknown, false
}

// ClassifyError classifies a Go error returned by an executor. It honors the explicit
// ProviderError.Retryable flag (set by the adapters for network failures and retryable statuses),
// recognizes transport errors by type before falling back to message matching, and never treats a
// caller cancellation as retryable.
func (ec *ErrorClassifier) ClassifyError(err error) (ErrorClass, bool) {
	if err == nil {
		return ErrorClassUnknown, false
	}
	if errors.Is(err, context.Canceled) {
		return ErrorClassCanceled, false
	}
	var pe *ProviderError
	if errors.As(err, &pe) {
		class, retryable := ec.Classify(pe.StatusCode, pe.Message)
		if pe.StatusCode == 0 && pe.Type == "network_error" && class == ErrorClassUnknown {
			class = ErrorClassNetwork
		}
		if class == ErrorClassCanceled {
			return class, false
		}
		return class, retryable || pe.Retryable
	}
	if class, ok := transportErrorClass(err); ok {
		return class, true
	}
	return ec.Classify(0, err.Error())
}

// IsTransportError reports whether err is a network-level failure (DNS, dial, reset, timeout, EOF).
func IsTransportError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	if _, ok := transportErrorClass(err); ok {
		return true
	}
	class, _ := classifyTransportMessage(strings.ToLower(err.Error()))
	return class == ErrorClassNetwork || class == ErrorClassTimeout
}

func transportErrorClass(err error) (ErrorClass, bool) {
	if errors.Is(err, context.DeadlineExceeded) {
		return ErrorClassTimeout, true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return ErrorClassTimeout, true
	}
	var dnsErr *net.DNSError
	var opErr *net.OpError
	if errors.As(err, &dnsErr) || errors.As(err, &opErr) {
		return ErrorClassNetwork, true
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, syscall.ECONNABORTED) || errors.Is(err, syscall.EPIPE) {
		return ErrorClassNetwork, true
	}
	return ErrorClassUnknown, false
}

var transportTimeoutMarkers = []string{
	"timeout", "deadline exceeded", "timed out",
}

var transportNetworkMarkers = []string{
	"no such host", "connection refused", "connection reset", "broken pipe",
	"network is unreachable", "host is unreachable", "server misbehaving",
	"unexpected eof", "eof", "tls handshake", "dial tcp", "dial udp",
	"server closed idle connection", "transport connection broken", "http2: ",
	"stream error", "connection aborted", "use of closed network connection",
}

// classifyTransportMessage classifies a failure that has no HTTP status by its (lower-case) message.
func classifyTransportMessage(lowerMsg string) (ErrorClass, bool) {
	if strings.Contains(lowerMsg, "context canceled") {
		return ErrorClassCanceled, false
	}
	for _, marker := range transportTimeoutMarkers {
		if strings.Contains(lowerMsg, marker) {
			return ErrorClassTimeout, true
		}
	}
	for _, marker := range transportNetworkMarkers {
		if strings.Contains(lowerMsg, marker) {
			return ErrorClassNetwork, true
		}
	}
	return ErrorClassUnknown, false
}

// channelLevelMarkers identify 4xx bodies that describe the channel/account rather than the request
// (billing, quota, disabled account), so another channel can still serve the same request.
var channelLevelMarkers = []string{
	"insufficient_quota", "insufficient quota", "quota exceeded", "exceeded your current quota",
	"credit balance", "billing", "payment required", "account is not active",
	"account has been disabled", "account_deactivated", "organization has been disabled",
	"api key not valid", "invalid api key", "invalid_api_key", "permission_denied",
}

// requestLevelMarkers identify 4xx bodies caused by the request itself; another channel would
// reject it the same way, so failing over only wastes time (and money).
var requestLevelMarkers = []string{
	"context_length", "context length", "maximum context", "too many tokens", "prompt is too long",
	"invalid_request_error", "invalid request", "malformed", "could not parse",
	"unsupported parameter", "unknown parameter", "invalid parameter", "validation",
}

// IsChannelLevelClientError reports whether a 4xx belongs to the channel (credentials, permissions,
// model availability, billing) rather than to the client's request body. Agent resilience mode
// fails over on these when more than one candidate is available.
func IsChannelLevelClientError(statusCode int, message string) bool {
	lowerMsg := strings.ToLower(message)
	switch statusCode {
	case http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden, http.StatusNotFound:
		return true
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		for _, marker := range channelLevelMarkers {
			if strings.Contains(lowerMsg, marker) {
				return true
			}
		}
		return false
	}
	return false
}

// IsRequestLevelClientError reports whether a 4xx is caused by the request body itself (format,
// parameters, context length). Such errors are never failed over, even in resilience mode.
func IsRequestLevelClientError(statusCode int, message string) bool {
	if statusCode < 400 || statusCode >= 500 || statusCode == http.StatusRequestTimeout || statusCode == http.StatusTooManyRequests {
		return false
	}
	if IsChannelLevelClientError(statusCode, message) {
		return false
	}
	switch statusCode {
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity, http.StatusUnsupportedMediaType:
		return true
	}
	lowerMsg := strings.ToLower(message)
	for _, marker := range requestLevelMarkers {
		if strings.Contains(lowerMsg, marker) {
			return true
		}
	}
	return false
}

func (ec *ErrorClassifier) AddRule(rule ErrorRule) {
	ec.rules = append(ec.rules, rule)
}

func ClassifyHTTPError(statusCode int, message string) (ErrorClass, bool) {
	return NewErrorClassifier().Classify(statusCode, message)
}

func IsRetryableHTTPError(statusCode int, message string) bool {
	_, retryable := ClassifyHTTPError(statusCode, message)
	return retryable
}

func ShouldRotateKey(statusCode int) bool {
	return statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden || statusCode == http.StatusTooManyRequests
}

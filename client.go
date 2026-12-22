package msg91

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"go.laravel.com/httpclient"
)

// Kind is the kind of failure an [Error] reports.
type Kind string

// The kinds of failure.
const (
	// KindAuthentication is a missing or invalid auth key.
	KindAuthentication Kind = "authentication"
	// KindIPNotWhitelisted is a request from an IP address the account's
	// API security settings don't allow.
	KindIPNotWhitelisted Kind = "ip_not_whitelisted"
	// KindInvalidRequest is a request MSG91 refuses, such as an unknown
	// template, a missing variable, or an invalid number, or one the
	// package refuses before calling MSG91.
	KindInvalidRequest Kind = "invalid_request"
	// KindInsufficientBalance is an account without enough credits.
	KindInsufficientBalance Kind = "insufficient_balance"
	// KindRateLimit is a throttled request, or an OTP retried too often.
	KindRateLimit Kind = "rate_limit"
	// KindServiceUnavailable is a temporary failure on MSG91's side.
	KindServiceUnavailable Kind = "service_unavailable"
	// KindConnection is a request that got no response.
	KindConnection Kind = "connection"
	// KindOther is any other failure.
	KindOther Kind = "other"
)

// Error is a failed request to MSG91. MSG91 reports most failures with
// HTTP 200 and "type": "error", so the package reads the body, not only the
// status.
//
//	if err, ok := errors.AsType[*msg91.Error](err); ok && err.Kind == msg91.KindInsufficientBalance {
//		// Top up the account.
//	}
type Error struct {
	// Op is what the package was doing, such as "send OTP".
	Op string
	// Kind is the kind of failure.
	Kind Kind
	// Status is the HTTP status, or 0 when no response arrived.
	Status int
	// Code is MSG91's code, such as "201" for an invalid auth key, or "".
	Code string
	// Message is MSG91's message, or a description of the failure.
	Message string
	// Raw is MSG91's decoded response, or nil.
	Raw map[string]any
	// Err is the underlying error, or nil.
	Err error
}

// Error returns a description of the failure.
func (e *Error) Error() string {
	msg := "msg91: failed to " + e.Op
	if e.Status != 0 {
		msg += fmt.Sprintf(" (HTTP %d)", e.Status)
	}
	if e.Message != "" {
		msg += ": " + e.Message
	}

	return msg
}

// Unwrap returns the underlying error.
func (e *Error) Unwrap() error { return e.Err }

// Permanent reports whether sending again can't succeed, which stops a queued
// notification's retries: everything but rate limits, MSG91's temporary
// failures, and failed connections.
func (e *Error) Permanent() bool {
	switch e.Kind {
	case KindRateLimit, KindServiceUnavailable, KindConnection:
		return false
	}

	return true
}

// Is reports whether target is one of the Err* kinds, so errors.Is works.
func (e *Error) Is(target error) bool {
	k, ok := target.(kindError)

	return ok && Kind(k) == e.Kind
}

type kindError Kind

func (k kindError) Error() string { return "msg91: " + string(k) }

// Sentinels for errors.Is.
var (
	ErrAuthentication      error = kindError(KindAuthentication)
	ErrIPNotWhitelisted    error = kindError(KindIPNotWhitelisted)
	ErrInvalidRequest      error = kindError(KindInvalidRequest)
	ErrInsufficientBalance error = kindError(KindInsufficientBalance)
	ErrRateLimit           error = kindError(KindRateLimit)
	ErrServiceUnavailable  error = kindError(KindServiceUnavailable)
	ErrConnection          error = kindError(KindConnection)
)

func invalid(op, format string, args ...any) *Error {
	return &Error{Op: op, Kind: KindInvalidRequest, Message: fmt.Sprintf(format, args...)}
}

// kindOf maps MSG91's code, message, and HTTP status to a kind.
func kindOf(code, message string, status int) Kind {
	lower := strings.ToLower(message)
	switch {
	case code == "201", code == "401", strings.Contains(lower, "authkey"), strings.Contains(lower, "auth key"),
		status == 401:
		return KindAuthentication
	case code == "418", strings.Contains(lower, "whitelist"):
		return KindIPNotWhitelisted
	case strings.Contains(lower, "balance"), strings.Contains(lower, "credit"):
		return KindInsufficientBalance
	case status == 429, strings.Contains(lower, "maxed out"), strings.Contains(lower, "too many"):
		return KindRateLimit
	case status >= 500:
		return KindServiceUnavailable
	case status == 403:
		return KindAuthentication
	case status >= 400, code != "", message != "":
		return KindInvalidRequest
	}

	return KindOther
}

// call is one request to MSG91.
type call struct {
	op     string
	method string
	path   string
	query  url.Values
	json   any
}

// do sends c and returns MSG91's decoded response, or an *Error for a failed
// one: a non-2xx status, "type": "error", "hasError": true, or
// "status": "fail".
func (m *Msg91) do(ctx context.Context, c call) (map[string]any, error) {
	if m.cfg.AuthKey == "" {
		return nil, &Error{Op: c.op, Kind: KindAuthentication, Message: "no auth key is configured: set MSG91_AUTH_KEY"}
	}

	client := httpclient.Timeout(m.cfg.Timeout).
		AcceptJSON().
		UserAgent("crenspire-laravel-go-msg91/" + Version).
		Headers(map[string]string{"authkey": m.cfg.AuthKey})
	if m.cfg.RetryTimes > 1 {
		waits := make([]time.Duration, m.cfg.RetryTimes-1)
		for i := range waits {
			waits[i] = time.Duration(1<<i) * 500 * time.Millisecond
		}
		// Only a rate limit certainly wasn't processed: anything else may
		// have sent the message.
		client = client.Retry(m.cfg.RetryTimes, waits...).RetryWhen(func(err error, _ int) bool {
			var status *httpclient.StatusError

			return errors.As(err, &status) && status.Response != nil && status.Response.Status == 429
		})
	}
	if c.json != nil {
		client = client.JSON(c.json)
	}
	if len(c.query) > 0 {
		client = client.Query(c.query)
	}

	target := m.cfg.BaseURI + c.path
	var (
		res *httpclient.Response
		err error
	)
	if c.method == "GET" {
		res, err = client.Get(ctx, target)
	} else {
		res, err = client.Post(ctx, target)
	}
	if err != nil {
		var status *httpclient.StatusError
		if errors.As(err, &status) && status.Response != nil {
			res = status.Response
		} else {
			return nil, &Error{Op: c.op, Kind: KindConnection, Message: err.Error(), Err: err}
		}
	}

	data := decode(res.Body)
	if failed(res.Status, data) {
		code := text(data["code"])
		message := responseMessage(data)
		if message == "" {
			message = truncate(res.Text(), 200)
		}

		return data, &Error{Op: c.op, Kind: kindOf(code, message, res.Status), Status: res.Status, Code: code, Message: message, Raw: data}
	}

	return data, nil
}

// failed reports whether a response is a failure.
func failed(status int, data map[string]any) bool {
	if status < 200 || status > 299 {
		return true
	}
	if strings.EqualFold(text(data["type"]), "error") || strings.EqualFold(text(data["status"]), "fail") {
		return true
	}
	hasError, _ := data["hasError"].(bool)

	return hasError
}

// responseMessage returns the error message of a response.
func responseMessage(data map[string]any) string {
	if msg := text(data["message"]); msg != "" {
		return msg
	}
	switch errs := data["errors"].(type) {
	case string:
		return errs
	case []any:
		parts := make([]string, 0, len(errs))
		for _, e := range errs {
			parts = append(parts, fmt.Sprint(e))
		}

		return strings.Join(parts, "; ")
	case map[string]any:
		parts := make([]string, 0, len(errs))
		for field, e := range errs {
			parts = append(parts, fmt.Sprintf("%s: %v", field, e))
		}

		return strings.Join(parts, "; ")
	}

	return ""
}

// requestID returns the ID MSG91 gives a sent message or request.
func requestID(data map[string]any) string {
	if inner, ok := data["data"].(map[string]any); ok {
		for _, key := range []string{"unique_id", "request_id", "message_id"} {
			if id := text(inner[key]); id != "" {
				return id
			}
		}
	}
	for _, key := range []string{"request_id", "requestId"} {
		if id := text(data[key]); id != "" {
			return id
		}
	}
	if id := text(data["data"]); id != "" {
		return id
	}

	// The Flow and OTP APIs return the request ID as the message.
	return text(data["message"])
}

func decode(body []byte) map[string]any {
	var data map[string]any
	if json.Unmarshal(body, &data) != nil || data == nil {
		return map[string]any{}
	}

	return data
}

func text(v any) string {
	switch s := v.(type) {
	case string:
		return s
	case float64:
		b, _ := json.Marshal(s)
		return string(b)
	case bool:
		return fmt.Sprint(s)
	}

	return ""
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}

	return string(r[:n]) + "…"
}

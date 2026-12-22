package msg91

import (
	"context"
	"log/slog"
	"net/url"
	"strconv"
	"strings"
)

// OTP is an OTP to send. Its zero value sends a code that MSG91 generates,
// with the configured template, length, and expiry.
type OTP struct {
	// TemplateID is the DLT-approved OTP template, or "" for
	// MSG91_OTP_TEMPLATE_ID.
	TemplateID string
	// Code is the code to send, or "" to let MSG91 generate one.
	Code string
	// Length is the number of digits MSG91 generates, or 0 for
	// MSG91_OTP_LENGTH.
	Length int
	// ExpiryMinutes is how long the code can be verified, or 0 for
	// MSG91_OTP_EXPIRY.
	ExpiryMinutes int
	// Variables fill the template's other variables, such as {"app": "Acme"}.
	Variables map[string]string
	// Email also sends the code to this address, when the template has an
	// email.
	Email string
	// UserIP is the user's IP address, which MSG91 uses against abuse.
	UserIP string
}

// OTPSent is an OTP MSG91 accepted.
type OTPSent struct {
	// RequestID is MSG91's ID of the request.
	RequestID string
	// Mobile is the number it went to, as MSG91 needs it.
	Mobile string
}

// SendOTP sends an OTP to phone, which MSG91 keeps until it is verified or
// expires:
//
//	_, err := msg91.SendOTP(r, user.Phone, msg91.OTP{})
//	// Later, with the code the user typed:
//	result, err := msg91.VerifyOTP(r, user.Phone, input.Code)
func SendOTP(ctx context.Context, phone string, otp OTP) (OTPSent, error) {
	const op = "send OTP"
	m := From(ctx)
	mobile := m.Mobile(phone)
	if !validMobile(mobile) {
		return OTPSent{}, invalid(op, "the phone number %q isn't valid: give 10 to 15 digits with the country code", phone)
	}
	templateID := cmpOr(otp.TemplateID, m.cfg.OTPTemplateID)
	if templateID == "" {
		return OTPSent{}, invalid(op, "no OTP template is configured: set MSG91_OTP_TEMPLATE_ID, or give OTP.TemplateID")
	}
	if otp.Code != "" && (len(otp.Code) < 4 || len(otp.Code) > 9 || Digits(otp.Code) != otp.Code) {
		return OTPSent{}, invalid(op, "an OTP has 4 to 9 digits")
	}
	length := otp.Length
	if length == 0 {
		length = m.cfg.OTPLength
	}
	if length < 4 || length > 9 {
		return OTPSent{}, invalid(op, "an OTP has 4 to 9 digits, not %d", length)
	}
	expiry := otp.ExpiryMinutes
	if expiry == 0 {
		expiry = int(m.cfg.OTPExpiry.Minutes())
	}

	if m.fake != nil {
		return m.fake.sendOTP(mobile, templateID, otp)
	}

	query := url.Values{
		"template_id": {templateID},
		"mobile":      {mobile},
		"otp_length":  {strconv.Itoa(length)},
		"otp_expiry":  {strconv.Itoa(expiry)},
	}
	if otp.Code != "" {
		query.Set("otp", otp.Code)
	}
	if otp.Email != "" {
		query.Set("email", otp.Email)
	}
	if otp.UserIP != "" {
		query.Set("userip", otp.UserIP)
	}
	body := map[string]any{}
	for k, v := range otp.Variables {
		body[k] = v
	}

	data, err := m.do(ctx, call{op: op, method: "POST", path: "/otp", query: query, json: body})
	if err != nil {
		slog.ErrorContext(ctx, "MSG91 OTP failed", "mobile", mask(mobile), "error", err.Error())

		return OTPSent{}, err
	}
	slog.InfoContext(ctx, "MSG91 OTP sent", "mobile", mask(mobile))

	return OTPSent{RequestID: requestID(data), Mobile: mobile}, nil
}

// Verification is the result of [VerifyOTP].
type Verification struct {
	// Verified reports whether the code was right.
	Verified bool
	// Reason is why a code wasn't verified: "mismatch", "expired",
	// "already_verified", or "not_found" (no OTP was sent to the number).
	Reason string
	// Message is MSG91's message.
	Message string
}

// VerifyOTP checks code against the OTP sent to phone. A wrong or expired
// code isn't an error: it returns Verified false with the reason. Each OTP
// verifies once.
func VerifyOTP(ctx context.Context, phone, code string) (Verification, error) {
	const op = "verify OTP"
	m := From(ctx)
	mobile := m.Mobile(phone)
	code = strings.TrimSpace(code)
	if !validMobile(mobile) {
		return Verification{}, invalid(op, "the phone number %q isn't valid", phone)
	}
	if code == "" || Digits(code) != code {
		return Verification{Reason: "mismatch", Message: "the code isn't a number"}, nil
	}
	if m.fake != nil {
		return m.fake.verifyOTP(mobile, code), nil
	}

	data, err := m.do(ctx, call{op: op, method: "GET", path: "/otp/verify", query: url.Values{"mobile": {mobile}, "otp": {code}}})
	if err != nil {
		if e, ok := asError(err); ok && e.Kind == KindInvalidRequest {
			if reason := verifyReason(e.Message); reason != "" {
				return Verification{Reason: reason, Message: e.Message}, nil
			}
		}

		return Verification{}, err
	}

	return Verification{Verified: true, Message: text(data["message"])}, nil
}

// verifyReason maps MSG91's verify messages to a reason, or "".
func verifyReason(message string) string {
	lower := strings.ToLower(message)
	switch {
	case strings.Contains(lower, "already verified"):
		return "already_verified"
	case strings.Contains(lower, "expired"):
		return "expired"
	case strings.Contains(lower, "not match"), strings.Contains(lower, "invalid otp"), strings.Contains(lower, "incorrect"):
		return "mismatch"
	case strings.Contains(lower, "no request found"), strings.Contains(lower, "not found"):
		return "not_found"
	}

	return ""
}

// RetryVia is how [RetryOTP] resends an OTP.
type RetryVia string

// The ways to resend an OTP.
const (
	RetryByText  RetryVia = "text"
	RetryByVoice RetryVia = "voice"
)

// RetryOTP resends the OTP sent to phone, by text or a voice call. MSG91
// allows two retries for each OTP; more fail with ErrRateLimit.
func RetryOTP(ctx context.Context, phone string, via RetryVia) error {
	const op = "retry OTP"
	m := From(ctx)
	mobile := m.Mobile(phone)
	if !validMobile(mobile) {
		return invalid(op, "the phone number %q isn't valid", phone)
	}
	if via != RetryByText && via != RetryByVoice {
		return invalid(op, "retry by %q, or %q", RetryByText, RetryByVoice)
	}
	if m.fake != nil {
		return m.fake.retryOTP(mobile, via)
	}
	// This endpoint reads the auth key from the query, as well as the header.
	_, err := m.do(ctx, call{op: op, method: "GET", path: "/otp/retry", query: url.Values{
		"authkey": {m.cfg.AuthKey}, "mobile": {mobile}, "retrytype": {string(via)},
	}})

	return err
}

// mask hides the middle of a number in logs: 919876543210 is 9198****3210.
func mask(mobile string) string {
	if len(mobile) < 8 {
		return "****"
	}

	return mobile[:4] + strings.Repeat("*", len(mobile)-8) + mobile[len(mobile)-4:]
}

func cmpOr(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}

	return ""
}

func asError(err error) (*Error, bool) {
	e, ok := err.(*Error)

	return e, ok
}

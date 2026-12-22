// Package msg91 sends OTPs, SMS, WhatsApp messages, and emails through
// MSG91 (msg91.com) in a Laravel Go application.
//
// It sends and verifies one-time passwords with MSG91's OTP API, sends
// DLT-approved SMS templates through the Flow API, sends WhatsApp templates
// and texts through MSG91's WhatsApp API, and sends template emails through
// MSG91's email API. Each has a notification channel, and a fake for tests.
//
// Install it by listing it in laravel.Options.Packages:
//
//	Packages: []laravel.Package{
//		msg91.New(),
//	},
//
// and send an OTP:
//
//	_, err := msg91.SendOTP(r, "+919876543210", msg91.OTP{})
package msg91

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	laravel "go.laravel.com"
)

// Version is the package's version, sent in the User-Agent header.
const Version = "0.1.0"

// DefaultBaseURI is MSG91's API unless MSG91_BASE_URI is set.
const DefaultBaseURI = "https://control.msg91.com/api/v5"

// Config is the package's settings.
type Config struct {
	// AuthKey is the account's API key, from the MSG91 dashboard's
	// Authkey page. MSG91_AUTH_KEY sets it.
	AuthKey string
	// BaseURI is MSG91's API. MSG91_BASE_URI sets it.
	BaseURI string
	// CountryCode is prefixed to 10-digit numbers, which MSG91 needs with
	// their country code. MSG91_COUNTRY_CODE sets it, and it is 91 (India)
	// unless set. Set it to "" to send numbers as they are.
	CountryCode string
	// OTPTemplateID is the DLT-approved OTP template that OTPs use unless
	// one names another. MSG91_OTP_TEMPLATE_ID sets it.
	OTPTemplateID string
	// OTPLength is the number of digits in an OTP that MSG91 generates,
	// from 4 to 9. MSG91_OTP_LENGTH sets it, and it is 6 unless set.
	OTPLength int
	// OTPExpiry is how long an OTP can be verified, in whole minutes.
	// MSG91_OTP_EXPIRY sets it, in minutes, and it is 10 minutes unless set.
	OTPExpiry time.Duration
	// Sender is the DLT-registered sender ID (header) of SMS, such as
	// ACMEIN, unless an SMS names another. MSG91_SENDER sets it.
	Sender string
	// WhatsAppNumber is the WhatsApp number integrated with MSG91 that sends
	// WhatsApp messages, with its country code. MSG91_WHATSAPP_NUMBER sets
	// it.
	WhatsAppNumber string
	// WhatsAppNamespace is the namespace of the WhatsApp templates, from the
	// MSG91 dashboard. MSG91_WHATSAPP_NAMESPACE sets it.
	WhatsAppNamespace string
	// EmailDomain is the sending domain registered with MSG91, which signs
	// DKIM. MSG91_EMAIL_DOMAIN sets it.
	EmailDomain string
	// EmailFrom is the sender address of emails unless one names another.
	// MSG91_EMAIL_FROM sets it.
	EmailFrom string
	// EmailFromName is the sender's name. MSG91_EMAIL_FROM_NAME sets it.
	EmailFromName string
	// Timeout is how long each request may take. MSG91_TIMEOUT sets it, in
	// seconds, and it is 30 seconds unless set.
	Timeout time.Duration
	// RetryTimes is how many attempts a request gets when MSG91 rate limits
	// it; 1 turns retries off. Other failures aren't retried, since MSG91
	// may have sent the message. MSG91_RETRY_TIMES sets it, and it is 3
	// unless set.
	RetryTimes int
}

// Msg91 is the package. Install it with laravel.Options.Packages.
type Msg91 struct {
	configure []func(cfg *Config)
	cfg       Config
	fake      *FakeMsg91
}

// New returns the package. Each configure function changes the settings that
// the package read from the environment.
func New(configure ...func(cfg *Config)) *Msg91 {
	return &Msg91{configure: configure}
}

// Register installs the package in an application.
func (m *Msg91) Register(app *laravel.Registrar) error {
	env := app.Env()
	cfg := Config{
		AuthKey:           env.String("MSG91_AUTH_KEY", ""),
		BaseURI:           env.String("MSG91_BASE_URI", DefaultBaseURI),
		CountryCode:       env.String("MSG91_COUNTRY_CODE", "91"),
		OTPTemplateID:     env.String("MSG91_OTP_TEMPLATE_ID", ""),
		OTPLength:         env.Int("MSG91_OTP_LENGTH", 6),
		OTPExpiry:         time.Duration(env.Int("MSG91_OTP_EXPIRY", 10)) * time.Minute,
		Sender:            env.String("MSG91_SENDER", ""),
		WhatsAppNumber:    env.String("MSG91_WHATSAPP_NUMBER", ""),
		WhatsAppNamespace: env.String("MSG91_WHATSAPP_NAMESPACE", ""),
		EmailDomain:       env.String("MSG91_EMAIL_DOMAIN", ""),
		EmailFrom:         env.String("MSG91_EMAIL_FROM", ""),
		EmailFromName:     env.String("MSG91_EMAIL_FROM_NAME", ""),
		Timeout:           time.Duration(env.Int("MSG91_TIMEOUT", 30)) * time.Second,
		RetryTimes:        env.Int("MSG91_RETRY_TIMES", 3),
	}
	for _, change := range m.configure {
		change(&cfg)
	}
	cfg.BaseURI = strings.TrimRight(cfg.BaseURI, "/")
	cfg.CountryCode = Digits(cfg.CountryCode)
	if err := cfg.check(); err != nil {
		return err
	}
	m.cfg = cfg

	app.Services(m)
	app.NotificationChannels(SMSChannel, WhatsAppChannel, EmailChannel)

	return nil
}

// check returns a descriptive error for each setting that can't work.
func (cfg Config) check() error {
	var errs []error
	if !strings.HasPrefix(cfg.BaseURI, "https://") && !strings.HasPrefix(cfg.BaseURI, "http://") {
		errs = append(errs, fmt.Errorf("msg91: the base URI %q isn't a URL: set MSG91_BASE_URI to an address such as %s", cfg.BaseURI, DefaultBaseURI))
	}
	if cfg.OTPLength < 4 || cfg.OTPLength > 9 {
		errs = append(errs, fmt.Errorf("msg91: OTPs have 4 to 9 digits, not %d: set MSG91_OTP_LENGTH", cfg.OTPLength))
	}
	if cfg.OTPExpiry < time.Minute {
		errs = append(errs, errors.New("msg91: OTPs must be valid for at least a minute: set MSG91_OTP_EXPIRY in minutes"))
	}
	if cfg.Timeout <= 0 {
		errs = append(errs, errors.New("msg91: requests need a timeout: set MSG91_TIMEOUT to a positive number of seconds"))
	}
	if cfg.RetryTimes < 1 {
		errs = append(errs, errors.New("msg91: requests need at least one attempt: set MSG91_RETRY_TIMES to 1 or more"))
	}

	return errors.Join(errs...)
}

// Config returns the settings the package registered with.
func (m *Msg91) Config() Config {
	return m.cfg
}

// From returns the Msg91 that ctx's application installed. It panics if the
// application didn't list the package in laravel.Options.Packages.
func From(ctx context.Context) *Msg91 {
	return laravel.ServicesOf[*Msg91](ctx)
}

// Digits returns the digits of s: "+91 98765-43210" is "919876543210".
func Digits(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}

		return -1
	}, s)
}

// Mobile returns phone as MSG91 needs it: digits with the country code. A
// 10-digit number gets the configured country code, so "98765 43210" is
// "919876543210" in India; a number with a leading 0 loses it first.
func (m *Msg91) Mobile(phone string) string {
	digits := Digits(phone)
	if strings.HasPrefix(strings.TrimSpace(phone), "+") {
		return digits
	}
	if len(digits) == 11 && strings.HasPrefix(digits, "0") {
		digits = digits[1:]
	}
	if len(digits) == 10 && m.cfg.CountryCode != "" {
		return m.cfg.CountryCode + digits
	}

	return digits
}

// validMobile reports whether mobile, after Mobile, has 10 to 15 digits.
func validMobile(mobile string) bool {
	return len(mobile) >= 10 && len(mobile) <= 15
}

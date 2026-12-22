package msg91

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
)

// SentOTP is an OTP the fake recorded.
type SentOTP struct {
	// Mobile is the number, as MSG91 needs it.
	Mobile string
	// TemplateID is the OTP template.
	TemplateID string
	// Code is the code that was sent: the one given, or one the fake made
	// up as MSG91 would.
	Code string
	// OTP is the request.
	OTP OTP
}

// SentSMS is an SMS the fake recorded.
type SentSMS struct {
	// SMS is the request, with the sender filled in.
	SMS SMS
	// Mobiles are the numbers, as MSG91 needs them.
	Mobiles []string
}

// SentWhatsApp is a WhatsApp message the fake recorded.
type SentWhatsApp struct {
	// Message is the template message, or the zero value for a text.
	Message WhatsApp
	// Text is a free-form text, or "".
	Text string
	// To are the numbers, as MSG91 needs them.
	To []string
}

// FakeMsg91 records what the application sends instead of calling MSG91.
// [Fake] installs one.
type FakeMsg91 struct {
	t         testing.TB
	mu        sync.Mutex
	otps      []SentOTP
	verified  map[string]bool
	retries   map[string]int
	sms       []SentSMS
	whatsapps []SentWhatsApp
	emails    []Email
	failWith  error
	next      int
}

// Fake installs a fake in the application of client, a laraveltest.Client,
// for the rest of the test: OTPs, SMS, WhatsApp messages, and emails are
// recorded instead of sent, and [VerifyOTP] checks codes against the
// recorded OTPs, as MSG91 would.
//
//	sent := msg91.Fake(t, client)
//	client.Post("/login/otp", map[string]any{"phone": "+919876543210"}).AssertOK()
//	code := sent.LastOTP("+919876543210")
func Fake(t testing.TB, client interface{ Context() context.Context }) *FakeMsg91 {
	t.Helper()
	m := From(client.Context())
	fake := &FakeMsg91{t: t, verified: map[string]bool{}, retries: map[string]int{}}
	m.fake = fake
	t.Cleanup(func() { m.fake = nil })

	return fake
}

// FailSending makes every later send fail with err, such as
// &msg91.Error{Kind: msg91.KindInsufficientBalance}. nil sends again.
func (f *FakeMsg91) FailSending(err error) *FakeMsg91 {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failWith = err

	return f
}

func (f *FakeMsg91) id() string {
	f.next++

	return fmt.Sprintf("fake-request-%d", f.next)
}

func (f *FakeMsg91) sendOTP(mobile, templateID string, otp OTP) (OTPSent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failWith != nil {
		return OTPSent{}, f.failWith
	}
	code := otp.Code
	if code == "" {
		length := otp.Length
		if length == 0 {
			length = 6
		}
		code = strings.Repeat("1", length)
	}
	f.otps = append(f.otps, SentOTP{Mobile: mobile, TemplateID: templateID, Code: code, OTP: otp})
	delete(f.verified, mobile)
	f.retries[mobile] = 0

	return OTPSent{RequestID: f.id(), Mobile: mobile}, nil
}

func (f *FakeMsg91) verifyOTP(mobile, code string) Verification {
	f.mu.Lock()
	defer f.mu.Unlock()
	last := ""
	for _, otp := range f.otps {
		if otp.Mobile == mobile {
			last = otp.Code
		}
	}
	switch {
	case last == "":
		return Verification{Reason: "not_found", Message: "No request found"}
	case f.verified[mobile]:
		return Verification{Reason: "already_verified", Message: "Mobile no. already verified"}
	case code != last:
		return Verification{Reason: "mismatch", Message: "OTP not match"}
	}
	f.verified[mobile] = true

	return Verification{Verified: true, Message: "OTP verified success"}
}

func (f *FakeMsg91) retryOTP(mobile string, _ RetryVia) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	found := false
	for _, otp := range f.otps {
		found = found || otp.Mobile == mobile
	}
	if !found {
		return &Error{Op: "retry OTP", Kind: KindInvalidRequest, Message: "No OTP request found to retryotp"}
	}
	if f.retries[mobile] >= 2 {
		return &Error{Op: "retry OTP", Kind: KindRateLimit, Message: "OTP retry count maxed out"}
	}
	f.retries[mobile]++

	return nil
}

func (f *FakeMsg91) sendSMS(s SMS, recipients []any) (SMSSent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failWith != nil {
		return SMSSent{}, f.failWith
	}
	mobiles := make([]string, len(recipients))
	for i, r := range recipients {
		mobiles[i], _ = r.(map[string]any)["mobiles"].(string)
	}
	f.sms = append(f.sms, SentSMS{SMS: s, Mobiles: mobiles})

	return SMSSent{RequestID: f.id()}, nil
}

func (f *FakeMsg91) sendWhatsApp(w WhatsApp, to []string) (WhatsAppSent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failWith != nil {
		return WhatsAppSent{}, f.failWith
	}
	f.whatsapps = append(f.whatsapps, SentWhatsApp{Message: w, To: to})

	return WhatsAppSent{RequestID: f.id()}, nil
}

func (f *FakeMsg91) sendWhatsAppText(mobile, text string) WhatsAppSent {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.whatsapps = append(f.whatsapps, SentWhatsApp{Text: text, To: []string{mobile}})

	return WhatsAppSent{RequestID: f.id()}
}

func (f *FakeMsg91) sendEmail(e Email) (EmailSent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failWith != nil {
		return EmailSent{}, f.failWith
	}
	f.emails = append(f.emails, e)

	return EmailSent{RequestID: f.id()}, nil
}

// OTPs returns the recorded OTPs, oldest first.
func (f *FakeMsg91) OTPs() []SentOTP {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]SentOTP(nil), f.otps...)
}

// LastOTP returns the code last sent to phone, as a test types it in, or "".
// Numbers match by their last 10 digits.
func (f *FakeMsg91) LastOTP(phone string) string {
	code := ""
	for _, otp := range f.OTPs() {
		if sameNumber(otp.Mobile, phone) {
			code = otp.Code
		}
	}

	return code
}

// SMS returns the recorded SMS, oldest first.
func (f *FakeMsg91) SMS() []SentSMS {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]SentSMS(nil), f.sms...)
}

// WhatsApps returns the recorded WhatsApp messages, oldest first.
func (f *FakeMsg91) WhatsApps() []SentWhatsApp {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]SentWhatsApp(nil), f.whatsapps...)
}

// Emails returns the recorded emails, oldest first.
func (f *FakeMsg91) Emails() []Email {
	f.mu.Lock()
	defer f.mu.Unlock()

	return append([]Email(nil), f.emails...)
}

// AssertOTPSent fails the test unless an OTP was sent to phone.
func (f *FakeMsg91) AssertOTPSent(phone string) {
	f.t.Helper()
	if f.LastOTP(phone) == "" {
		f.t.Errorf("msg91: no OTP was sent to %s", phone)
	}
}

// AssertNoOTPSent fails the test if any OTP was sent.
func (f *FakeMsg91) AssertNoOTPSent() {
	f.t.Helper()
	if n := len(f.OTPs()); n > 0 {
		f.t.Errorf("msg91: %d OTPs were sent, want none", n)
	}
}

// AssertSMSSent fails the test unless an SMS of the template went to phone.
func (f *FakeMsg91) AssertSMSSent(templateID, phone string) {
	f.t.Helper()
	for _, s := range f.SMS() {
		if s.SMS.TemplateID != templateID {
			continue
		}
		for _, mobile := range s.Mobiles {
			if sameNumber(mobile, phone) {
				return
			}
		}
	}
	f.t.Errorf("msg91: no SMS of the template %s was sent to %s", templateID, phone)
}

// AssertSMS fails the test unless a recorded SMS matches.
func (f *FakeMsg91) AssertSMS(match func(SentSMS) bool) {
	f.t.Helper()
	for _, s := range f.SMS() {
		if match(s) {
			return
		}
	}
	f.t.Errorf("msg91: no matching SMS was sent")
}

// AssertWhatsAppSent fails the test unless the template went to phone.
func (f *FakeMsg91) AssertWhatsAppSent(template, phone string) {
	f.t.Helper()
	for _, w := range f.WhatsApps() {
		if w.Message.Template != template {
			continue
		}
		for _, to := range w.To {
			if sameNumber(to, phone) {
				return
			}
		}
	}
	f.t.Errorf("msg91: no WhatsApp template %s was sent to %s", template, phone)
}

// AssertEmailSent fails the test unless an email of the template went to
// address.
func (f *FakeMsg91) AssertEmailSent(templateID, address string) {
	f.t.Helper()
	for _, e := range f.Emails() {
		if e.TemplateID != templateID {
			continue
		}
		for _, to := range e.To {
			if strings.EqualFold(to.Email, address) {
				return
			}
		}
	}
	f.t.Errorf("msg91: no email of the template %s was sent to %s", templateID, address)
}

// AssertNothingSent fails the test if anything was sent.
func (f *FakeMsg91) AssertNothingSent() {
	f.t.Helper()
	if n := len(f.OTPs()) + len(f.SMS()) + len(f.WhatsApps()) + len(f.Emails()); n > 0 {
		f.t.Errorf("msg91: %d messages were sent, want none", n)
	}
}

// sameNumber compares two numbers by their last 10 digits.
func sameNumber(a, b string) bool {
	a, b = Digits(a), Digits(b)
	if len(a) > 10 {
		a = a[len(a)-10:]
	}
	if len(b) > 10 {
		b = b[len(b)-10:]
	}

	return a != "" && a == b
}

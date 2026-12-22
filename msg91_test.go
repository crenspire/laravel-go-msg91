package msg91_test

import (
	"errors"
	"maps"
	"strings"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/httpclienttest"
	"go.laravel.com/laraveltest"
	"go.laravel.com/notification"

	"github.com/crenspire/laravel-go-msg91"
)

const authKey = "test-auth-key"

var env = map[string]string{
	"MSG91_AUTH_KEY":           authKey,
	"MSG91_OTP_TEMPLATE_ID":    "otp-template",
	"MSG91_SENDER":             "ACMEIN",
	"MSG91_WHATSAPP_NUMBER":    "+91 12345 67890",
	"MSG91_WHATSAPP_NAMESPACE": "ns-123",
	"MSG91_EMAIL_DOMAIN":       "mail.example.com",
	"MSG91_EMAIL_FROM":         "orders@example.com",
	"MSG91_EMAIL_FROM_NAME":    "Acme",
}

func newApp(t testing.TB, more ...map[string]string) *laraveltest.Client {
	t.Helper()
	vars := maps.Clone(env)
	for _, m := range more {
		maps.Copy(vars, m)
	}

	return laraveltest.New(t, laravel.Options{
		Packages: []laravel.Package{msg91.New()},
	}, laraveltest.Env(vars))
}

func success(id string) map[string]any {
	return map[string]any{"type": "success", "message": id}
}

func failure(message string) map[string]any {
	return map[string]any{"type": "error", "message": message}
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func equal[T comparable](t testing.TB, what string, got, want T) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}

func TestMobileNumbersGetTheCountryCode(t *testing.T) {
	client := newApp(t)
	m := msg91.From(client.Context())

	equal(t, "10 digits", m.Mobile("98765 43210"), "919876543210")
	equal(t, "leading 0", m.Mobile("09876543210"), "919876543210")
	equal(t, "plus", m.Mobile("+1 (415) 555-0100"), "14155550100")
	equal(t, "with code", m.Mobile("919876543210"), "919876543210")
}

func TestAnOTPIsSentWithTheTemplate(t *testing.T) {
	client := newApp(t)
	http := httpclienttest.New(client).Respond("control.msg91.com/*", httpclienttest.JSON(map[string]any{"type": "success", "request_id": "req-1"}))

	sent, err := msg91.SendOTP(client.Context(), "9876543210", msg91.OTP{Variables: map[string]string{"app": "Acme"}})
	must(t, err)

	equal(t, "request ID", sent.RequestID, "req-1")
	equal(t, "mobile", sent.Mobile, "919876543210")
	http.AssertSent(func(req *httpclienttest.Request) bool {
		return req.Method == "POST" &&
			strings.HasPrefix(req.URL, msg91.DefaultBaseURI+"/otp?") &&
			strings.Contains(req.URL, "template_id=otp-template") &&
			strings.Contains(req.URL, "mobile=919876543210") &&
			strings.Contains(req.URL, "otp_length=6") &&
			strings.Contains(req.URL, "otp_expiry=10") &&
			req.HasHeader("authkey", authKey) &&
			req.Data()["app"] == "Acme"
	})
}

func TestMsg91ErrorsInSuccessfulResponsesFail(t *testing.T) {
	client := newApp(t)
	httpclienttest.New(client).Respond("control.msg91.com/*", httpclienttest.JSON(map[string]any{
		"type": "error", "code": "201", "message": "Invalid authkey",
	}))

	_, err := msg91.SendOTP(client.Context(), "9876543210", msg91.OTP{})

	if !errors.Is(err, msg91.ErrAuthentication) {
		t.Fatalf("got %v, want ErrAuthentication", err)
	}
	failed, _ := errors.AsType[*msg91.Error](err)
	equal(t, "permanent", failed.Permanent(), true)
}

func TestVerifyingReportsWhyACodeFailed(t *testing.T) {
	client := newApp(t)
	httpclienttest.New(client).Respond("control.msg91.com/*", httpclienttest.NewSequence(
		httpclienttest.JSON(failure("OTP not match")),
		httpclienttest.JSON(failure("OTP expired")),
		httpclienttest.JSON(map[string]any{"type": "success", "message": "OTP verified success"}),
	))
	ctx := client.Context()

	wrong, err := msg91.VerifyOTP(ctx, "9876543210", "123456")
	must(t, err)
	expired, err := msg91.VerifyOTP(ctx, "9876543210", "123456")
	must(t, err)
	right, err := msg91.VerifyOTP(ctx, "9876543210", "654321")
	must(t, err)

	equal(t, "wrong", wrong.Reason, "mismatch")
	equal(t, "expired", expired.Reason, "expired")
	equal(t, "right", right.Verified, true)
}

func TestRetriesAreLimited(t *testing.T) {
	client := newApp(t)
	http := httpclienttest.New(client).Respond("control.msg91.com/*", httpclienttest.JSON(failure("OTP retry count maxed out")))

	err := msg91.RetryOTP(client.Context(), "9876543210", msg91.RetryByText)

	if !errors.Is(err, msg91.ErrRateLimit) {
		t.Fatalf("got %v, want ErrRateLimit", err)
	}
	http.AssertSent(func(req *httpclienttest.Request) bool {
		return strings.Contains(req.URL, "/otp/retry?") && strings.Contains(req.URL, "retrytype=text")
	})
}

func TestAnSMSIsSentThroughTheFlowAPI(t *testing.T) {
	client := newApp(t)
	http := httpclienttest.New(client).Respond("control.msg91.com/*", httpclienttest.JSON(success("3563-request")))

	sent, err := msg91.SendSMS(client.Context(), msg91.TemplateSMS("sms-template", "9876543210", map[string]string{"order": "#1234"}))
	must(t, err)

	equal(t, "request ID", sent.RequestID, "3563-request")
	http.AssertSent(func(req *httpclienttest.Request) bool {
		data := req.Data()
		recipients, _ := data["recipients"].([]any)
		first, _ := recipients[0].(map[string]any)

		return strings.HasSuffix(req.URL, "/flow") &&
			data["template_id"] == "sms-template" &&
			data["sender"] == "ACMEIN" &&
			first["mobiles"] == "919876543210" &&
			first["order"] == "#1234"
	})
}

func TestAWhatsAppTemplateIsSentThroughTheIntegratedNumber(t *testing.T) {
	client := newApp(t)
	http := httpclienttest.New(client).Respond("control.msg91.com/*", httpclienttest.JSON(map[string]any{
		"status": "success", "hasError": false, "data": "Message sent", "request_id": "wa-1",
	}))

	sent, err := msg91.SendWhatsApp(client.Context(), msg91.WhatsApp{
		Template: "order_shipped",
		To:       []string{"9876543210"},
		Body:     []string{"Taylor", "#1234"},
		Header:   "https://example.com/box.jpg", HeaderType: "image",
	})
	must(t, err)

	equal(t, "request ID", sent.RequestID, "wa-1")
	http.AssertSent(func(req *httpclienttest.Request) bool {
		data := req.Data()
		payload, _ := data["payload"].(map[string]any)
		template, _ := payload["template"].(map[string]any)
		first, _ := template["to_and_components"].([]any)[0].(map[string]any)
		components, _ := first["components"].(map[string]any)
		body2, _ := components["body_2"].(map[string]any)
		header, _ := components["header_1"].(map[string]any)

		return strings.HasSuffix(req.URL, "/whatsapp/whatsapp-outbound-message/bulk/") &&
			data["integrated_number"] == "911234567890" &&
			template["name"] == "order_shipped" &&
			template["namespace"] == "ns-123" &&
			body2["value"] == "#1234" &&
			header["type"] == "image"
	})
}

func TestAnEmailIsSentWithTheTemplate(t *testing.T) {
	client := newApp(t)
	http := httpclienttest.New(client).Respond("control.msg91.com/*", httpclienttest.JSON(map[string]any{
		"status": "success", "hasError": false, "data": map[string]any{"unique_id": "email-1"},
	}))

	sent, err := msg91.SendEmail(client.Context(), msg91.Email{
		TemplateID:  "order_shipped",
		To:          []msg91.Address{{Email: "taylor@example.com", Name: "Taylor"}},
		Variables:   map[string]any{"order": "#1234"},
		Attachments: []msg91.Attachment{{Filename: "invoice.pdf", Data: []byte("%PDF"), MimeType: "application/pdf"}},
	})
	must(t, err)

	equal(t, "request ID", sent.RequestID, "email-1")
	http.AssertSent(func(req *httpclienttest.Request) bool {
		data := req.Data()
		from, _ := data["from"].(map[string]any)
		files, _ := data["attachments"].([]any)
		file, _ := files[0].(map[string]any)
		path, _ := file["file"].(string)

		return strings.HasSuffix(req.URL, "/email/send") &&
			data["domain"] == "mail.example.com" &&
			from["email"] == "orders@example.com" &&
			strings.HasPrefix(path, "data:application/pdf;base64,")
	})
}

func TestAWhatsAppTextIsSentAsQueryParameters(t *testing.T) {
	client := newApp(t)
	http := httpclienttest.New(client).Respond("control.msg91.com/*", httpclienttest.JSON(map[string]any{"status": "success", "hasError": false}))

	_, err := msg91.SendWhatsAppText(client.Context(), "9876543210", "Thanks!")
	must(t, err)

	http.AssertSent(func(req *httpclienttest.Request) bool {
		return strings.Contains(req.URL, "/whatsapp/whatsapp-outbound-message/?") &&
			strings.Contains(req.URL, "recipient_number=919876543210") &&
			strings.Contains(req.URL, "integrated_number=911234567890") &&
			strings.Contains(req.URL, "content_type=text")
	})
}

func TestEmailErrorsFail(t *testing.T) {
	client := newApp(t)
	httpclienttest.New(client).Respond("control.msg91.com/*", httpclienttest.JSON(map[string]any{
		"status": "fail", "hasError": true, "errors": map[string]any{"template_id": []any{"The template id is invalid."}},
	}).WithStatus(422))

	_, err := msg91.SendEmail(client.Context(), msg91.Email{TemplateID: "nope", To: []msg91.Address{{Email: "taylor@example.com"}}})

	if !errors.Is(err, msg91.ErrInvalidRequest) || !strings.Contains(err.Error(), "template id is invalid") {
		t.Fatalf("got %v, want an invalid-request error naming the template", err)
	}
}

func TestRateLimitsAreRetried(t *testing.T) {
	client := newApp(t)
	http := httpclienttest.New(client).Respond("control.msg91.com/*", httpclienttest.NewSequence(
		httpclienttest.Status(429),
		httpclienttest.JSON(success("3563-request")),
	))

	_, err := msg91.SendSMS(client.Context(), msg91.TemplateSMS("sms-template", "9876543210", nil))
	must(t, err)

	http.AssertSentCount(2)
}

func TestAnSMSThatMayHaveBeenSentIsNotSentTwice(t *testing.T) {
	client := newApp(t)
	http := httpclienttest.New(client).Respond("control.msg91.com/*", httpclienttest.Status(502))

	_, err := msg91.SendSMS(client.Context(), msg91.TemplateSMS("sms-template", "9876543210", nil))

	if !errors.Is(err, msg91.ErrServiceUnavailable) {
		t.Fatalf("got %v, want ErrServiceUnavailable", err)
	}
	http.AssertSentCount(1)
}

func TestInvalidRequestsFailBeforeCallingMsg91(t *testing.T) {
	client := newApp(t)
	http := httpclienttest.New(client)
	ctx := client.Context()

	_, err1 := msg91.SendOTP(ctx, "12345", msg91.OTP{})
	_, err2 := msg91.SendOTP(ctx, "9876543210", msg91.OTP{Code: "12"})
	_, err3 := msg91.SendSMS(ctx, msg91.SMS{TemplateID: "t"})
	_, err4 := msg91.SendWhatsApp(ctx, msg91.WhatsApp{Template: "t", To: []string{"9876543210"}, HeaderType: "gif", Header: "x"})
	_, err5 := msg91.SendEmail(ctx, msg91.Email{TemplateID: "t", To: []msg91.Address{{Email: "not an address"}}})

	for i, err := range []error{err1, err2, err3, err4, err5} {
		if !errors.Is(err, msg91.ErrInvalidRequest) {
			t.Errorf("case %d: got %v, want ErrInvalidRequest", i+1, err)
		}
	}
	http.AssertNothingSent()
}

func TestTheFakeVerifiesCodesAsMsg91Would(t *testing.T) {
	client := newApp(t)
	sent := msg91.Fake(t, client)
	ctx := client.Context()

	_, err := msg91.SendOTP(ctx, "+919876543210", msg91.OTP{})
	must(t, err)
	code := sent.LastOTP("9876543210")
	wrong, _ := msg91.VerifyOTP(ctx, "9876543210", "000000")
	right, _ := msg91.VerifyOTP(ctx, "9876543210", code)
	again, _ := msg91.VerifyOTP(ctx, "9876543210", code)
	must(t, msg91.RetryOTP(ctx, "9876543210", msg91.RetryByVoice))
	must(t, msg91.RetryOTP(ctx, "9876543210", msg91.RetryByVoice))
	maxed := msg91.RetryOTP(ctx, "9876543210", msg91.RetryByVoice)

	sent.AssertOTPSent("+91 98765 43210")
	equal(t, "code length", len(code), 6)
	equal(t, "wrong", wrong.Reason, "mismatch")
	equal(t, "right", right.Verified, true)
	equal(t, "again", again.Reason, "already_verified")
	equal(t, "third retry", errors.Is(maxed, msg91.ErrRateLimit), true)
}

// buyer receives notifications.
type buyer struct{ Phone, Email string }

func (b buyer) Msg91Number() string { return b.Phone }
func (b buyer) Msg91Email() string  { return b.Email }

// shipped sends an SMS, a WhatsApp message, and an email.
type shipped struct{ Order string }

func (n shipped) Messages(b buyer) (notification.Messages, error) {
	vars := map[string]string{"order": n.Order}

	return notification.Messages{Channels: []any{
		msg91.SMS{TemplateID: "sms-template", Recipients: []msg91.Recipient{{Variables: vars}}},
		msg91.WhatsApp{Template: "order_shipped", Body: []string{n.Order}},
		msg91.Email{TemplateID: "order_shipped", Variables: map[string]any{"order": n.Order}},
	}}, nil
}

func TestNotificationsSendThroughEachChannel(t *testing.T) {
	client := newApp(t)
	sent := msg91.Fake(t, client)

	must(t, notification.Send[buyer](client.Context(), shipped{Order: "#1234"}, buyer{Phone: "9876543210", Email: "taylor@example.com"}))

	sent.AssertSMSSent("sms-template", "+919876543210")
	sent.AssertSMS(func(s msg91.SentSMS) bool { return s.SMS.Recipients[0].Variables["order"] == "#1234" })
	sent.AssertWhatsAppSent("order_shipped", "9876543210")
	sent.AssertEmailSent("order_shipped", "taylor@example.com")
}

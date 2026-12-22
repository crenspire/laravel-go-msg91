# MSG91

<!-- crenspire:header -->
[![Go Reference](https://pkg.go.dev/badge/github.com/crenspire/laravel-go-msg91.svg)](https://pkg.go.dev/github.com/crenspire/laravel-go-msg91) ![Laravel Go 0.4](https://img.shields.io/badge/Laravel%20Go-0.4-ff2d20) ![Go 1.27+](https://img.shields.io/badge/go-1.27%2B-00add8) [![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Also available for Laravel Rust: [crenspire/laravel-rust-msg91](https://github.com/crenspire/laravel-rust-msg91).

<!-- crenspire:docs -->
**Documentation:** [crenspire.github.io/laravel-go-msg91](https://crenspire.github.io/laravel-go-msg91/)

Send OTPs, SMS, WhatsApp messages, and emails through [MSG91](https://msg91.com) in [Laravel Go](https://laravel.com/go): one-time passwords that MSG91 sends and verifies, DLT-approved SMS templates through the Flow API, WhatsApp templates through your integrated number, and template emails, each with a notification channel and a fake for tests.

> [!NOTE]
> Laravel Go is in beta (0.x). This package targets `go.laravel.com` v0.4 and may need changes when the framework releases breaking changes.

- [Installation](#installation)
- [Configuration](#configuration)
- [OTPs](#otps)
- [SMS](#sms)
- [WhatsApp](#whatsapp)
- [Email](#email)
- [Notifications](#notifications)
- [Errors](#errors)
- [Testing](#testing)

## Installation

```shell
go get github.com/crenspire/laravel-go-msg91
```

List the package in `bootstrap/app.go`:

```go
import "github.com/crenspire/laravel-go-msg91"

Packages: []laravel.Package{
	msg91.New(),
},
```

and add your auth key (MSG91 dashboard > Authkey) to `.env`, with the settings of the channels you use:

```ini
MSG91_AUTH_KEY=4123...
MSG91_OTP_TEMPLATE_ID=6500a1b2d6fc05...
MSG91_SENDER=ACMEIN
MSG91_WHATSAPP_NUMBER=911234567890
MSG91_EMAIL_DOMAIN=mail.example.com
MSG91_EMAIL_FROM=orders@example.com
```

## Configuration

| Variable | Default | Meaning |
| --- | --- | --- |
| `MSG91_AUTH_KEY` | none | Your API key. |
| `MSG91_COUNTRY_CODE` | `91` | Prefixed to 10-digit numbers. Empty sends numbers as they are. |
| `MSG91_OTP_TEMPLATE_ID` | none | The DLT-approved OTP template. |
| `MSG91_OTP_LENGTH` | `6` | Digits in a generated OTP, from 4 to 9. |
| `MSG91_OTP_EXPIRY` | `10` | Minutes an OTP can be verified. |
| `MSG91_SENDER` | none | A DLT sender ID (header), such as `ACMEIN`, sent with each SMS. MSG91 normally takes the sender from the template, so leave it empty unless your account needs it. |
| `MSG91_WHATSAPP_NUMBER` | none | The WhatsApp number integrated with MSG91. |
| `MSG91_WHATSAPP_NAMESPACE` | none | The namespace of your WhatsApp templates. |
| `MSG91_EMAIL_DOMAIN` | none | The sending domain registered with MSG91. |
| `MSG91_EMAIL_FROM`, `MSG91_EMAIL_FROM_NAME` | none | The default sender of emails. |
| `MSG91_BASE_URI` | `https://control.msg91.com/api/v5` | MSG91's API. |
| `MSG91_TIMEOUT` | `30` | Seconds each request may take. |
| `MSG91_RETRY_TIMES` | `3` | Attempts for a rate-limited request. Nothing else is retried, since MSG91 may have sent the message. |

Numbers may be given in any common format: `+91 98765 43210`, `09876543210`, and `9876543210` are all `919876543210`.

## OTPs

MSG91 generates, sends, and verifies the code, so your application stores nothing:

```go
// Send a code to the user's phone.
_, err := msg91.SendOTP(r, input.Phone, msg91.OTP{})

// Later, check the code the user typed.
result, err := msg91.VerifyOTP(r, input.Phone, input.Code)
if err != nil {
	return web.Fail(err)
}
if !result.Verified {
	// result.Reason is "mismatch", "expired", "already_verified", or "not_found".
	return web.JSON(map[string]string{"error": "That code didn't work."}).WithStatus(422)
}
```

A wrong or expired code isn't an error; only a failed request is. `msg91.OTP` sets the template, your own code, its length and expiry, the template's other variables, an email address to also send it to, and the user's IP:

```go
msg91.SendOTP(r, phone, msg91.OTP{Length: 4, ExpiryMinutes: 5, Variables: map[string]string{"app": "Acme"}})
```

Resend a code by text or voice call; MSG91 allows two retries:

```go
err := msg91.RetryOTP(r, phone, msg91.RetryByVoice)
```

## SMS

In India, every SMS must use a DLT-approved template. Create one in MSG91 (SMS > Templates), then send it through the Flow API with its variables:

```go
_, err := msg91.SendSMS(r, msg91.TemplateSMS("6500a1b2...", customer.Phone, map[string]string{
	"name":  customer.Name,
	"order": order.Number,
}))
```

Variable names are case-sensitive, as the template has them. To send to many numbers in one request, each with its own variables:

```go
msg91.SendSMS(r, msg91.SMS{
	TemplateID: "6500a1b2...",
	Recipients: []msg91.Recipient{
		{Mobile: "9876543210", Variables: map[string]string{"name": "Taylor"}},
		{Mobile: "9123456780", Variables: map[string]string{"name": "Abigail"}},
	},
	ShortURL: true,
})
```

## WhatsApp

Send an approved WhatsApp template from your integrated number. `Body` fills `{{1}}`, `{{2}}`, and so on:

```go
_, err := msg91.SendWhatsApp(r, msg91.WhatsApp{
	Template:   "order_shipped",
	Language:   "en",
	To:         []string{customer.Phone},
	Body:       []string{customer.Name, order.Number},
	Header:     "https://example.com/invoices/1234.pdf",
	HeaderType: "document", HeaderFilename: "invoice-1234.pdf",
	Buttons:    map[int]string{0: order.Number}, // a dynamic URL button's suffix
})
```

`Components` passes MSG91's components as they are, for anything else. Within 24 hours of a user's message, you may also reply with free text:

```go
msg91.SendWhatsAppText(r, phone, "Thanks! Your order is on its way.")
```

To send WhatsApp through Meta directly, without MSG91, see [laravel-go-whatsapp](https://github.com/crenspire/laravel-go-whatsapp).

## Email

Create a template in MSG91 (Email > Templates), then send it:

```go
invoice, err := msg91.AttachFile("storage/app/invoices/1234.pdf", "application/pdf")

_, err = msg91.SendEmail(r, msg91.Email{
	TemplateID:  "order_shipped",
	To:          []msg91.Address{{Email: customer.Email, Name: customer.Name}},
	Variables:   map[string]any{"name": customer.Name, "order": order.Number},
	Attachments: []msg91.Attachment{invoice},
})
```

`CC`, `BCC`, `ReplyTo`, `From`, and `Domain` are optional. An attachment may also be a public link that MSG91 downloads: `msg91.Attachment{Filename: "invoice.pdf", URL: "https://example.com/invoice.pdf"}`.

## Notifications

The package adds three notification channels: `msg91_sms`, `msg91_whatsapp`, and `msg91_email`. Give your notifiable the methods of the channels you use:

```go
func (u User) Msg91Number() string { return u.Phone }
func (u User) Msg91Email() string  { return u.Email }
```

and list messages in the notification's `Channels`. A message without recipients goes to the notifiable:

```go
func (n OrderShipped) Messages(user *models.User) (notification.Messages, error) {
	return notification.Messages{Channels: []any{
		msg91.SMS{TemplateID: "6500a1b2...", Recipients: []msg91.Recipient{{Variables: map[string]string{"order": n.Order.Number}}}},
		msg91.WhatsApp{Template: "order_shipped", Body: []string{user.Name, n.Order.Number}},
		msg91.Email{TemplateID: "order_shipped", Variables: map[string]any{"order": n.Order.Number}},
	}}, nil
}
```

A queued notification is retried when MSG91 fails for a moment, and not when it refuses the message.

## Errors

MSG91 reports most failures with HTTP 200 and `"type": "error"`; the package turns those into a `*msg91.Error` with MSG91's code and message, and a `Kind`. Match kinds with `errors.Is`:

```go
_, err := msg91.SendSMS(r, sms)
switch {
case errors.Is(err, msg91.ErrInsufficientBalance):
	// Top up the account.
case errors.Is(err, msg91.ErrIPNotWhitelisted):
	// Allow the server's IP in MSG91's API security settings.
case err != nil:
	return web.Fail(err)
}
```

The kinds are `ErrAuthentication`, `ErrIPNotWhitelisted`, `ErrInvalidRequest`, `ErrInsufficientBalance`, `ErrRateLimit`, `ErrServiceUnavailable`, and `ErrConnection`. Numbers are masked in the package's logs.

## Testing

`msg91.Fake` records everything instead of sending it, for the rest of the test. It verifies OTPs as MSG91 would, so a test can sign a user in with the code it "sent":

```go
func TestSigningInWithAnOTP(t *testing.T) {
	client := tests.New(t)
	sent := msg91.Fake(t, client)

	client.Post("/login/otp", map[string]any{"phone": "9876543210"}).AssertOK()
	code := sent.LastOTP("9876543210")
	client.Post("/login/verify", map[string]any{"phone": "9876543210", "code": code}).AssertRedirect("/dashboard")
}
```

The fake has `LastOTP`, `OTPs`, `SMS`, `WhatsApps`, `Emails`, `AssertOTPSent`, `AssertNoOTPSent`, `AssertSMSSent`, `AssertSMS(func)`, `AssertWhatsAppSent`, `AssertEmailSent`, and `AssertNothingSent`. `FailSending(err)` makes sends fail.

To test the HTTP requests themselves, fake `control.msg91.com/*` with Laravel's `httpclienttest`. The package's own tests run with `go test ./...`.

## More packages

This package is one of crenspire's community packages for Laravel Go. See them all at [github.com/crenspire](https://github.com/crenspire).

## License

MIT. See [LICENSE](LICENSE).

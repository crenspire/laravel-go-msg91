package msg91

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"os"
	"path/filepath"
)

// Address is an email address with an optional name.
type Address struct {
	Email string `json:"email"`
	Name  string `json:"name,omitempty"`
}

// Attachment is a file attached to an email: its content, or a public URL
// that MSG91 downloads.
type Attachment struct {
	// Filename is the name the recipient sees.
	Filename string `json:"filename"`
	// Data is the file's content, or nil for a URL.
	Data []byte `json:"data,omitempty"`
	// MimeType is the file's type, such as application/pdf.
	MimeType string `json:"mime_type,omitempty"`
	// URL is a public URL of the file, which MSG91 downloads, instead of
	// Data.
	URL string `json:"url,omitempty"`
}

// AttachFile reads the file at path into an attachment.
func AttachFile(path, mimeType string) (Attachment, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Attachment{}, err
	}

	return Attachment{Filename: filepath.Base(path), Data: data, MimeType: mimeType}, nil
}

// Email is an email from an MSG91 email template:
//
//	msg91.Email{
//		TemplateID: "order_shipped",
//		To:         []msg91.Address{{Email: "taylor@example.com", Name: "Taylor"}},
//		Variables:  map[string]any{"name": "Taylor", "order": "#1234"},
//	}
//
// An Email encodes to JSON and back, so it can be queued.
type Email struct {
	// TemplateID is the email template's ID (its unique name in MSG91).
	TemplateID string `json:"template_id"`
	// To are the recipients.
	To []Address `json:"to"`
	// CC and BCC are copied recipients.
	CC  []Address `json:"cc,omitempty"`
	BCC []Address `json:"bcc,omitempty"`
	// Variables fill the template's variables.
	Variables map[string]any `json:"variables,omitempty"`
	// From is the sender, or empty for MSG91_EMAIL_FROM.
	From Address `json:"from,omitempty"`
	// ReplyTo are the reply-to addresses.
	ReplyTo []Address `json:"reply_to,omitempty"`
	// Domain is the sending domain, or "" for MSG91_EMAIL_DOMAIN.
	Domain string `json:"domain,omitempty"`
	// Attachments are attached files.
	Attachments []Attachment `json:"attachments,omitempty"`
}

// Validate checks the email before it is sent. An email without recipients
// is valid, as a notification's is: the channel adds the notifiable's
// address.
func (e Email) Validate() error {
	var errs []error
	if e.TemplateID == "" {
		errs = append(errs, errors.New("msg91: an email needs a template ID"))
	}
	for _, list := range [][]Address{e.To, e.CC, e.BCC, e.ReplyTo} {
		for _, a := range list {
			if _, err := mail.ParseAddress(a.Email); err != nil {
				errs = append(errs, fmt.Errorf("msg91: %q isn't an email address", a.Email))
			}
		}
	}

	return errors.Join(errs...)
}

// EmailSent is an email MSG91 accepted.
type EmailSent struct {
	// RequestID is MSG91's ID of the email.
	RequestID string
}

// SendEmail sends e through MSG91's email API.
func SendEmail(ctx context.Context, e Email) (EmailSent, error) {
	const op = "send email"
	m := From(ctx)
	if err := e.Validate(); err != nil {
		return EmailSent{}, &Error{Op: op, Kind: KindInvalidRequest, Message: err.Error(), Err: err}
	}
	if len(e.To) == 0 {
		return EmailSent{}, invalid(op, "an email needs a recipient")
	}
	if e.From.Email == "" {
		e.From = Address{Email: m.cfg.EmailFrom, Name: m.cfg.EmailFromName}
	}
	if e.Domain == "" {
		e.Domain = m.cfg.EmailDomain
	}
	if e.From.Email == "" || e.Domain == "" {
		return EmailSent{}, invalid(op, "no sender is configured: set MSG91_EMAIL_FROM and MSG91_EMAIL_DOMAIN")
	}

	if m.fake != nil {
		return m.fake.sendEmail(e)
	}

	recipient := map[string]any{"to": e.To}
	if len(e.CC) > 0 {
		recipient["cc"] = e.CC
	}
	if len(e.BCC) > 0 {
		recipient["bcc"] = e.BCC
	}
	if len(e.Variables) > 0 {
		recipient["variables"] = e.Variables
	}
	body := map[string]any{
		"recipients":  []any{recipient},
		"from":        e.From,
		"domain":      e.Domain,
		"template_id": e.TemplateID,
	}
	if len(e.ReplyTo) > 0 {
		body["reply_to"] = e.ReplyTo
	}
	if len(e.Attachments) > 0 {
		files := make([]any, len(e.Attachments))
		for i, a := range e.Attachments {
			if a.URL != "" {
				files[i] = map[string]any{"filePath": a.URL, "fileName": a.Filename}

				continue
			}
			files[i] = map[string]any{
				"file":     "data:" + cmpOr(a.MimeType, "application/octet-stream") + ";base64," + base64.StdEncoding.EncodeToString(a.Data),
				"fileName": a.Filename,
			}
		}
		body["attachments"] = files
	}

	data, err := m.do(ctx, call{op: op, method: "POST", path: "/email/send", json: body})
	if err != nil {
		slog.ErrorContext(ctx, "MSG91 email failed", "template_id", e.TemplateID, "error", err.Error())

		return EmailSent{}, err
	}

	return EmailSent{RequestID: requestID(data)}, nil
}

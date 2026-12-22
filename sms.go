package msg91

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
)

// SMS is an SMS from a DLT-approved MSG91 template, sent through the Flow
// API. Each recipient fills the template's variables:
//
//	msg91.SMS{TemplateID: "6500...", Recipients: []msg91.Recipient{
//		{Mobile: "+919876543210", Variables: map[string]string{"name": "Taylor", "order": "#1234"}},
//	}}
//
// Variable names are case-sensitive, as the template has them. An SMS encodes
// to JSON and back, so it can be queued, such as in a notification.
type SMS struct {
	// TemplateID is MSG91's SMS template ID.
	TemplateID string `json:"template_id"`
	// Recipients are the numbers to send to, each with its variables.
	Recipients []Recipient `json:"recipients"`
	// Sender is the sender ID (header), or "" for MSG91_SENDER or the
	// template's own.
	Sender string `json:"sender,omitempty"`
	// ShortURL shortens the links in the message, so MSG91 can track
	// clicks.
	ShortURL bool `json:"short_url,omitempty"`
}

// Recipient is a number an SMS goes to, with the variables of its template.
type Recipient struct {
	// Mobile is the number, with its country code or as a 10-digit number
	// in MSG91_COUNTRY_CODE.
	Mobile string `json:"mobile"`
	// Variables fill the template's variables.
	Variables map[string]string `json:"variables,omitempty"`
}

// TemplateSMS returns an SMS of the template to one number.
func TemplateSMS(templateID, mobile string, variables map[string]string) SMS {
	return SMS{TemplateID: templateID, Recipients: []Recipient{{Mobile: mobile, Variables: variables}}}
}

// Validate checks the SMS before it is sent. An SMS without recipients is
// valid, as a notification's is: the channel adds the notifiable's number.
func (s SMS) Validate() error {
	var errs []error
	if s.TemplateID == "" {
		errs = append(errs, errors.New("msg91: an SMS needs a template ID"))
	}
	for _, r := range s.Recipients {
		// A notification's recipient has no number yet: the channel adds it.
		if n := len(Digits(r.Mobile)); r.Mobile != "" && (n < 10 || n > 15) {
			errs = append(errs, fmt.Errorf("msg91: the phone number %q isn't valid", r.Mobile))
		}
		if _, ok := r.Variables["mobiles"]; ok {
			errs = append(errs, errors.New(`msg91: "mobiles" is the recipient's number, not a variable`))
		}
	}

	return errors.Join(errs...)
}

// SMSSent is an SMS MSG91 accepted.
type SMSSent struct {
	// RequestID is MSG91's ID of the request, for delivery reports.
	RequestID string
}

// SendSMS sends s. It returns once MSG91 accepts it; delivery is reported in
// the MSG91 dashboard and its delivery webhooks.
func SendSMS(ctx context.Context, s SMS) (SMSSent, error) {
	const op = "send SMS"
	m := From(ctx)
	if err := s.Validate(); err != nil {
		return SMSSent{}, &Error{Op: op, Kind: KindInvalidRequest, Message: err.Error(), Err: err}
	}
	if len(s.Recipients) == 0 {
		return SMSSent{}, invalid(op, "an SMS needs a recipient")
	}
	for _, r := range s.Recipients {
		if r.Mobile == "" {
			return SMSSent{}, invalid(op, "each recipient of an SMS needs a number")
		}
	}
	recipients := make([]any, len(s.Recipients))
	for i, r := range s.Recipients {
		recipient := map[string]any{"mobiles": m.Mobile(r.Mobile)}
		for k, v := range r.Variables {
			recipient[k] = v
		}
		recipients[i] = recipient
	}
	if s.Sender == "" {
		s.Sender = m.cfg.Sender
	}

	if m.fake != nil {
		return m.fake.sendSMS(s, recipients)
	}

	body := map[string]any{"template_id": s.TemplateID, "recipients": recipients}
	if s.Sender != "" {
		body["sender"] = s.Sender
	}
	if s.ShortURL {
		body["short_url"] = "1"
	}

	data, err := m.do(ctx, call{op: op, method: "POST", path: "/flow", json: body})
	if err != nil {
		slog.ErrorContext(ctx, "MSG91 SMS failed", "template_id", s.TemplateID, "recipients", len(recipients), "error", err.Error())

		return SMSSent{}, err
	}
	slog.InfoContext(ctx, "MSG91 SMS sent", "template_id", s.TemplateID, "recipients", len(recipients))

	return SMSSent{RequestID: requestID(data)}, nil
}

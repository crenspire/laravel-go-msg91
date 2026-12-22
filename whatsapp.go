package msg91

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
)

// WhatsApp is a WhatsApp template message sent through MSG91's integrated
// number. Its body variables fill the template's {{1}}, {{2}}, and so on:
//
//	msg91.WhatsApp{Template: "order_shipped", To: []string{"+919876543210"}, Body: []string{"Taylor", "#1234"}}
//
// A WhatsApp encodes to JSON and back, so it can be queued.
type WhatsApp struct {
	// Template is the approved template's name.
	Template string `json:"template"`
	// Language is the template's language code, or "" for en.
	Language string `json:"language,omitempty"`
	// To are the numbers to send to.
	To []string `json:"to"`
	// Body fills the body's variables, in order.
	Body []string `json:"body,omitempty"`
	// Header fills the header: a text variable, or, with HeaderType image,
	// video, or document, the media's HTTPS link.
	Header string `json:"header,omitempty"`
	// HeaderType is text, image, video, or document; "" is text.
	HeaderType string `json:"header_type,omitempty"`
	// HeaderFilename is a document header's file name.
	HeaderFilename string `json:"header_filename,omitempty"`
	// Buttons fill dynamic URL buttons' variables, by button index.
	Buttons map[int]string `json:"buttons,omitempty"`
	// Components are more of MSG91's components as they are, such as
	// {"button_1": {"subtype": "url", "type": "text", "value": "..."}}; they
	// override the ones built from the fields above.
	Components map[string]any `json:"components,omitempty"`
	// Number is the integrated number that sends it, or "" for
	// MSG91_WHATSAPP_NUMBER.
	Number string `json:"number,omitempty"`
	// Namespace is the templates' namespace, or "" for
	// MSG91_WHATSAPP_NAMESPACE.
	Namespace string `json:"namespace,omitempty"`
}

// Validate checks the message before it is sent. A message without
// recipients is valid, as a notification's is: the channel adds the
// notifiable's number.
func (w WhatsApp) Validate() error {
	var errs []error
	if w.Template == "" {
		errs = append(errs, errors.New("msg91: a WhatsApp message needs a template"))
	}
	for _, to := range w.To {
		if n := len(Digits(to)); n < 10 || n > 15 {
			errs = append(errs, fmt.Errorf("msg91: the phone number %q isn't valid", to))
		}
	}
	switch w.HeaderType {
	case "", "text", "image", "video", "document":
	default:
		errs = append(errs, fmt.Errorf("msg91: a header is text, image, video, or document, not %q", w.HeaderType))
	}

	return errors.Join(errs...)
}

// components returns MSG91's components of the message.
func (w WhatsApp) components() map[string]any {
	components := map[string]any{}
	if w.Header != "" {
		switch w.HeaderType {
		case "", "text":
			components["header_1"] = map[string]any{"type": "text", "value": w.Header}
		default:
			header := map[string]any{"type": w.HeaderType, "value": w.Header}
			if w.HeaderFilename != "" {
				header["filename"] = w.HeaderFilename
			}
			components["header_1"] = header
		}
	}
	for i, value := range w.Body {
		components[fmt.Sprintf("body_%d", i+1)] = map[string]any{"type": "text", "value": value}
	}
	for index, value := range w.Buttons {
		components[fmt.Sprintf("button_%d", index+1)] = map[string]any{"subtype": "url", "type": "text", "value": value}
	}
	for k, v := range w.Components {
		components[k] = v
	}

	return components
}

// WhatsAppSent is a WhatsApp message MSG91 accepted.
type WhatsAppSent struct {
	// RequestID is MSG91's ID of the request.
	RequestID string
}

// SendWhatsApp sends a WhatsApp template through MSG91.
func SendWhatsApp(ctx context.Context, w WhatsApp) (WhatsAppSent, error) {
	const op = "send WhatsApp message"
	m := From(ctx)
	if err := w.Validate(); err != nil {
		return WhatsAppSent{}, &Error{Op: op, Kind: KindInvalidRequest, Message: err.Error(), Err: err}
	}
	if len(w.To) == 0 {
		return WhatsAppSent{}, invalid(op, "a WhatsApp message needs a recipient")
	}
	number := Digits(cmpOr(w.Number, m.cfg.WhatsAppNumber))
	if number == "" {
		return WhatsAppSent{}, invalid(op, "no integrated WhatsApp number is configured: set MSG91_WHATSAPP_NUMBER")
	}
	to := make([]string, len(w.To))
	for i, phone := range w.To {
		to[i] = m.Mobile(phone)
	}

	if m.fake != nil {
		return m.fake.sendWhatsApp(w, to)
	}

	template := map[string]any{
		"name":     w.Template,
		"language": map[string]any{"code": cmpOr(w.Language, "en"), "policy": "deterministic"},
		"to_and_components": []any{map[string]any{
			"to":         to,
			"components": w.components(),
		}},
	}
	if namespace := cmpOr(w.Namespace, m.cfg.WhatsAppNamespace); namespace != "" {
		template["namespace"] = namespace
	}
	body := map[string]any{
		"integrated_number": number,
		"content_type":      "template",
		"payload": map[string]any{
			"messaging_product": "whatsapp",
			"type":              "template",
			"template":          template,
		},
	}

	data, err := m.do(ctx, call{op: op, method: "POST", path: "/whatsapp/whatsapp-outbound-message/bulk/", json: body})
	if err != nil {
		slog.ErrorContext(ctx, "MSG91 WhatsApp message failed", "template", w.Template, "error", err.Error())

		return WhatsAppSent{}, err
	}

	return WhatsAppSent{RequestID: requestID(data)}, nil
}

// SendWhatsAppText sends a free-form text from the integrated number. Like
// any free-form WhatsApp message, it reaches only users who messaged the
// number in the last 24 hours.
func SendWhatsAppText(ctx context.Context, to, text string) (WhatsAppSent, error) {
	const op = "send WhatsApp text"
	m := From(ctx)
	mobile := m.Mobile(to)
	if !validMobile(mobile) {
		return WhatsAppSent{}, invalid(op, "the phone number %q isn't valid", to)
	}
	if strings.TrimSpace(text) == "" || len([]rune(text)) > 4096 {
		return WhatsAppSent{}, invalid(op, "a text has 1 to 4,096 characters")
	}
	number := Digits(m.cfg.WhatsAppNumber)
	if number == "" {
		return WhatsAppSent{}, invalid(op, "no integrated WhatsApp number is configured: set MSG91_WHATSAPP_NUMBER")
	}
	if m.fake != nil {
		return m.fake.sendWhatsAppText(mobile, text), nil
	}

	// This endpoint takes its fields as query parameters, not a JSON body.
	data, err := m.do(ctx, call{op: op, method: "POST", path: "/whatsapp/whatsapp-outbound-message/", query: url.Values{
		"integrated_number": {number},
		"recipient_number":  {mobile},
		"content_type":      {"text"},
		"text":              {text},
	}})
	if err != nil {
		return WhatsAppSent{}, err
	}

	return WhatsAppSent{RequestID: requestID(data)}, nil
}

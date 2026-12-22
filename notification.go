package msg91

import (
	"context"

	"go.laravel.com/notification"
)

// PhoneNotifiable receives MSG91 SMS and WhatsApp notifications at a phone
// number. One whose Msg91Number returns "" doesn't receive them.
//
//	func (u User) Msg91Number() string { return u.Phone }
type PhoneNotifiable interface {
	Msg91Number() string
}

// EmailNotifiable receives MSG91 email notifications. One whose Msg91Email
// returns "" doesn't receive them.
type EmailNotifiable interface {
	Msg91Email() string
}

// SMSChannel sends a notification's msg91.SMS to the notifiable's number,
// unless the SMS names its recipients:
//
//	func (n OrderShipped) Messages(user *models.User) (notification.Messages, error) {
//		return notification.Messages{Channels: []any{
//			msg91.SMS{TemplateID: "6500...", Recipients: []msg91.Recipient{{Variables: map[string]string{"order": n.Order.Number}}}},
//		}}, nil
//	}
//
// A recipient without a number gets the notifiable's.
var SMSChannel = notification.NewChannel("msg91_sms", PhoneNotifiable.Msg91Number, func(ctx context.Context, number string, s SMS) error {
	if len(s.Recipients) == 0 {
		s.Recipients = []Recipient{{}}
	}
	for i := range s.Recipients {
		if s.Recipients[i].Mobile == "" {
			s.Recipients[i].Mobile = number
		}
	}
	_, err := SendSMS(ctx, s)

	return err
})

// WhatsAppChannel sends a notification's msg91.WhatsApp to the notifiable's
// number, unless the message names its recipients.
var WhatsAppChannel = notification.NewChannel("msg91_whatsapp", PhoneNotifiable.Msg91Number, func(ctx context.Context, number string, w WhatsApp) error {
	if len(w.To) == 0 {
		w.To = []string{number}
	}
	_, err := SendWhatsApp(ctx, w)

	return err
})

// EmailChannel sends a notification's msg91.Email to the notifiable's
// address, unless the email names its recipients.
var EmailChannel = notification.NewChannel("msg91_email", EmailNotifiable.Msg91Email, func(ctx context.Context, address string, e Email) error {
	if len(e.To) == 0 {
		e.To = []Address{{Email: address}}
	}
	_, err := SendEmail(ctx, e)

	return err
})

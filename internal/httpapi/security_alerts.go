package httpapi

import (
	"context"
	"strings"
	"time"

	"github.com/WishingSkin/WishingSkin/internal/mailer"
)

type notificationMailSender interface {
	SendNotification(ctx context.Context, to, title, body, link string) error
}

// deliverSecurityAlertEmail dispatches critical account security notices independently
// of NotificationEmailEnabled so old email addresses and password holders are always alerted
// when site mail delivery is available.
func (a *Server) deliverSecurityAlertEmail(targetEmail, title, body, link string) {
	targetEmail = strings.TrimSpace(targetEmail)
	if targetEmail == "" {
		return
	}
	fullLink := ""
	if link != "" {
		fullLink = a.cfg.PublicURL + link
	}
	if a.cfg.MailSender != nil {
		_, isSMTP := a.cfg.MailSender.(*mailer.SMTP)
		_, isSite := a.cfg.MailSender.(siteMailSender)
		if !isSMTP && !isSite {
			if notifier, ok := a.cfg.MailSender.(notificationMailSender); ok {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				_ = notifier.SendNotification(ctx, targetEmail, title, body, fullLink)
				return
			}
		}
	}
	a.ops.jobs.Add(1)
	go func() {
		defer a.ops.jobs.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		select {
		case a.mailSlots <- struct{}{}:
			defer func() { <-a.mailSlots }()
		case <-ctx.Done():
			return
		}
		services, err := a.services(ctx)
		if err != nil || services.Mail == nil {
			return
		}
		if notifier, ok := services.Mail.(notificationMailSender); ok {
			_ = notifier.SendNotification(ctx, targetEmail, title, body, fullLink)
		}
	}()
}

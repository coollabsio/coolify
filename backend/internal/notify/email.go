package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/live"
	"app/internal/outbound"
)

// sendPersonal is TransactionalEmailChannel: an email to one user through the settings of the instance.
func (n *Notification) sendPersonal(ctx context.Context, d *live.Deps) error {
	settings, err := Settings(ctx, d)
	if err != nil || Provider(settings.ResendEnabled, settings.SMTPEnabled) == "" && !n.requiresProvider {
		return err
	}
	return SendInstance(ctx, d, settings, n.mail, false, n.personal, "")
}

// sendEmail is EmailChannel::send().
func (n *Notification) sendEmail(ctx context.Context, d *live.Deps, name string, team int64) error {
	own, err := load(ctx, d, "email_notification_settings", "team_id=$1", team)
	if err != nil {
		return err
	}
	if own == nil {
		return live.ErrMissingModel
	}
	settings, isOwn := ofTeam(own), true
	if n.transactional || apiwrite.Bool(own.Get("use_instance_email_settings")) {
		instance, err := Settings(ctx, d)
		if err != nil {
			return err
		}
		settings, isOwn = ofInstance(d.Write.Crypt, instance), false
	}
	asNotification := !isOwn && !n.transactional
	if !isOwn && n.asNotification != nil {
		asNotification = *n.asNotification
	}

	type group struct {
		to   []string
		mail Mail
	}
	groups := [2]group{{mail: n.mail}}
	if n.recipient != "" {
		groups[0].to = []string{n.recipient}
	} else {
		ability := n.ability
		if ability == "" {
			ability = "view"
		}
		if groups[0].to, err = n.recipients(ctx, d, team, ability); err != nil {
			return err
		}
		if n.reduced != nil {
			viewers, err := n.recipients(ctx, d, team, "view")
			if err != nil {
				return err
			}
			groups[1] = group{slices.DeleteFunc(viewers, func(email string) bool { return slices.Contains(groups[0].to, email) }), *n.reduced}
		}
	}
	if len(groups[0].to) == 0 && len(groups[1].to) == 0 {
		if n.about != nil {
			return nil // No member may see the record.
		}
		return errors.New("No email recipients found")
	}

	// A failure of the settings of the team counts. It is not retried, because a retry fails again.
	counts := isOwn && !n.test
	for i, group := range groups {
		if len(group.to) == 0 {
			continue
		}
		// A retry does not send the email again to a group that already got it.
		sent := fmt.Sprintf("%semail-notification-sent:%s:%d", d.CachePrefix, live.ID(ctx), i)
		if n, err := d.Redis.Exists(ctx, sent).Result(); err != nil {
			return err
		} else if n > 0 {
			continue
		}
		switch settings.provider {
		case "resend":
			if done, err := n.resend(ctx, d, name, own, settings, asNotification, counts, group.to, group.mail); done || err != nil {
				return err
			}
		case "smtp":
			if done, err := n.smtp(ctx, d, settings, asNotification, isOwn, counts, group.to, group.mail); done || err != nil {
				return err
			}
		}
		if err := d.Redis.Set(ctx, sent, 1, 24*time.Hour).Err(); err != nil {
			return err
		}
	}
	if counts {
		return RecordSuccess(ctx, d, "email", own.ID())
	}
	return nil
}

// resend sends the email with the Resend API. done means that the failure is recorded and the job ends.
func (n *Notification) resend(ctx context.Context, d *live.Deps, name string, own *apiwrite.Record, settings mailSettings, asNotification, counts bool, to []string, mail Mail) (done bool, err error) {
	from, err := sender(settings, asNotification)
	if err != nil {
		return false, err
	}
	recipients := []any{}
	for _, email := range to {
		recipients = append(recipients, email)
	}
	content, err := sendResend(ctx, d, settings.resendKey, apiwrite.M("from", from.String(), "to", recipients, "subject", mail.Subject, "html", mail.HTML))
	if transport := (errTransport{}); errors.As(err, &transport) {
		Internal(ctx, d, "Resend Transport Error: "+redact(transport.Error()))
		return false, errors.New("Unable to connect to Resend API. Please check your internet connection and try again.")
	}
	failed := &ResendError{}
	if err != nil && !errors.As(err, &failed) {
		return false, err
	}
	if err == nil {
		if apiwrite.String(content.Get("id")) != "" {
			return false, nil
		}
		if failed = resendError(content); content.Get("message") == nil {
			failed.Message = "Resend did not accept the email."
		}
	}

	status, kind := failed.Status, failed.Name
	var text string
	switch {
	case kind == "restricted_api_key", status == 401 && kind == "":
		text = "Your Resend API key has restricted permissions. Please use an API key with Full Access permissions."
	case status == 401, status == 403 && kind != "validation_error":
		text = "Invalid Resend API key. Please verify your API key in the Resend dashboard and update it in settings."
	case status == 400, status == 422, kind == "validation_error":
		text = "Email validation failed: " + failed.Message
	case status == 429 && (kind == "" || kind == "rate_limit_exceeded"):
		text = "Resend rate limit exceeded. Please try again in a few minutes."
	default:
		text = "Failed to send email via Resend: " + failed.Message
	}
	if counts {
		switch status {
		case 401, 403:
			return true, RecordFailure(ctx, d, "email", settings.id, text)
		case 400, 422:
			log.Printf("notify: Resend rejected the email of team %d", own.ID())
			return true, nil
		}
		return false, errors.New(text)
	}
	dump, err := settingsJSON(own)
	if err != nil {
		return false, err
	}
	Internal(ctx, d, fmt.Sprintf("Resend Error\nStatus Code: %d\nMessage: %s\nNotification: %s\nEmail Settings:\n%s", status, redact(failed.Message), namespace+name, dump))
	return false, errors.New(text)
}

// smtp sends the email to the SMTP server. done means that the failure is recorded and the job ends.
func (n *Notification) smtp(ctx context.Context, d *live.Deps, settings mailSettings, asNotification, isOwn, counts bool, to []string, mail Mail) (done bool, err error) {
	connect := ""
	if isOwn {
		address, status := d.HTTP.SMTPAddress(ctx, settings.host)
		switch status {
		case outbound.HostAllowed:
			connect = address
		case outbound.HostUnresolved:
			return false, errors.New("The SMTP host could not be resolved.")
		default:
			reason := "The SMTP host is not allowed: it points to a local or private address."
			if status == outbound.HostInvalid {
				reason = "The SMTP host is not a valid hostname or IP address."
			}
			if !counts {
				return false, errors.New(reason)
			}
			return true, RecordFailure(ctx, d, "email", settings.id, reason)
		}
	}
	from, err := sender(settings, asNotification)
	if err != nil {
		return false, err
	}
	err = sendSMTP(ctx, settings, connect, envelope{from: from, to: to, mail: mail, now: d.Now()})
	refused := &SMTPError{}
	if counts && errors.As(err, &refused) && (refused.Code == 530 || refused.Code == 535) {
		return true, RecordFailure(ctx, d, "email", settings.id, "SMTP authentication failed. Please verify the SMTP username and password.")
	}
	return false, err
}

// settingsJSON is json_encode() of the email settings without its hidden columns.
func settingsJSON(settings *apiwrite.Record) (string, error) {
	shown := apiwrite.M()
	for _, field := range settings.Fields() {
		if !slices.Contains(settings.Model.Hidden, field) {
			shown.Set(field, settings.Get(field))
		}
	}
	raw, err := apiwrite.Encode(shown)
	if err != nil {
		return "", err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, raw, "", "    "); err != nil {
		return "", err
	}
	return strings.ReplaceAll(out.String(), `\/`, "/"), nil
}

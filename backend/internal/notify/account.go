package notify

import (
	"errors"
	"net/url"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/handoff"
	"app/models"
)

func init() {
	class("ApiTokenExpiringNotification", tokenExpiring)
	class("ApiTokenFailingNotification", tokenFailing)
	class("ScheduledJobRecovered", jobRecovered)
	class("SslExpirationNotification", certificatesRenewed)
	class("Test", testMessage)
	class(`Internal\GeneralNotification`, general)
	class(`TransactionalEmails\EmailChangeVerification`, emailChange)
	class(`TransactionalEmails\InvitationLink`, invitation)
	class(`TransactionalEmails\ResetPassword`, resetPassword)
	class(`TransactionalEmails\Test`, testEmail)
}

// stamp is a time column as Y-m-d H:i:s, or empty.
func stamp(at *time.Time) string {
	if at == nil {
		return ""
	}
	return at.Format(time.DateTime)
}

func tokenExpiring(b *builder) *Notification {
	token := arg[models.PersonalAccessToken](b, "token")
	name, expires, url := token.Name, stamp(token.ExpiresAt), b.base+"/security/api-tokens"
	const advice = "Rotate this token before it expires to avoid API outages."
	n := &Notification{event: "api_token_expiring"}
	n.alert(DiscordWarning, "🔑 API token expiring soon", sprint("API token **%s** expires on %s.\n\n**Action Required:** %s", name, expires, advice),
		"🔑 API token expiring soon", sprint("API token *%s* expires on %s.\n\n*Action Required:* %s\n\nManage tokens: %s", name, expires, advice, url))
	n.field("Manage tokens", "[Open API Tokens]("+url+")")
	n.telegram = sprint("Coolify: API token '%s' expires on %s.\n\nAction Required: %s", name, expires, advice)
	n.cards("API token expiring soon", "warning", sprint("API token <b>%s</b> expires on %s.<br/><br/><b>Action Required:</b> %s", name, expires, advice),
		sprint("API token %s expires on %s.\n\nAction Required: %s", name, expires, advice), link("Manage API tokens", url))
	n.webhook = apiwrite.M("success", false, "message", sprint("API token '%s' expires on %s. %s", name, expires, advice), "event", "api_token_expiring",
		"token_name", name, "expires_at", expires, "url", url)
	n.mail = email(sprint("Coolify: API token '%s' expires on %s", name, expires), "api-token-expiring", "tokenName", name, "expiresAt", expires, "manageUrl", url)
	return n
}

func tokenFailing(b *builder) *Notification {
	name, last, url := arg[models.PersonalAccessToken](b, "token").Name, b.text("lastRequest"), b.base+"/security/api-tokens"
	var failed int64
	b.read("failedRequests", &failed)
	summary := sprint("API token '%s' sent %d failed requests in one minute. Coolify now answers its requests with 429 (Too Many Requests) until the failures stop.", name, failed)
	const action = "Find the client that uses this token and fix its requests, give the token the permissions it needs, or revoke the token."
	const title = "API token sends many failed requests"
	n := &Notification{event: "api_token_failing"}
	n.alert(DiscordWarning, "🔑 "+title, summary+"\n\n**Action Required:** "+action,
		"🔑 "+title, summary+"\n\nLast failed request: "+last+"\n\n*Action Required:* "+action+"\n\nManage tokens: "+url)
	n.field("Last failed request", last)
	n.field("Manage tokens", "[Open API Tokens]("+url+")")
	plain := summary + "\n\nLast failed request: " + last + "\n\nAction Required: " + action
	n.telegram = "Coolify: " + plain
	n.cards(title, "warning", e(summary)+"<br/><br/>Last failed request: "+e(last)+"<br/><br/><b>Action Required:</b> "+e(action), plain, link("Manage API tokens", url))
	n.webhook = apiwrite.M("success", false, "message", summary, "event", "api_token_failing", "token_name", name, "failed_requests", failed, "last_request", last, "url", url)
	n.mail = email(sprint("Coolify: API token '%s' sends many failed requests", name), "api-token-failing", "summary", summary, "action", action, "lastRequest", last, "manageUrl", url)
	return n
}

func jobRecovered(b *builder) *Notification {
	const text = "The last run succeeded after failed runs."
	title, url := b.text("title"), b.text("url")
	n := &Notification{event: b.text("failureEvent"), about: b.subject("resource")}
	slack := text
	if url != "" {
		slack += "\n\n*Link:* " + url
	}
	n.alert(DiscordSuccess, ":white_check_mark: "+title, text, title, slack)
	if url != "" {
		n.field("Link", "[Open in Coolify]("+url+")")
	}
	n.cards(title, "success", text, text, links("Open in Coolify", url)...)
	n.telegram, n.buttons = "Coolify: "+title+"\n\n"+text, nil
	n.webhook = apiwrite.M("success", true, "message", title, "event", b.text("webhookEvent"))
	if raw, found := b.args["webhookData"]; found {
		data, err := apiwrite.Decode(raw)
		check(err)
		if extra, ok := data.(*apiwrite.Map); ok {
			for _, key := range extra.Keys() {
				if value := extra.Get(key); value != nil {
					n.webhook.Set(key, value)
				}
			}
		}
	}
	if _, given := b.args["url"]; given && string(b.args["url"]) != "null" {
		n.webhook.Set("url", url)
	}
	n.mail = email("Coolify: "+title, "scheduled-job-recovered", "title", title, "url", url)
	return n
}

type namedURL struct{ Name, URL string }

func certificatesRenewed(b *builder) *Notification {
	var refs []handoff.ModelRef
	b.read("resources", &refs)
	var names []string
	var urls []namedURL
	index := map[string]int{}
	for _, ref := range refs {
		s := b.place(b.ref(ref))
		name := s.Text("name")
		names = append(names, name)
		page := "/database/"
		if ref.Model == "NodeWorkload" || strings.HasSuffix(ref.Model, `\NodeWorkload`) {
			page = "/cluster-application/"
		}
		at := namedURL{name, s.environmentURL(b.base) + page + s.id()}
		// Two resources with one name share a link, because PHP uses the name as the key.
		if i, found := index[name]; found {
			urls[i] = at
			continue
		}
		index[name] = len(urls)
		urls = append(urls, at)
	}
	all := strings.Join(names, ", ")
	const (
		short = "These resources need to be redeployed manually"
		long  = short + " for the new SSL certificates to take effect."
	)
	n := &Notification{event: "ssl_certificate_renewal", about: &subject{Record: b.notified}}
	slack := "SSL certificates have been renewed for: " + all + "\n\n**Action Required:** " + long
	if len(urls) > 0 {
		slack += "\n\n**Resource URLs:**\n"
	}
	webhookURLs, webhookNames, buttons := apiwrite.M(), []any{}, []Button{}
	for _, at := range urls {
		slack += "• " + at.Name + ": " + at.URL + "\n"
		buttons = append(buttons, link("View "+at.Name, at.URL))
		webhookURLs.Set(at.Name, at.URL)
	}
	for _, name := range names {
		webhookNames = append(webhookNames, name)
	}
	n.alert(DiscordWarning, "🔒 SSL Certificates Renewed", "SSL certificates have been renewed for: "+all+".\n\n**Action Required:** "+short+".", "🔒 SSL Certificates Renewed", slack)
	for _, at := range urls {
		n.field(at.Name, "[View Resource]("+at.URL+")")
	}
	n.telegram = "Coolify: SSL certificates have been renewed for: " + all + ".\n\nAction Required: " + long
	n.cards("SSL Certificates Renewed", "warning", "SSL certificates have been renewed for: "+all+"<br/><br/><b>Action Required:</b> "+long,
		"SSL certificates have been renewed for: "+all+"\n\nAction Required: "+long, buttons...)
	n.webhook = apiwrite.M("success", false, "message", "SSL certificates have been renewed for: "+all+". "+long, "event", "ssl_certificate_renewal",
		"resources", webhookNames, "urls", webhookURLs, "url", b.base)
	n.mail = email("Coolify: [Action Required] SSL Certificates Renewed - Manual Redeployment Needed", "ssl-certificate-renewed", "resources", names, "urls", urls)
	n.mail.HTML += " \n" // The view of this email has a space after its last tag.
	return n
}

func testMessage(b *builder) *Notification {
	n := &Notification{event: "test", only: b.text("channel"), test: true, recipient: b.text("emails")}
	text := func(channel string) string { return "This is a test " + channel + " notification from Coolify." }
	n.alert(DiscordSuccess, ":white_check_mark: Test Success", text("Discord")+" :cross_mark: :warning: :information_source:", "Test Slack Notification", text("Slack"))
	n.slack.Color = SlackInfo
	n.discord.Critical = b.flag("ping", false)
	n.field("Dashboard", "[Link]("+b.base+")", true)
	n.telegram = "Coolify: " + text("Telegram")
	button := link("Go to your dashboard", b.base)
	n.pushover = Card{Title: "Test Pushover Notification", Message: text("Pushover"), Buttons: []Button{button}}
	n.ntfy = Card{Title: "Test Ntfy Notification", Message: text("Ntfy"), Buttons: []Button{button}}
	n.gotify = Card{Title: "Test Gotify Notification", Message: text("Gotify"), Buttons: []Button{button}}
	n.buttons = []Button{button}
	if config.Get().Local() {
		n.buttons = []Button{link("Go to your dashboard", "https://staging-but-dev.coolify.io")}
	}
	n.webhook = apiwrite.M("success", true, "message", text("webhook"), "event", "test", "url", b.base)
	n.mail = email("Coolify: Test Email", "test")
	return n
}

func general(b *builder) *Notification {
	message := b.text("message")
	n := &Notification{event: "general"}
	success := b.flag("success", true)
	title, color, level := "General Notification", DiscordInfo, "info"
	if !success {
		title, color, level = "Action required", DiscordError, "error"
	}
	n.alert(color, "Coolify: "+title, message, "Coolify: "+title, message)
	n.cards(title, level, message, message)
	n.telegram = message
	n.webhook = apiwrite.M("success", success, "message", message, "event", "general", "url", b.base)
	return n
}

func testEmail(b *builder) *Notification {
	n := &Notification{only: "email", test: true, recipient: b.text("emails"), transactional: b.flag("isTransactionalEmail", true)}
	if as := false; b.read("usesNotificationSender", &as) {
		n.asNotification = &as
	}
	n.mail = email("Coolify: Test Email", "test")
	return n
}

var errGone = errors.New("the invitation or its team is gone")

func emailChange(b *builder) *Notification {
	address := b.text("newEmail")
	n := &Notification{personal: address}
	if address == "" || address == "0" {
		n.personal = b.notified.Text("email")
	}
	n.mail = email("Coolify: Verify Your New Email Address", "email-change-verification", "newEmail", address, "verificationCode", b.text("verificationCode"), "expiryMinutes", 10)
	return n
}

func invitation(b *builder) *Notification {
	user := arg[models.User](b, "user")
	n := &Notification{personal: b.notified.Text("email")}
	invited := first[models.TeamInvitation](b, "email=$1", user.Email)
	if invited == nil {
		check(errGone)
	}
	team := first[models.Team](b, "id=$1", invited.TeamID)
	if team == nil {
		check(errGone)
	}
	n.mail = email("Coolify: Invitation for "+team.Name, "invitation-link", "team", markdownEscape(team.Name), "app", AppName(), "invitation_link", invited.Link.Text(b.Crypt))
	return n
}

func resetPassword(b *builder) *Notification {
	address := b.notified.Text("email")
	n := &Notification{personal: address, requiresProvider: true}
	n.mail = ResetPassword(b.base, address, b.text("token"))
	return n
}

// ResetPassword is the email with the link to the page that sets a new password.
func ResetPassword(base, address, token string) Mail {
	page := strings.TrimRight(base, "/") + "/reset-password/" + url.PathEscape(token) + "?email=" + url.QueryEscape(address)
	return email("Coolify: Reset Password", "reset-password", "url", page, "count", 10)
}

// VerifyEmail is the email of User::sendVerificationEmail().
func VerifyEmail(link string) Mail {
	return email("Coolify: Verify your email.", "email-verification", "url", link)
}

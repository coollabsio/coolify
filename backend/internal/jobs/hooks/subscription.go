package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/notify"
	"app/internal/serverstate"
	"app/internal/stripe"
	"app/internal/throttle"
)

func init() {
	backoff := []time.Duration{10 * time.Second, 30 * time.Second, time.Minute}
	live.Register("VerifyStripeSubscriptionStatusJob", verifySubscription, live.Options{Tries: 3, Backoff: backoff})
	live.Register("SubscriptionInvoiceFailedJob", invoiceFailed)
	live.Register("SubscriptionCheckoutReminderJob", remindCheckout)
	live.Register("UpdateStripeCustomerEmailJob", updateCustomerEmail, live.Options{Tries: 3, Backoff: backoff})
}

const (
	customers     = "customers"
	subscriptions = "subscriptions"
)

// billing changes the subscriptions of teams. Each change is saved at once, as
// in PHP, so a later error does not undo it.
type billing struct {
	*live.Deps
	stripe stripe.Client
}

func billingOf(d *live.Deps) billing { return billing{d, stripe.Client{HTTP: d.HTTP}} }

func (b billing) push(ctx context.Context, class string, delay time.Duration, args handoff.Args) error {
	return b.Queue.Push(ctx, handoff.Job{Class: `App\Jobs\` + class, Args: args, Delay: delay})
}

func (b billing) verify(ctx context.Context, subscription *apiwrite.Record, delay time.Duration) error {
	return b.push(ctx, "VerifyStripeSubscriptionStatusJob", delay, handoff.Args{"subscription": handoff.Model("Subscription", subscription.ID())})
}

// find is the first subscription that matches, or nil.
func (b billing) find(ctx context.Context, where string, args ...any) (found *apiwrite.Record, err error) {
	return b.one(ctx, "subscription", where, args...)
}

func (b billing) one(ctx context.Context, kind, where string, args ...any) (found *apiwrite.Record, err error) {
	err = b.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		found, err = first(u.List(kind, "id", where, args...))
		return err
	})
	return found, err
}

// team is null when the team is gone.
func (b billing) team(ctx context.Context, subscription *apiwrite.Record) (*apiwrite.Record, error) {
	return b.one(ctx, "team", "id=$1", subscription.Raw("team_id"))
}

// update is $subscription->update(). It gives the record its new values.
func (b billing) update(ctx context.Context, subscription *apiwrite.Record, pairs ...any) error {
	return b.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		if err := subscription.Fill(apiwrite.M(pairs...)); err != nil {
			return err
		}
		return u.Save(subscription)
	})
}

// ended is Team::subscriptionEnded(): without another paid subscription the
// servers of the team stop.
func (b billing) ended(ctx context.Context, team int64, subscription *apiwrite.Record) error {
	if err := b.update(ctx, subscription, "stripe_subscription_id", nil, "stripe_cancel_at_period_end", false, "stripe_invoice_paid", false,
		"stripe_trial_already_ended", false, "stripe_past_due", false); err != nil {
		return err
	}
	var servers []*apiwrite.Record
	paying := false
	err := b.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		all, err := u.List("subscription", "id", "team_id=$1", team)
		if err != nil {
			return err
		}
		for _, other := range all {
			paying = paying || apiwrite.Paying(other)
		}
		servers, err = u.List("server", "id", "team_id=$1", team)
		return err
	})
	if err != nil || paying {
		return err
	}
	env := &serverstate.Env{DB: b.DB, Queue: b.Queue, Write: b.Write, Now: b.Now, Remote: b.Remote, Cloud: b.Instance.Cloud}
	const unreachable = `App\Notifications\Server\Unreachable`
	later := b.Now().Add(time.Second) // NotificationThrottle::record() renews each claim.
	for _, server := range servers {
		now := b.Now().UTC().Format(time.DateTime)
		if _, err := b.DB.ExecContext(ctx, "UPDATE server_settings SET is_usable=false,is_reachable=false,updated_at=$2 WHERE server_id=$1", server.ID(), now); err != nil {
			return err
		}
		if err := env.ReachabilityChanged(ctx, server.ID()); err != nil {
			return err
		}
		err := b.Write.InTx(ctx, func(u *apiwrite.Unit) error {
			server, err := u.Load("server", "id=$1", server.ID())
			if err != nil || server == nil {
				return err
			}
			// PHP reads the server again after its first read filled in defaults, so it saves none of them.
			if err := u.Refresh(server); err != nil {
				return err
			}
			if err := server.Set("unreachable_count", int64(3)); err != nil {
				return err
			}
			if err := u.Save(server); err != nil {
				return err
			}
			subject := throttle.Subject{Model: "Server", ID: server.ID()}
			_, err = throttle.Claim(u.Ctx, u.Tx, subject, unreachable, b.Now(), &later)
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func verifySubscription(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		Subscription handoff.ModelRef `json:"subscription"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	b := billingOf(d)
	subscription, err := b.find(ctx, "id=$1", args.Subscription.ID)
	if err != nil {
		return err
	}
	if subscription == nil {
		return live.ErrMissingModel
	}
	if !filled(subscription, "stripe_subscription_id") && filled(subscription, "stripe_customer_id") {
		// Without an answer the job ends below.
		if id := b.current(ctx, subscription.Text("stripe_customer_id")); id != "" {
			if err := b.update(ctx, subscription, "stripe_subscription_id", id); err != nil {
				return err
			}
		}
	}
	if !filled(subscription, "stripe_subscription_id") {
		return nil
	}
	if err := b.adopt(ctx, subscription); err != nil {
		notify.Internal(ctx, d, "VerifyStripeSubscriptionStatusJob failed for subscription ID "+apiwrite.String(subscription.ID())+": "+err.Error())
	}
	return ctx.Err()
}

// current is the running subscription of a customer, or its newest one.
func (b billing) current(ctx context.Context, customer string) string {
	page, err := b.stripe.Do(ctx, "GET", subscriptions, url.Values{"customer": {customer}, "status": {"all"}, "limit": {"10"}})
	if err != nil {
		return ""
	}
	list := stripe.Data(page)
	for _, subscription := range list {
		if status := subscription.Get("status"); status == "active" || status == "past_due" {
			return apiwrite.String(subscription.Get("id"))
		}
	}
	if len(list) == 0 {
		return ""
	}
	return apiwrite.String(list[0].Get("id"))
}

// adopt saves the status that Stripe has.
func (b billing) adopt(ctx context.Context, subscription *apiwrite.Record) error {
	remote, err := b.stripe.Get(ctx, subscriptions, subscription.Text("stripe_subscription_id"))
	if err != nil {
		return err
	}
	switch status := remote.Get("status"); status {
	case "active", "past_due":
		return b.update(ctx, subscription, "stripe_invoice_paid", true, "stripe_past_due", status == "past_due", "stripe_cancel_at_period_end", remote.Get("cancel_at_period_end"))
	case "canceled", "incomplete_expired", "unpaid":
		if err := b.update(ctx, subscription, "stripe_invoice_paid", false, "stripe_past_due", false); err != nil {
			return err
		}
		team, err := b.team(ctx, subscription)
		if err != nil || team == nil {
			return err
		}
		return b.ended(ctx, team.ID(), subscription)
	default:
		notify.Internal(ctx, b.Deps, "Unknown subscription status in VerifyStripeSubscriptionStatusJob: "+apiwrite.String(status)+" for customer: "+subscription.Text("stripe_customer_id"))
	}
	return nil
}

func filled(record *apiwrite.Record, field string) bool { return apiwrite.Bool(record.Raw(field)) }

func invoiceFailed(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		Team handoff.ModelRef `json:"team"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	b := billingOf(d)
	team, err := b.one(ctx, "team", "id=$1", args.Team.ID)
	if err != nil {
		return err
	}
	if team == nil {
		return live.ErrMissingModel
	}
	if err := b.warnUnpaid(ctx, team.ID()); err != nil {
		notify.Internal(ctx, d, "SubscriptionInvoiceFailedJob failed with: "+err.Error())
		return err
	}
	return nil
}

// warnUnpaid sends an email to the admins of the team, unless Stripe has the payment.
func (b billing) warnUnpaid(ctx context.Context, team int64) error {
	subscription, err := b.find(ctx, "team_id=$1", team)
	if err != nil {
		return err
	}
	if subscription != nil && filled(subscription, "stripe_customer_id") && filled(subscription, "stripe_subscription_id") {
		// The email goes out when Stripe does not answer.
		if paid, err := b.paid(ctx, subscription); err == nil && paid {
			return nil
		}
	}
	if subscription == nil || !filled(subscription, "stripe_customer_id") {
		return errors.New(`Attempt to read property "url" on null`)
	}
	portal, err := b.stripe.Do(ctx, "POST", "billing_portal/sessions", url.Values{"customer": {subscription.Text("stripe_customer_id")}, "return_url": {notify.AppURL() + "/subscription"}})
	if err != nil {
		return err
	}
	rows, err := b.DB.QueryContext(ctx, "SELECT u.email FROM users u JOIN team_user m ON m.user_id=u.id WHERE m.team_id=$1 AND m.role IN ('admin','owner') ORDER BY u.id", team)
	if err != nil {
		return err
	}
	defer rows.Close()
	var addresses []string
	for rows.Next() {
		var address string
		if err := rows.Scan(&address); err != nil {
			return err
		}
		addresses = append(addresses, address)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return b.mail(ctx, notify.InvoiceFailed(apiwrite.String(portal.Get("url"))), addresses...)
}

func (b billing) mail(ctx context.Context, mail notify.Mail, addresses ...string) error {
	for _, address := range addresses {
		settings, err := notify.InstanceSettings(ctx, b.Deps)
		if err != nil {
			return err
		}
		if err := notify.SendInstance(ctx, b.Deps, settings, mail, false, address, ""); err != nil {
			return err
		}
	}
	return nil
}

// paid asks Stripe, and saves the payment when the webhook of it did not arrive yet.
func (b billing) paid(ctx context.Context, subscription *apiwrite.Record) (bool, error) {
	id := subscription.Text("stripe_subscription_id")
	remote, err := b.stripe.Get(ctx, subscriptions, id)
	if err != nil {
		return false, err
	}
	if status := remote.Get("status"); status == "active" || status == "trialing" {
		if filled(subscription, "stripe_invoice_paid") {
			return true, nil
		}
		return true, b.update(ctx, subscription, "stripe_invoice_paid", true, "stripe_past_due", false)
	}
	// Only an invoice of this subscription proves payment, not one of an older subscription of the customer.
	page, err := b.stripe.Do(ctx, "GET", "invoices", url.Values{"customer": {subscription.Text("stripe_customer_id")}, "subscription": {id}, "limit": {"3"}})
	if err != nil {
		return false, err
	}
	for _, invoice := range stripe.Data(page) {
		if apiwrite.Bool(invoice.Get("paid")) && apiwrite.Int(invoice.Get("created")) > b.Now().Add(-time.Hour).Unix() {
			return true, b.update(ctx, subscription, "stripe_invoice_paid", true, "stripe_past_due", false)
		}
	}
	return false, nil
}

func remindCheckout(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		User handoff.ModelRef `json:"user"`
		URL  string           `json:"checkoutUrl"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	b := billingOf(d)
	user, err := b.one(ctx, "user", "id=$1", args.User.ID)
	if err != nil {
		return err
	}
	if user == nil {
		return live.ErrMissingModel
	}
	return b.mail(ctx, notify.CheckoutReminder(args.URL), user.Text("email"))
}

func updateCustomerEmail(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		Team handoff.ModelRef `json:"team"`
		User int64            `json:"userId"`
		New  string           `json:"newEmail"`
		Old  string           `json:"oldEmail"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	b := billingOf(d)
	team, err := b.one(ctx, "team", "id=$1", args.Team.ID)
	if err != nil {
		return err
	}
	if team == nil {
		return live.ErrMissingModel
	}
	if !d.Instance.Cloud {
		return nil
	}
	subscription, err := b.find(ctx, "team_id=$1", team.ID())
	if err != nil || subscription == nil {
		return err
	}
	var owner bool
	if err := d.DB.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM team_user WHERE team_id=$1 AND user_id=$2 AND role='owner')", team.ID(), args.User).Scan(&owner); err != nil {
		return err
	}
	if !owner || !filled(subscription, "stripe_customer_id") {
		return nil
	}
	id := subscription.Text("stripe_customer_id")
	customer, err := b.stripe.Get(ctx, customers, id)
	if err != nil {
		return err
	}
	// Another email belongs to another person, who set it at Stripe.
	if apiwrite.Lower(apiwrite.String(customer.Get("email"))) != apiwrite.Lower(args.Old) {
		return nil
	}
	_, err = b.stripe.Update(ctx, customers, id, url.Values{"email": {args.New}})
	return err
}

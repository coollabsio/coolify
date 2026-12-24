package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/notify"
	"app/internal/stripe"
)

func init() { live.Register("StripeProcessJob", processStripe, live.Options{Tries: 3}) }

const (
	minServers, maxServers = 2, 100 // UpdateSubscriptionQuantity
	checkAgain             = 20 * time.Second
)

// errPHP is an \Error of PHP. The job catches only an \Exception, so it runs again.
type errPHP string

func (e errPHP) Error() string { return string(e) }

func processStripe(ctx context.Context, d *live.Deps, raw json.RawMessage) error {
	var args struct {
		Event json.RawMessage `json:"event"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return err
	}
	event, err := apiwrite.Decode(args.Event)
	if err != nil {
		return err
	}
	e := stripeEvent{billing: billingOf(d), kind: apiwrite.String(member(event, "type")), data: member(event, "data", "object")}
	err = e.handle(ctx)
	var uncaught errPHP
	if errors.As(err, &uncaught) || ctx.Err() != nil {
		return err
	}
	if err != nil {
		notify.Internal(ctx, d, "StripeProcessJob error: "+err.Error())
	}
	return nil
}

type stripeEvent struct {
	billing
	kind string
	data any
}

// get is data_get() with list indexes.
func (e stripeEvent) get(path string) any {
	value := e.data
	for name := range strings.SplitSeq(path, ".") {
		if list, ok := value.([]any); ok {
			i, err := strconv.Atoi(name)
			if err != nil || i < 0 || i >= len(list) {
				return nil
			}
			value = list[i]
			continue
		}
		value = member(value, name)
	}
	return value
}

func (e stripeEvent) text(path string) string { return apiwrite.String(e.get(path)) }

func (e stripeEvent) handle(ctx context.Context) error {
	switch e.kind {
	case "radar.early_fraud_warning.created":
		return e.fraudWarning(ctx)
	case "checkout.session.completed":
		return e.checkoutCompleted(ctx)
	case "checkout.session.expired":
		return e.checkoutExpired(ctx)
	case "invoice.paid":
		return e.invoicePaid(ctx)
	case "invoice.payment_failed":
		return e.invoiceFailed(ctx)
	case "payment_intent.payment_failed":
		return nil
	case "customer.subscription.created":
		return e.subscriptionCreated(ctx)
	case "customer.subscription.updated":
		return e.subscriptionUpdated(ctx)
	case "customer.subscription.deleted":
		return e.subscriptionDeleted(ctx)
	}
	return errors.New("Unhandled event type: " + e.kind)
}

// ofCustomer is the first subscription of the Stripe customer of the event. Like
// PHP, a missing customer finds a subscription without a customer.
func (e stripeEvent) ofCustomer(ctx context.Context) (*apiwrite.Record, error) {
	return e.find(ctx, "stripe_customer_id IS NOT DISTINCT FROM $1", e.get("customer"))
}

// excluded reports a plan that Coolify does not manage.
func excluded(plan any) bool {
	id := apiwrite.String(plan)
	return id != "" && strings.Contains(os.Getenv("STRIPE_EXCLUDED_PLANS"), id)
}

// admin finds a member of a team. The error tells that the member is not an admin.
func (e stripeEvent) admin(ctx context.Context, teamID, userID any, more string) (team *apiwrite.Record, err error) {
	id, err := strconv.ParseInt(apiwrite.String(teamID), 10, 64)
	if err != nil {
		return nil, errors.New("invalid team ID in a Stripe event")
	}
	if team, err = e.one(ctx, "team", "id=$1", id); err != nil {
		return nil, err
	}
	if team == nil {
		return nil, errors.New(`Attempt to read property "members" on null`)
	}
	role, err := e.role(ctx, team.ID(), apiwrite.String(userID))
	switch {
	case err != nil:
		return nil, err
	case role == "":
		return nil, errPHP("Call to a member function isAdmin() on null")
	case role != "admin" && role != "owner":
		return nil, fmt.Errorf("User %s is not an admin or owner of team %d, customerid: %s%s.", apiwrite.String(userID), team.ID(), e.text("customer"), more)
	}
	return team, nil
}

// role is empty for a user who is not a member.
func (e stripeEvent) role(ctx context.Context, team int64, user string) (role string, err error) {
	id, err := strconv.ParseInt(user, 10, 64)
	if err != nil {
		return "", nil
	}
	err = e.DB.QueryRowContext(ctx, "SELECT COALESCE((SELECT role FROM team_user WHERE team_id=$1 AND user_id=$2 ORDER BY id LIMIT 1),'')", team, id).Scan(&role)
	return role, err
}

// store creates the subscription of a team, or changes it when update is set.
func (e stripeEvent) store(ctx context.Context, team int64, update bool, pairs ...any) (subscription *apiwrite.Record, err error) {
	err = e.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		if subscription, err = first(u.List("subscription", "id", "team_id=$1", team)); err != nil {
			return err
		}
		values := apiwrite.M(pairs...)
		switch {
		case subscription == nil:
			values.Set("team_id", team)
			subscription, err = u.Create("subscription", values)
			return err
		case !update:
			return nil
		}
		if err := subscription.Fill(values); err != nil {
			return err
		}
		return u.Save(subscription)
	})
	return subscription, err
}

// Only the subscription checkout of CreateCheckoutSession has this reference. For
// other products of the Stripe account the payer can choose the reference.
var checkoutReference = regexp.MustCompile(`\A[0-9]+:[0-9]+\z`)

func (e stripeEvent) checkoutCompleted(ctx context.Context) error {
	reference, _ := e.get("client_reference_id").(string)
	subscription := e.get("subscription")
	if e.get("mode") != "subscription" || apiwrite.Blank(subscription) || !checkoutReference.MatchString(reference) {
		return nil
	}
	user, teamID, _ := strings.Cut(reference, ":")
	team, err := e.admin(ctx, teamID, user, ", subscriptionid: "+apiwrite.String(subscription))
	if err != nil {
		return err
	}
	if _, err := e.store(ctx, team.ID(), true, "stripe_subscription_id", subscription, "stripe_customer_id", e.get("customer"), "stripe_invoice_paid", true, "stripe_past_due", false); err != nil {
		return err
	}
	log.Printf("Stripe subscription checkout completed: team %d", team.ID())
	return nil
}

func (e stripeEvent) checkoutExpired(ctx context.Context) error {
	reference, isText := e.get("client_reference_id").(string)
	if !e.Instance.Cloud || e.get("mode") != "subscription" || !isText {
		return nil
	}
	user, teamID, found := strings.Cut(reference, ":")
	if !found {
		teamID = user // Str::after() without a match
	}
	id, err := strconv.ParseInt(teamID, 10, 64)
	if err != nil {
		return errors.New("invalid team ID in a Stripe event")
	}
	team, err := e.one(ctx, "team", "id=$1", id)
	if err != nil || team == nil {
		return err
	}
	if role, err := e.role(ctx, team.ID(), user); err != nil || role != "admin" && role != "owner" {
		return err
	}
	// One reminder per team in 7 days, also when Stripe delivers several expired sessions at once.
	now := e.Now().UTC()
	claimed, err := e.DB.ExecContext(ctx, `UPDATE subscriptions SET stripe_checkout_reminder_sent_at=$2,updated_at=$2 WHERE team_id=$1 AND NOT stripe_invoice_paid
 AND (stripe_checkout_reminder_sent_at IS NULL OR stripe_checkout_reminder_sent_at<$3)`, team.ID(), now.Format(time.DateTime), now.AddDate(0, 0, -7).Format(time.DateTime))
	if err != nil {
		return err
	}
	if rows, err := claimed.RowsAffected(); err != nil || rows == 0 {
		return err
	}
	link, _ := e.get("after_expiration.recovery.url").(string)
	if link == "" {
		link = notify.AppURL() + "/subscription/new"
	}
	userID, _ := strconv.ParseInt(user, 10, 64)
	return e.push(ctx, "SubscriptionCheckoutReminderJob", 0, handoff.Args{"user": handoff.Model("User", userID), "checkoutUrl": link})
}

func (e stripeEvent) invoicePaid(ctx context.Context) error {
	if excluded(e.get("lines.data.0.plan.id")) {
		return nil
	}
	subscription, err := e.ofCustomer(ctx)
	if err != nil || subscription == nil {
		return err
	}
	if !filled(subscription, "stripe_subscription_id") {
		return e.verify(ctx, subscription, checkAgain)
	}
	if err := e.confirmPaid(ctx, subscription); err != nil {
		if err := e.verify(ctx, subscription, checkAgain); err != nil {
			return err
		}
		notify.Internal(ctx, e.Deps, "Failed to verify subscription status in invoice.paid: "+err.Error())
	}
	return nil
}

func (e stripeEvent) confirmPaid(ctx context.Context, subscription *apiwrite.Record) error {
	remote, err := e.stripe.Get(ctx, subscriptions, subscription.Text("stripe_subscription_id"))
	if err != nil {
		return err
	}
	switch status := apiwrite.String(remote.Get("status")); status {
	case "active", "past_due":
		return e.update(ctx, subscription, "stripe_invoice_paid", true, "stripe_past_due", status == "past_due")
	case "canceled", "incomplete_expired", "unpaid":
		amount := e.get("amount_paid")
		if m, _ := e.data.(*apiwrite.Map); !m.Has("amount_paid") {
			amount = int64(0)
		}
		notify.Internal(ctx, e.Deps, "Invoice paid for "+status+" subscription. Customer: "+e.text("customer")+", Amount: $"+apiwrite.String(amount))
		return nil
	}
	return e.verify(ctx, subscription, checkAgain)
}

func (e stripeEvent) invoiceFailed(ctx context.Context) error {
	subscription, err := e.ofCustomer(ctx)
	if err != nil || subscription == nil {
		return err
	}
	team, err := e.team(ctx, subscription)
	if err != nil {
		return err
	}
	if team == nil {
		return errors.New("No team found in Coolify for customer: " + e.text("customer"))
	}
	paid := filled(subscription, "stripe_invoice_paid")
	warn := func(delay time.Duration) error {
		return e.push(ctx, "SubscriptionInvoiceFailedJob", delay, handoff.Args{"team": handoff.Model("Team", team.ID())})
	}
	if intent := e.get("payment_intent"); apiwrite.Bool(intent) {
		// Without an answer of Stripe the warning goes out.
		if payment, err := e.stripe.Get(ctx, "payment_intents", apiwrite.String(intent)); err == nil {
			status := apiwrite.String(payment.Get("status"))
			if slices.Contains([]string{"processing", "succeeded", "requires_action", "requires_confirmation"}, status) {
				return nil
			}
			created, err := time.Parse(time.DateTime, apiwrite.String(subscription.Raw("created_at")))
			if err == nil && !paid && e.Now().Sub(created) < 5*time.Minute {
				return warn(time.Minute)
			}
		}
	}
	if paid {
		return nil
	}
	return warn(0)
}

func (e stripeEvent) subscriptionCreated(ctx context.Context) error {
	customer, id := e.get("customer"), e.get("id")
	teamID, userID := e.get("metadata.team_id"), e.get("metadata.user_id")
	if !apiwrite.Bool(teamID) || !apiwrite.Bool(userID) {
		subscription, err := e.ofCustomer(ctx)
		if err != nil {
			return err
		}
		if subscription != nil {
			return errors.New("Subscription already exists for customer: " + apiwrite.String(customer))
		}
		return errors.New("No team id or user id found")
	}
	team, err := e.admin(ctx, teamID, userID, "")
	if err != nil {
		return err
	}
	subscription, err := e.store(ctx, team.ID(), false, "stripe_subscription_id", id, "stripe_customer_id", customer, "stripe_invoice_paid", false)
	if err != nil {
		return err
	}
	if subscription.Raw("stripe_customer_id") != customer {
		return fmt.Errorf("Stripe customer ID mismatch for team %s: stored %s, event %s.", apiwrite.String(teamID), subscription.Text("stripe_customer_id"), apiwrite.String(customer))
	}
	if filled(subscription, "stripe_subscription_id") {
		return nil
	}
	return e.update(ctx, subscription, "stripe_subscription_id", id)
}

func firstOf(values ...any) any {
	for _, value := range values {
		if value != nil {
			return value
		}
	}
	return nil
}

func (e stripeEvent) subscriptionUpdated(ctx context.Context) error {
	customer, status := e.get("customer"), e.text("status")
	id, plan := firstOf(e.get("items.data.0.subscription"), e.get("id")), firstOf(e.get("items.data.0.plan.id"), e.get("plan.id"))
	if excluded(plan) {
		return nil
	}
	subscription, err := e.find(ctx, "stripe_customer_id IS NOT DISTINCT FROM $1 AND stripe_subscription_id IS NOT DISTINCT FROM $2", customer, id)
	if err == nil && subscription == nil {
		subscription, err = e.ofCustomer(ctx)
	}
	if err != nil {
		return err
	}
	if subscription == nil {
		teamID := e.get("metadata.team_id")
		if status == "incomplete_expired" {
			return errors.New("Subscription incomplete expired")
		}
		if !apiwrite.Bool(teamID) {
			return errors.New("No subscription and team id found")
		}
		team, err := strconv.ParseInt(apiwrite.String(teamID), 10, 64)
		if err != nil {
			return errors.New("invalid team ID in a Stripe event")
		}
		if subscription, err = e.store(ctx, team, false, "stripe_subscription_id", id, "stripe_customer_id", customer, "stripe_invoice_paid", false); err != nil {
			return err
		}
	}
	// A paying row follows only the subscription it has recorded, not another subscription of the same customer or team.
	if apiwrite.Paying(subscription) && filled(subscription, "stripe_subscription_id") && subscription.Raw("stripe_subscription_id") != id {
		return nil
	}
	team, err := e.team(ctx, subscription)
	if err != nil {
		return err
	}
	if strings.Contains(e.text("items.data.0.price.lookup_key"), "dynamic") && team != nil {
		if err := e.limitServers(ctx, team); err != nil {
			return err
		}
	}
	if err := e.update(ctx, subscription, "stripe_feedback", e.get("cancellation_details.feedback"), "stripe_comment", e.get("cancellation_details.comment"),
		"stripe_plan_id", plan, "stripe_cancel_at_period_end", e.get("cancel_at_period_end")); err != nil {
		return err
	}
	if !filled(subscription, "stripe_subscription_id") && filled(subscription, "stripe_invoice_paid") {
		if err := e.verify(ctx, subscription, 0); err != nil {
			return err
		}
	}
	return e.follow(ctx, subscription, team, status, subscription.Raw("stripe_subscription_id") == id)
}

// follow saves the status of the subscription. own tells that the row has recorded this subscription.
func (e stripeEvent) follow(ctx context.Context, subscription, team *apiwrite.Record, status string, own bool) error {
	var values []any
	switch status {
	case "paused", "incomplete_expired", "unpaid":
		values = []any{"stripe_invoice_paid", false}
	case "past_due":
		values = []any{"stripe_past_due", true}
	case "active":
		values = []any{"stripe_past_due", false, "stripe_invoice_paid", true}
	}
	if own && values != nil {
		if err := e.update(ctx, subscription, values...); err != nil {
			return err
		}
	}
	if status != "unpaid" {
		return nil
	}
	if team == nil {
		return errors.New("No team found in Coolify for customer: " + e.text("customer"))
	}
	return e.ended(ctx, team.ID(), subscription)
}

func (e stripeEvent) limitServers(ctx context.Context, team *apiwrite.Record) error {
	quantity := int64(minServers)
	if stored := e.get("items.data.0.quantity"); stored != nil {
		quantity = max(minServers, min(apiwrite.Int(stored), maxServers))
	}
	err := e.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		if err := team.Set("custom_server_limit", quantity); err != nil {
			return err
		}
		return u.Save(team)
	})
	if err != nil {
		return err
	}
	return e.push(ctx, "ServerLimitCheckJob", 0, handoff.Args{"team": handoff.Model("Team", team.ID())})
}

func (e stripeEvent) subscriptionDeleted(ctx context.Context) error {
	customer := e.get("customer")
	subscription, err := e.find(ctx, "stripe_customer_id IS NOT DISTINCT FROM $1 AND stripe_subscription_id IS NOT DISTINCT FROM $2", customer, e.get("id"))
	if err != nil {
		return err
	}
	if subscription == nil {
		if !apiwrite.Bool(customer) {
			return nil
		}
		// A paid row without a Stripe subscription ID matches no webhook by ID.
		subscription, err := e.find(ctx, "stripe_customer_id=$1 AND stripe_subscription_id IS NULL AND stripe_invoice_paid", customer)
		if err != nil || subscription == nil {
			return err
		}
		return e.verify(ctx, subscription, 0)
	}
	team, err := e.team(ctx, subscription)
	if err != nil {
		return err
	}
	if team == nil {
		return errors.New("No team found in Coolify for customer: " + apiwrite.String(customer))
	}
	return e.ended(ctx, team.ID(), subscription)
}

// fraudWarning refunds the charge and cancels every subscription of the email,
// also those of its other Stripe customers.
func (e stripeEvent) fraudWarning(ctx context.Context) error {
	charge, payment := e.text("charge"), e.text("payment_intent")
	about := "Charge: " + charge + ", id: " + e.text("id") + ", pi: " + payment
	if apiwrite.Bool(e.get("charge")) {
		if _, err := e.stripe.Do(ctx, "POST", "refunds", url.Values{"charge": {charge}}); err != nil {
			return err
		}
	}
	intent, err := e.stripe.Get(ctx, "payment_intents", payment)
	if err != nil {
		return err
	}
	customer, email := intent.Get("customer"), ""
	if apiwrite.Bool(customer) {
		found, err := e.stripe.Get(ctx, customers, apiwrite.String(customer))
		if err != nil {
			return err
		}
		email = apiwrite.String(found.Get("email"))
	}
	open, err := e.openSubscriptions(ctx, email, customer)
	if err != nil {
		return err
	}
	var kept, cancel []string
	for _, subscription := range open {
		// A customer keeps the email of the user who created it, so the team can have other owners now.
		unrelated, err := e.unrelatedTeam(ctx, subscription, customer)
		if err != nil {
			return err
		}
		if id := apiwrite.String(subscription.Get("id")); unrelated {
			kept = append(kept, id)
		} else {
			cancel = append(cancel, id)
		}
	}
	if len(kept) > 0 {
		notify.Internal(ctx, e.Deps, "Early fraud warning: subscriptions of the same email not canceled, their teams have other owners: "+strings.Join(kept, ", ")+". Email: "+email+", "+about)
	}
	var stored []*apiwrite.Record
	err = e.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		stored, err = u.List("subscription", "id", "stripe_customer_id IS NOT DISTINCT FROM $1 AND stripe_subscription_id IS NOT NULL", customer)
		return err
	})
	if err != nil {
		return err
	}
	for _, subscription := range stored {
		if id := subscription.Text("stripe_subscription_id"); !slices.Contains(cancel, id) {
			cancel = append(cancel, id)
		}
	}
	if len(cancel) == 0 {
		text := "Early fraud warning: subscription not found. " + about
		notify.Internal(ctx, e.Deps, text)
		return errors.New(text)
	}
	var failed []string
	for _, id := range cancel {
		if ok, err := e.cancel(ctx, id); err != nil {
			return err
		} else if !ok {
			failed = append(failed, id)
		}
	}
	if len(failed) > 0 {
		notify.Internal(ctx, e.Deps, "Early fraud warning: refunded, but could not cancel subscriptions "+strings.Join(failed, ", ")+". "+about)
		return errors.New("Early fraud warning: could not cancel subscriptions " + strings.Join(failed, ", ") + ".")
	}
	notify.Internal(ctx, e.Deps, "Early fraud warning created Refunded, subscriptions canceled: "+strings.Join(cancel, ", ")+". Email: "+email+", "+about)
	return nil
}

// openSubscriptions is FindOpenStripeSubscriptions. One email can have more than
// one Stripe customer.
func (e stripeEvent) openSubscriptions(ctx context.Context, email string, customer any) ([]*apiwrite.Map, error) {
	client := stripe.Client{HTTP: e.HTTP, Retries: 2}
	var ids []string
	if apiwrite.Bool(customer) {
		ids = append(ids, apiwrite.String(customer))
	}
	if email != "" && email != "0" {
		// The email filter of Stripe is case-sensitive.
		for _, address := range slices.Compact([]string{email, apiwrite.Lower(email)}) {
			found, err := client.All(ctx, customers, url.Values{"email": {address}})
			if err != nil {
				return nil, err
			}
			for _, other := range found {
				if id := apiwrite.String(other.Get("id")); !slices.Contains(ids, id) {
					ids = append(ids, id)
				}
			}
		}
	}
	var open []*apiwrite.Map
	for _, id := range ids {
		// Without a status filter, Stripe lists every subscription that is not canceled.
		found, err := client.All(ctx, subscriptions, url.Values{"customer": {id}})
		if err != nil {
			return nil, err
		}
		for _, subscription := range found {
			if subscription.Get("status") != "incomplete_expired" {
				open = append(open, subscription)
			}
		}
	}
	return open, nil
}

// unrelatedTeam reports a subscription of another customer whose team shares no
// owner with the teams of the charged customer.
func (e stripeEvent) unrelatedTeam(ctx context.Context, subscription *apiwrite.Map, customer any) (unrelated bool, err error) {
	if subscription.Get("customer") == customer {
		return false, nil
	}
	recorded, err := e.find(ctx, "stripe_subscription_id=$1 AND team_id IS NOT NULL", subscription.Get("id"))
	if err != nil {
		return false, err
	}
	var team int64
	if recorded != nil {
		team = apiwrite.Int(recorded.Raw("team_id"))
	} else if team, err = strconv.ParseInt(apiwrite.String(member(subscription, "metadata", "team_id")), 10, 64); err != nil {
		return false, nil
	}
	err = e.DB.QueryRowContext(ctx, `WITH charged AS (SELECT team_id FROM subscriptions WHERE stripe_customer_id IS NOT DISTINCT FROM $2)
 SELECT EXISTS (SELECT 1 FROM teams WHERE id=$1) AND $1 NOT IN (SELECT team_id FROM charged WHERE team_id IS NOT NULL) AND NOT EXISTS (
  SELECT 1 FROM team_user a JOIN team_user b ON b.user_id=a.user_id WHERE a.team_id=$1 AND a.role='owner' AND b.role='owner' AND b.team_id IN (SELECT team_id FROM charged))`,
		team, customer).Scan(&unrelated)
	return unrelated, err
}

// cancel is CancelSubscription::cancelById(). A subscription that ended at Stripe counts as cancelled.
func (e stripeEvent) cancel(ctx context.Context, id string) (bool, error) {
	if !e.Instance.Cloud {
		return false, nil
	}
	remote, err := e.stripe.Get(ctx, subscriptions, id)
	switch {
	case stripe.Missing(err):
		err = nil
	case err == nil && remote.Get("status") != "canceled" && remote.Get("status") != "incomplete_expired":
		_, err = e.stripe.Delete(ctx, subscriptions, id)
	}
	if err != nil {
		log.Print("cannot cancel a Stripe subscription")
		return false, nil
	}
	var stored []*apiwrite.Record
	err = e.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		stored, err = u.List("subscription", "id", "stripe_subscription_id=$1", id)
		return err
	})
	if err != nil {
		return false, err
	}
	for _, subscription := range stored {
		team, err := e.team(ctx, subscription)
		if err != nil {
			return false, err
		}
		if team != nil {
			if err := e.ended(ctx, team.ID(), subscription); err != nil {
				return false, err
			}
		}
	}
	return true, nil
}

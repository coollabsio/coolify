package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/notify"
	"app/internal/phpvalue"
	"app/internal/stripe"
	"app/models"
)

func init() { live.Register("StripeProcessJob", processStripe, live.Options{Tries: 3}) }

const checkAgain = 20 * time.Second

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
	e := stripeEvent{billing: billingOf(d), kind: apiwrite.String(phpvalue.At(event, "type")), data: phpvalue.At(event, "data", "object")}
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
func (e stripeEvent) get(path string) any { return stripe.Field(e.data, path) }

func (e stripeEvent) text(path string) string { return apiwrite.String(e.get(path)) }

func (e stripeEvent) handle(ctx context.Context) error {
	// Team metadata cannot identify a subscription without a Stripe customer.
	switch e.kind {
	case "invoice.paid", "invoice.payment_failed", "customer.subscription.created", "customer.subscription.updated", "customer.subscription.deleted":
		if apiwrite.Blank(e.get("customer")) {
			return nil
		}
	}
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

// ofCustomer is the first subscription of the Stripe customer of the event. An event without a customer matches none.
func (e stripeEvent) ofCustomer(ctx context.Context) (*models.Subscription, error) {
	return e.find(ctx, "stripe_customer_id=$1", e.get("customer"))
}

// excluded reports a plan that Coolify does not manage.
func excluded(plan any) bool {
	id := apiwrite.String(plan)
	return id != "" && strings.Contains(config.Get().Billing.ExcludedPlans, id)
}

// admin finds a member of a team. The error tells that the member is not an admin.
func (e stripeEvent) admin(ctx context.Context, teamID, userID any, more string) (team *models.Team, err error) {
	id, err := strconv.ParseInt(apiwrite.String(teamID), 10, 64)
	if err != nil {
		return nil, errors.New("invalid team ID in a Stripe event")
	}
	if team, err = one[models.Team](ctx, e.billing, id); err != nil {
		return nil, err
	}
	if team == nil {
		return nil, errors.New(`Attempt to read property "members" on null`)
	}
	role, err := e.role(ctx, team.ID, apiwrite.String(userID))
	switch {
	case err != nil:
		return nil, err
	case role == "":
		return nil, errPHP("Call to a member function isAdmin() on null")
	case role != "admin" && role != "owner":
		return nil, fmt.Errorf("User %s is not an admin or owner of team %d, customerid: %s%s.", apiwrite.String(userID), team.ID, e.text("customer"), more)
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
func (e stripeEvent) store(ctx context.Context, team int64, update bool, pairs ...any) (subscription *models.Subscription, err error) {
	err = e.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		if subscription, err = models.FirstOwned[models.Subscription](u.Ctx, team, "id", "true"); err != nil {
			return err
		}
		values := apiwrite.M(pairs...)
		switch {
		case subscription == nil:
			values.Set("team_id", team)
			subscription, err = models.Create[models.Subscription](u.Ctx, values)
			return err
		case !update:
			return nil
		}
		return models.Update(u.Ctx, subscription, values)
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
	if _, err := e.store(ctx, team.ID, true, "stripe_subscription_id", subscription, "stripe_customer_id", e.get("customer"), "stripe_invoice_paid", true, "stripe_past_due", false); err != nil {
		return err
	}
	log.Printf("Stripe subscription checkout completed: team %d", team.ID)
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
	team, err := one[models.Team](ctx, e.billing, id)
	if err != nil || team == nil {
		return err
	}
	if role, err := e.role(ctx, team.ID, user); err != nil || role != "admin" && role != "owner" {
		return err
	}
	// One reminder per team in 7 days, also when Stripe delivers several expired sessions at once.
	now := e.Now().UTC()
	claimed, err := e.DB.ExecContext(ctx, `UPDATE subscriptions SET stripe_checkout_reminder_sent_at=$2,updated_at=$2 WHERE team_id=$1 AND NOT stripe_invoice_paid
 AND (stripe_checkout_reminder_sent_at IS NULL OR stripe_checkout_reminder_sent_at<$3)`, team.ID, now.Format(time.DateTime), now.AddDate(0, 0, -7).Format(time.DateTime))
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
	if !apiwrite.Bool(subscription.StripeSubscriptionID) {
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

func (e stripeEvent) confirmPaid(ctx context.Context, subscription *models.Subscription) error {
	remote, err := e.stripe.Get(ctx, subscriptions, phpvalue.OrEmpty(subscription.StripeSubscriptionID))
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
	paid := subscription.StripeInvoicePaid
	warn := func(delay time.Duration) error {
		return e.push(ctx, "SubscriptionInvoiceFailedJob", delay, handoff.Args{"team": handoff.Model("Team", team.ID)})
	}
	if intent := e.get("payment_intent"); apiwrite.Bool(intent) {
		// Without an answer of Stripe the warning goes out.
		if payment, err := e.stripe.Get(ctx, "payment_intents", apiwrite.String(intent)); err == nil {
			status := apiwrite.String(payment.Get("status"))
			if slices.Contains([]string{"processing", "succeeded", "requires_action", "requires_confirmation"}, status) {
				return nil
			}
			if created := subscription.CreatedAt; created != nil && !paid && e.Now().Sub(*created) < 5*time.Minute {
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
	subscription, err := e.store(ctx, team.ID, false, "stripe_subscription_id", id, "stripe_customer_id", customer, "stripe_invoice_paid", false)
	if err != nil {
		return err
	}
	if phpvalue.Nullable(subscription.StripeCustomerID) != customer {
		return fmt.Errorf("Stripe customer ID mismatch for team %s: stored %s, event %s.", apiwrite.String(teamID), phpvalue.OrEmpty(subscription.StripeCustomerID), apiwrite.String(customer))
	}
	if apiwrite.Bool(subscription.StripeSubscriptionID) {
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
	subscription, err := e.find(ctx, "stripe_customer_id=$1 AND stripe_subscription_id IS NOT DISTINCT FROM $2", customer, id)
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
	if isPaying(subscription) && apiwrite.Bool(subscription.StripeSubscriptionID) && *subscription.StripeSubscriptionID != id {
		return nil
	}
	team, err := e.team(ctx, subscription)
	if err != nil {
		return err
	}
	if strings.Contains(e.text("items.data.0.price.lookup_key"), "dynamic") && team != nil {
		if err := e.limitServers(ctx, team, ClampServers(e.get("items.data.0.quantity"))); err != nil {
			return err
		}
	}
	if err := e.update(ctx, subscription, "stripe_feedback", e.get("cancellation_details.feedback"), "stripe_comment", e.get("cancellation_details.comment"),
		"stripe_plan_id", plan, "stripe_cancel_at_period_end", e.get("cancel_at_period_end")); err != nil {
		return err
	}
	if !apiwrite.Bool(subscription.StripeSubscriptionID) && subscription.StripeInvoicePaid {
		if err := e.verify(ctx, subscription, 0); err != nil {
			return err
		}
	}
	return e.follow(ctx, subscription, team, status, phpvalue.Nullable(subscription.StripeSubscriptionID) == id)
}

// follow saves the status of the subscription. own tells that the row has recorded this subscription.
func (e stripeEvent) follow(ctx context.Context, subscription *models.Subscription, team *models.Team, status string, own bool) error {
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
	return e.ended(ctx, team.ID, subscription)
}

func (e stripeEvent) subscriptionDeleted(ctx context.Context) error {
	customer := e.get("customer")
	subscription, err := e.find(ctx, "stripe_customer_id=$1 AND stripe_subscription_id IS NOT DISTINCT FROM $2", customer, e.get("id"))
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
	return e.ended(ctx, team.ID, subscription)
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
	if apiwrite.Blank(customer) {
		customer = nil // Empty strings must not match stored subscriptions either.
	} else {
		found, err := e.stripe.Get(ctx, customers, apiwrite.String(customer))
		if err != nil {
			return err
		}
		email = apiwrite.String(found.Get("email"))
	}
	open, err := e.Open(ctx, []string{email}, apiwrite.String(customer))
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
	stored, err := models.List[models.Subscription](e.Write.Context(ctx), "id", "stripe_customer_id=$1 AND stripe_subscription_id IS NOT NULL", customer)
	if err != nil {
		return err
	}
	for _, subscription := range stored {
		if id := phpvalue.OrEmpty(subscription.StripeSubscriptionID); !slices.Contains(cancel, id) {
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
		if ok, err := e.Cancel(ctx, id); err != nil {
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
		team = recorded.TeamID
	} else if team, err = strconv.ParseInt(apiwrite.String(phpvalue.At(subscription, "metadata", "team_id")), 10, 64); err != nil {
		return false, nil
	}
	err = e.DB.QueryRowContext(ctx, `WITH charged AS (SELECT team_id FROM subscriptions WHERE stripe_customer_id=$2)
 SELECT EXISTS (SELECT 1 FROM teams WHERE id=$1) AND $1 NOT IN (SELECT team_id FROM charged WHERE team_id IS NOT NULL) AND NOT EXISTS (
  SELECT 1 FROM team_user a JOIN team_user b ON b.user_id=a.user_id WHERE a.team_id=$1 AND a.role='owner' AND b.role='owner' AND b.team_id IN (SELECT team_id FROM charged))`,
		team, customer).Scan(&unrelated)
	return unrelated, err
}

package subscription

import (
	"errors"
	"fmt"
	"log"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/handlers/web/account"
	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/jobs/hooks"
	"app/internal/notify"
	"app/internal/phpvalue"
	"app/internal/stripe"
	"app/internal/webaction"
	"app/internal/webauth"
	"app/models"
)

func auditPlan(c *webauth.Context, action string, more ...any) {
	var id any
	if subscription, err := account.BillingOf(c).Of(c, c.Team.ID); err == nil && subscription != nil {
		id = subscription.ID
	}
	c.Audit("ui.subscription."+action, "info", apiwrite.M(append([]any{"team_id", c.Team.ID, "resource", "subscription", "subscription_id", id, "team_name", c.Team.Name}, more...)...))
}

func unixDay(seconds int64) string { return time.Unix(seconds, 0).UTC().Format("Jan 2, 2006") }

// running is the subscription of the team when it is linked to Stripe, or nil.
func running(c *webauth.Context, billing hooks.Billing) (*models.Subscription, error) {
	subscription, err := billing.Of(c, c.Team.ID)
	if err != nil || subscription == nil || !apiwrite.Bool(phpvalue.OrEmpty(subscription.StripeSubscriptionID)) {
		return nil, err
	}
	return subscription, nil
}

type stripeStatus struct {
	active, unpaid, cancelled bool
	err                       error
}

// syncStatus is SyncTeamStripeStatus: it saves the subscription that Stripe has for the team.
func syncStatus(c *webauth.Context) (status stripeStatus) {
	status.err = func() error {
		billing := account.BillingOf(c)
		subscription, err := billing.Of(c, c.Team.ID)
		if err != nil || subscription == nil || !apiwrite.Bool(phpvalue.OrEmpty(subscription.StripeCustomerID)) {
			return err
		}
		customer, err := billing.Stripe().Get(c, "customers", phpvalue.OrEmpty(subscription.StripeCustomerID))
		if err != nil {
			return err
		}
		page, err := billing.Stripe().Do(c, "GET", "subscriptions", form("customer", apiwrite.String(customer.Get("id"))))
		if err != nil {
			return err
		}
		list := stripe.Data(page)
		status.cancelled = len(list) == 0
		team := strconv.FormatInt(c.Team.ID, 10)
		i := slices.IndexFunc(list, func(s *apiwrite.Map) bool { return apiwrite.String(stripe.Field(s, "metadata.team_id")) == team })
		if i < 0 || c.Team.ID == 0 {
			return nil
		}
		found := list[i]
		if err := billing.Change(c, subscription, "stripe_subscription_id", found.Get("id")); err != nil {
			return err
		}
		status.unpaid = found.Get("status") == "unpaid"
		if found.Get("status") != "active" {
			return nil
		}
		if err := billing.Change(c, subscription, "stripe_invoice_paid", true, "stripe_past_due", false, "stripe_plan_id", stripe.Field(found, "items.data.0.price.id"),
			"stripe_cancel_at_period_end", apiwrite.Bool(found.Get("cancel_at_period_end"))); err != nil {
			return err
		}
		if strings.Contains(apiwrite.String(stripe.Field(found, "items.data.0.price.lookup_key")), "dynamic") {
			if err := billing.LimitServers(c, c.Team.ID, hooks.ClampServers(stripe.Field(found, "items.data.0.quantity"))); err != nil {
				return err
			}
		}
		// PHP keeps the team in the cache.
		cache, err := c.Acting().Cache()
		if err != nil {
			return err
		}
		if err := cache.Forget(c, "user:"+strconv.FormatInt(c.User.ID, 10)+":team:"+team); err != nil {
			return err
		}
		status.active = true
		return nil
	}()
	return status
}

const refundDays = 30

type refundState struct {
	eligible, used  bool
	days, periodEnd int64
}

// refundOf is RefundSubscription::checkEligibility().
func refundOf(c *webauth.Context) (state refundState, err error) {
	billing := account.BillingOf(c)
	subscription, err := running(c, billing)
	if err != nil || subscription == nil || !c.Cloud() {
		return state, err
	}
	state.used = subscription.StripeRefundedAt != nil
	if state.used || !subscription.StripeInvoicePaid {
		return state, nil
	}
	remote, err := billing.Stripe().Get(c, "subscriptions", phpvalue.OrEmpty(subscription.StripeSubscriptionID))
	if stripe.Invalid(err) {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	state.periodEnd = apiwrite.Int(remote.Get("current_period_end"))
	if status := remote.Get("status"); status != "active" && status != "trialing" {
		return state, nil
	}
	started := time.Unix(apiwrite.Int(remote.Get("start_date")), 0)
	if left := refundDays - int64(c.App.Now().Sub(started)/(24*time.Hour)); left > 0 {
		state.eligible, state.days = true, left
	}
	return state, nil
}

// refund is RefundSubscription::execute(): it pays back the last invoice and ends the subscription. It is false when the user
// must contact the support.
func refund(c *webauth.Context) (bool, error) {
	state, err := refundOf(c)
	if err != nil || !state.eligible {
		return false, err
	}
	if err := refundLastInvoice(c); err != nil {
		log.Printf("web: refund of team %d: %v", c.Team.ID, err)
		return false, nil
	}
	auditPlan(c, "refunded")
	return true, nil
}

func refundLastInvoice(c *webauth.Context) error {
	billing := account.BillingOf(c)
	subscription, err := running(c, billing)
	if err != nil {
		return err
	}
	if subscription == nil {
		return errors.New("the subscription ended")
	}
	id := phpvalue.OrEmpty(subscription.StripeSubscriptionID)
	client := billing.Stripe()
	page, err := client.Do(c, "GET", "invoices", form("subscription", id, "status", "paid", "limit", "1"))
	if err != nil {
		return err
	}
	intent := ""
	if list := stripe.Data(page); len(list) > 0 {
		intent = apiwrite.String(list[0].Get("payment_intent"))
	}
	if intent == "" {
		return errors.New("no paid invoice with a payment")
	}
	if _, err := client.Do(c, "POST", "refunds", form("payment_intent", intent)); err != nil {
		return err
	}
	now := c.App.Now().UTC()
	// The refund is saved first, so that it cannot run again when the cancellation fails.
	if err := billing.Change(c, subscription, "stripe_refunded_at", now.Format(time.DateTime), "stripe_feedback", "Refund requested by user",
		"stripe_comment", "Full refund processed within 30-day window at "+now.Format(time.DateTime)); err != nil {
		return err
	}
	if _, err := client.Delete(c, "subscriptions", id); err != nil {
		notify.Internal(c, billing.Deps, fmt.Sprintf("CRITICAL: Refund succeeded but cancel failed for subscription %s, team %d. Manual intervention required.", id, c.Team.ID))
		return err
	}
	return billing.End(c, c.Team.ID, subscription)
}

// cancelNow is CancelTeamSubscriptionNow without a refund.
func cancelNow(c *webauth.Context) bool {
	err := func() error {
		billing := account.BillingOf(c)
		subscription, err := running(c, billing)
		if err != nil {
			return err
		}
		if subscription == nil {
			return errors.New("no subscription")
		}
		if _, err := billing.Stripe().Delete(c, "subscriptions", phpvalue.OrEmpty(subscription.StripeSubscriptionID)); err != nil {
			return err
		}
		if err := billing.Change(c, subscription, "stripe_cancel_at_period_end", false, "stripe_invoice_paid", false, "stripe_trial_already_ended", false, "stripe_past_due", false,
			"stripe_feedback", "Cancelled immediately by user", "stripe_comment", "Subscription cancelled immediately by user at "+c.App.Now().UTC().Format(time.DateTime)); err != nil {
			return err
		}
		return billing.End(c, c.Team.ID, subscription)
	}()
	if err != nil {
		log.Printf("web: cancellation of team %d: %v", c.Team.ID, err)
		return false
	}
	auditPlan(c, "cancelled", "cancel_at_period_end", false)
	return true
}

// setPeriodEnd is CancelSubscriptionAtPeriodEnd, or ResumeSubscription.
func setPeriodEnd(c *webauth.Context, ends bool) bool {
	billing := account.BillingOf(c)
	subscription, err := running(c, billing)
	if err == nil && (subscription == nil || ends && !subscription.StripeInvoicePaid || subscription.StripeCancelAtPeriodEnd == ends) {
		return false
	}
	if err == nil {
		_, err = billing.Stripe().Update(c, "subscriptions", phpvalue.OrEmpty(subscription.StripeSubscriptionID), form("cancel_at_period_end", strconv.FormatBool(ends)))
	}
	if err == nil {
		err = billing.Change(c, subscription, "stripe_cancel_at_period_end", ends)
	}
	if err != nil {
		log.Printf("web: change the end of the subscription of team %d: %v", c.Team.ID, err)
		return false
	}
	if ends {
		auditPlan(c, "cancellation_scheduled", "cancel_at_period_end", true)
	} else {
		auditPlan(c, "resumed")
	}
	return true
}

// previewPrice is UpdateSubscriptionQuantity::fetchPricePreview(). Without a preview, problem tells the user why.
func previewPrice(c *webauth.Context, quantity int64) (preview inertia.Props, problem string, err error) {
	const failed = "Could not load price preview."
	billing := account.BillingOf(c)
	subscription, err := running(c, billing)
	if err != nil {
		return nil, failed, err
	}
	if subscription == nil || !subscription.StripeInvoicePaid {
		return nil, "No active subscription found.", nil
	}
	client, id := billing.Stripe(), phpvalue.OrEmpty(subscription.StripeSubscriptionID)
	remote, err := client.Get(c, "subscriptions", id)
	if err != nil {
		return nil, failed, err
	}
	item, _ := stripe.Field(remote, "items.data.0").(*apiwrite.Map)
	if item == nil {
		return nil, "Could not retrieve subscription details.", nil
	}
	invoice, err := client.Do(c, "GET", "invoices/upcoming", form("customer", phpvalue.OrEmpty(subscription.StripeCustomerID), "subscription", id,
		"subscription_items[0][id]", apiwrite.String(item.Get("id")), "subscription_items[0][quantity]", strconv.FormatInt(quantity, 10), "subscription_proration_behavior", "create_prorations",
		// Stripe can create a tax rate only for this preview. It cannot be read later.
		"expand[0]", "total_tax_amounts.tax_rate"))
	if err != nil {
		return nil, failed, err
	}
	// The lines that are no proration are the price of the next period.
	recurring, tax := int64(0), int64(0)
	lines, _ := stripe.Field(invoice, "lines.data").([]any)
	for _, line := range lines {
		if apiwrite.Bool(stripe.Field(line, "proration")) {
			continue
		}
		recurring += apiwrite.Int(stripe.Field(line, "amount"))
		amounts, _ := stripe.Field(line, "tax_amounts").([]any)
		for _, amount := range amounts {
			if !apiwrite.Bool(stripe.Field(amount, "inclusive")) {
				tax += apiwrite.Int(stripe.Field(amount, "amount"))
			}
		}
	}
	unit := int64(0)
	if quantity > 0 {
		unit = int64(math.Round(float64(recurring) / float64(quantity)))
	}
	// A rate can have a percentage although Stripe collects no tax, for example with reverse charge.
	var description any
	if rate, _ := stripe.Field(invoice, "total_tax_amounts.0.tax_rate").(*apiwrite.Map); rate != nil && tax > 0 {
		description = apiwrite.String(rate.Get("display_name")) + " (" + apiwrite.String(rate.Get("jurisdiction")) + ") " + apiwrite.String(rate.Get("percentage")) + "%"
	}
	due := invoice.Get("amount_due")
	if due == nil {
		due = invoice.Get("total")
	}
	currency, interval := "USD", any("month")
	if value := stripe.Field(item, "price.currency"); value != nil {
		currency = strings.ToUpper(apiwrite.String(value))
	}
	if value := stripe.Field(item, "price.recurring.interval"); value != nil {
		interval = value
	}
	return inertia.P("due_now", apiwrite.Int(due)-recurring-tax, "recurring_subtotal", recurring, "recurring_tax", tax, "recurring_total", recurring+tax, "unit_price", unit,
		"tax_description", description, "quantity", quantity, "currency", currency, "billing_interval", interval), "", nil
}

// setQuantity is UpdateSubscriptionQuantity::execute(). A payment that fails takes the change back.
func setQuantity(c *webauth.Context, quantity int64) error {
	billing := account.BillingOf(c)
	subscription, err := running(c, billing)
	if err != nil {
		return err
	}
	if subscription == nil {
		return webaction.Refusal("No active subscription found.")
	}
	if !subscription.StripeInvoicePaid {
		return webaction.Refusal("Subscription is not active.")
	}
	refusedByStripe := func(err error) error {
		if stripe.Invalid(err) {
			return webaction.Refusal("Stripe error: " + err.Error())
		}
		return err
	}
	client, id := billing.Stripe(), phpvalue.OrEmpty(subscription.StripeSubscriptionID)
	remote, err := client.Get(c, "subscriptions", id)
	if err != nil {
		return refusedByStripe(err)
	}
	item := apiwrite.String(stripe.Field(remote, "items.data.0.id"))
	if item == "" {
		return webaction.Refusal("Could not find subscription item.")
	}
	previous := stripe.Field(remote, "items.data.0.quantity")
	if previous == nil {
		if previous, err = serverLimit(c); err != nil {
			return err
		}
	}
	changed, err := client.Update(c, "subscriptions", id, form("items[0][id]", item, "items[0][quantity]", strconv.FormatInt(quantity, 10), "proration_behavior", "always_invoice", "expand[0]", "latest_invoice"))
	if err != nil {
		return refusedByStripe(err)
	}
	if invoice, _ := changed.Get("latest_invoice").(*apiwrite.Map); invoice != nil && invoice.Get("status") != "paid" {
		if _, err := client.Update(c, "subscriptions", id, form("items[0][id]", item, "items[0][quantity]", apiwrite.String(previous), "proration_behavior", "none")); err != nil {
			log.Printf("web: subscription %s of team %d can have the quantity %d at Stripe, but %v here: %v", id, c.Team.ID, quantity, previous, err)
			notify.Internal(c, billing.Deps, fmt.Sprintf("CRITICAL: Stripe quantity revert failed for subscription %s, team %d. Manual reconciliation required.", id, c.Team.ID))
		}
		if path, err := stripe.Path("invoices", apiwrite.String(invoice.Get("id"))); err == nil {
			if _, err := client.Do(c, "POST", path+"/void", nil); err != nil {
				return refusedByStripe(err)
			}
		}
		return webaction.Refusal("Payment failed. Your server limit was not changed. Please check your payment method and try again.")
	}
	return billing.LimitServers(c, c.Team.ID, quantity)
}

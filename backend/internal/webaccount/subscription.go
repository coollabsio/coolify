package webaccount

import (
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"

	"app/internal/accounts"
	"app/internal/apiwrite"
	"app/internal/inertia"
	"app/internal/jobs/hooks"
	"app/internal/webauth"
)

// The pages of the Coolify Cloud subscription. Only an admin of the session team reads or changes it. Cancel and refund ask for
// the password.
func registerSubscription(app *webauth.App) {
	app.Handle("subscription.index", plansPage)
	app.Handle("subscription.show", subscriptionPage)
	app.Handle("subscription.status", subscriptionStatus)
	app.Handle("subscription.checkout", startCheckout)
	app.Handle("subscription.portal", openPortal)
	app.Handle("subscription.refund-eligibility", onOpenTeam(refundEligibility))
	app.Handle("subscription.price-preview", onOpenTeam(pricePreview))
	app.Handle("subscription.quantity", onOpenTeam(changeServerLimit))
	app.Handle("subscription.refund", onOpenTeam(withPassword(refundSubscription)))
	app.Handle("subscription.cancel-now", onOpenTeam(withPassword(cancelSubscription)))
	app.Handle("subscription.cancel-at-period-end", onOpenTeam(withPassword(cancelAtPeriodEnd)))
	app.Handle("subscription.resume", onOpenTeam(resumeSubscription))
	app.Handle("subscription.delete-team", deleteUnpaidTeam)
}

func adminOfTeam(c *webauth.Context) bool {
	if c.Team == nil {
		return false
	}
	team := c.User.TeamByID(c.Team.ID)
	return team != nil && team.Admin()
}

// onOpenTeam refuses the form of a page whose team is no longer the session team, for example after a switch in another tab.
func onOpenTeam(handler webauth.Handler) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		id, ok := numeric(c.Form().Get("teamId"))
		if !ok || !adminOfTeam(c) || c.Team.ID != id {
			return nil, refused
		}
		return handler(c)
	}
}

func withPassword(handler webauth.Handler) webauth.Handler {
	return func(c *webauth.Context) (*webauth.Response, error) {
		message, _, err := c.AskPasswordOr(c.Input["password"], true, "Invalid password.")
		if err != nil {
			return nil, err
		}
		if message != "" {
			return refusePassword(c, message)
		}
		return handler(c)
	}
}

func refusePassword(c *webauth.Context, message string) (*webauth.Response, error) {
	return c.JSON(http.StatusUnprocessableEntity, inertia.P("message", message, "errors", inertia.P("password", []string{message})))
}

func subscriptionTabs(c *webauth.Context) ([]inertia.Props, error) {
	plan, err := c.Plan()
	tabs := []inertia.Props{}
	tab := func(label, route, icon string) {
		tabs = append(tabs, inertia.P("label", label, "href", c.Path(route), "icon", icon, "active", c.Route.Name == route))
	}
	if plan.Active || plan.Ending {
		tab("Plan", "subscription.show", "subscription")
	}
	if !plan.Active {
		tab("Pricing", "subscription.index", "dashboard")
	}
	return tabs, err
}

func plansPage(c *webauth.Context) (*webauth.Response, error) {
	if !c.Cloud() {
		return c.Redirect(c.Path("dashboard")), nil
	}
	plan, err := c.Plan()
	if err != nil {
		return nil, err
	}
	if plan.ID != 0 && plan.Active {
		return c.Redirect(c.Path("subscription.show")), nil
	}
	tabs, err := subscriptionTabs(c)
	if err != nil {
		return nil, err
	}
	return c.Render("Subscription/Index", inertia.P("title", "Subscribe | Coolify", "tabs", tabs, "isAdmin", c.Team.Admin(), "alreadySubscribed", plan.ID != 0,
		"hasSubscription", plan.ID != 0, "contactUrl", c.App.Table.ContactURL))
}

func subscriptionPage(c *webauth.Context) (*webauth.Response, error) {
	if !c.Cloud() || c.Team.Role == "member" {
		return c.Redirect(c.Path("dashboard")), nil
	}
	subscription, err := billingOf(c).Of(c, c.Team.ID)
	if err != nil {
		return nil, err
	}
	if subscription == nil {
		return c.Redirect(c.Path("subscription.index")), nil
	}
	if !adminOfTeam(c) {
		return nil, refused
	}
	tabs, err := subscriptionTabs(c)
	if err != nil {
		return nil, err
	}
	var servers, managed int
	if err := c.App.DB.QueryRowContext(c, `SELECT count(*),count(*) FILTER (WHERE COALESCE(server_metadata#>>'{transfer,status}','')<>'transferred') FROM servers WHERE team_id=$1 AND deleted_at IS NULL`,
		c.Team.ID).Scan(&servers, &managed); err != nil {
		return nil, err
	}
	limit, err := serverLimit(c)
	if err != nil {
		return nil, err
	}
	blockers, actions, err := deletionTexts(c, c.Team.ID)
	if err != nil {
		return nil, err
	}
	if len(blockers) > 0 {
		actions = []string{}
	}
	provider := webauth.Setting("SUBSCRIPTION_PROVIDER", "")
	name, interval := planOf(subscription, provider)
	return c.Render("Subscription/Show", inertia.P("title", "Subscription | Coolify", "tabs", tabs, "team", inertia.P("id", c.Team.ID, "name", c.Team.Name),
		"isStripe", provider == "stripe", "isCloud", true, "plan", name, "billingInterval", interval,
		"cancelAtPeriodEnd", apiwrite.Bool(subscription.Get("stripe_cancel_at_period_end")), "serverCount", servers, "activeServers", managed, "serverOverflow", int64(managed) > limit,
		"serverLimit", limit, "minServerLimit", hooks.MinServers, "maxServerLimit", hooks.MaxServers, "canDeleteAccount", len(blockers) == 0, "deleteAccountBlockers", blockers,
		"deleteAccountActions", actions, "contactUrl", c.App.Table.ContactURL))
}

// planOf is Subscription::type() and billingInterval(). Only the usage-based plan is still for sale. The name is null for an
// unpaid plan.
func planOf(subscription *apiwrite.Record, provider string) (name any, interval string) {
	id := subscription.Text("stripe_plan_id")
	monthly, yearly := id != "" && id == webauth.Setting("STRIPE_PRICE_ID_DYNAMIC_MONTHLY", ""), id != "" && id == webauth.Setting("STRIPE_PRICE_ID_DYNAMIC_YEARLY", "")
	interval = "monthly"
	if yearly && !monthly {
		interval = "yearly"
	}
	switch {
	case provider == "stripe" && id != "" && !apiwrite.Bool(subscription.Raw("stripe_invoice_paid")):
		return nil, interval
	case provider == "stripe" && (monthly || yearly):
		return "Pay-as-you-go", interval
	}
	return "zero", interval
}

// serverLimit is Team::serverLimit() of the session team.
func serverLimit(c *webauth.Context) (int64, error) {
	switch {
	case c.Team.ID == 0 && c.App.Env == "local":
		return 9999999, nil
	case c.Team.ID == 0 || !c.Cloud():
		return 999999999999, nil
	}
	var limit int64
	err := c.App.DB.QueryRowContext(c, `SELECT COALESCE(custom_server_limit,2) FROM teams WHERE id=$1`, c.Team.ID).Scan(&limit)
	return limit, err
}

func subscriptionStatus(c *webauth.Context) (*webauth.Response, error) {
	if !adminOfTeam(c) {
		return nil, refused
	}
	status := syncStatus(c)
	if status.active {
		return c.JSON(http.StatusOK, inertia.P("redirect", c.Path("subscription.show")))
	}
	var failure any
	if status.err != nil {
		log.Printf("web: read a subscription from Stripe: %v", status.err)
		failure = "Could not retrieve subscription information. Please try again later."
	}
	return c.JSON(http.StatusOK, inertia.P("active", false, "isUnpaid", status.unpaid, "isCancelled", status.cancelled, "error", failure))
}

func startCheckout(c *webauth.Context) (*webauth.Response, error) {
	if !adminOfTeam(c) {
		return nil, refused
	}
	kind, _ := c.Form().Get("type").(string)
	address, err := checkoutURL(c, kind)
	var text refusedCheckout
	if errors.As(err, &text) {
		return c.JSON(http.StatusOK, inertia.P("toast", htmlToast("error", string(text))))
	}
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", address))
}

func openPortal(c *webauth.Context) (*webauth.Response, error) {
	if !adminOfTeam(c) {
		return nil, refused
	}
	if given := c.Form().Get("teamId"); given != nil && given != "" {
		if id, ok := numeric(given); !ok || id != c.Team.ID {
			return nil, refused
		}
	}
	billing := billingOf(c)
	subscription, err := billing.Of(c, c.Team.ID)
	if err != nil {
		return nil, err
	}
	if subscription == nil || !apiwrite.Bool(subscription.Raw("stripe_customer_id")) {
		return c.JSON(http.StatusOK, []any{})
	}
	address, err := portalURL(c, billing.Stripe(), subscription.Text("stripe_customer_id"))
	if err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", address))
}

// htmlToast is a toast whose text is HTML of Coolify itself.
func htmlToast(kind, html string) inertia.Props {
	return toast(kind, "").With("description", html)
}

func contactText(c *webauth.Context, text string) string {
	return text + ` Please <a href="` + c.App.Table.ContactURL + `" target="_blank" class="underline">contact us</a>.`
}

// answerPlan shows the end of an action. Only a success opens the next page.
func answerPlan(c *webauth.Context, done bool, success, failure, next string) (*webauth.Response, error) {
	if !done {
		return c.JSON(http.StatusOK, inertia.P("toast", htmlToast("error", contactText(c, failure))))
	}
	out := inertia.P("toast", htmlToast("success", success))
	if next != "" {
		out = out.With("redirect", c.Path(next))
	}
	return c.JSON(http.StatusOK, out)
}

func refundEligibility(c *webauth.Context) (*webauth.Response, error) {
	e, err := refundOf(c)
	if err != nil {
		log.Printf("web: refund eligibility: %v", err)
	}
	var next any
	if e.periodEnd != 0 {
		next = unixDay(e.periodEnd)
	}
	return c.JSON(http.StatusOK, inertia.P("isRefundEligible", e.eligible, "refundDaysRemaining", e.days, "refundAlreadyUsed", e.used, "nextBillingDate", next))
}

func refundSubscription(c *webauth.Context) (*webauth.Response, error) {
	done, err := refund(c)
	if err != nil {
		return nil, err
	}
	return answerPlan(c, done, "Subscription refunded successfully.", "Something went wrong with the refund.", "subscription.index")
}

// cancelSubscription ends the subscription now. The dialog can also ask for the refund and for the deletion of the account.
func cancelSubscription(c *webauth.Context) (*webauth.Response, error) {
	var selected []any
	switch value := c.Form().Get("selectedActions").(type) {
	case []any:
		selected = value
	case *apiwrite.Map:
		for _, key := range value.Keys() {
			selected = append(selected, value.Get(key))
		}
	case nil:
	default:
		selected = []any{value}
	}
	deletes, refunds := slices.Contains(selected, any("deleteAccount")), slices.Contains(selected, any("refundLatestPayment"))
	team := c.Team.ID
	if deletes {
		blockers, err := accountBlockers(c, team)
		if err != nil {
			return nil, err
		}
		if len(blockers) > 0 {
			return refusePassword(c, strings.Join(blockers, " "))
		}
	}
	var done bool
	var err error
	word, success := "cancellation", "Subscription cancelled successfully."
	if refunds {
		word, success = "refund", "Subscription refunded and cancelled successfully."
		done, err = refund(c)
	} else {
		done = cancelNow(c)
	}
	if err != nil {
		return nil, err
	}
	if !done || !deletes {
		return answerPlan(c, done, success, "Something went wrong with the "+word+".", "subscription.index")
	}
	if err := deleteOwnAccount(c, team); err != nil {
		if reasons := accounts.Refusal(""); !errors.As(err, &reasons) {
			log.Printf("web: delete the account after the cancellation: %v", err)
		}
		return c.JSON(http.StatusOK, inertia.P("toast", htmlToast("error", `Your subscription was cancelled, but your account could not be deleted. Delete it from your profile page or <a href="`+
			c.App.Table.ContactURL+`" target="_blank" class="underline">contact us</a>.`), "redirect", c.Path("subscription.index")))
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", c.Path("login")))
}

func cancelAtPeriodEnd(c *webauth.Context) (*webauth.Response, error) {
	return answerPlan(c, setPeriodEnd(c, true), "Subscription will be cancelled at the end of the billing period.", "Something went wrong with the cancellation.", "")
}

func resumeSubscription(c *webauth.Context) (*webauth.Response, error) {
	return answerPlan(c, setPeriodEnd(c, false), "Subscription resumed successfully.", "Something went wrong resuming the subscription.", "")
}

func askedQuantity(c *webauth.Context) (int64, error) {
	form := c.Form()
	if errs := form.Validate(nil, apiwrite.F("quantity", "required|integer")); errs.Any() {
		return 0, webauth.Errors(errs)
	}
	return apiwrite.Int(form.Get("quantity")), nil
}

func pricePreview(c *webauth.Context) (*webauth.Response, error) {
	quantity, err := askedQuantity(c)
	if err != nil {
		return nil, err
	}
	preview, err := previewPrice(c, quantity)
	if err != nil {
		log.Printf("web: price preview: %v", err)
	}
	if preview == nil {
		return c.JSON(http.StatusOK, inertia.P("preview", nil))
	}
	return c.JSON(http.StatusOK, inertia.P("preview", preview))
}

func changeServerLimit(c *webauth.Context) (*webauth.Response, error) {
	quantity, err := askedQuantity(c)
	if err != nil {
		return nil, err
	}
	limit, err := serverLimit(c)
	if err != nil {
		return nil, err
	}
	answer := func(limit, quantity int64, kind, text string) (*webauth.Response, error) {
		out := inertia.P("serverLimit", limit, "quantity", quantity)
		if text != "" {
			out = out.With("toast", htmlToast(kind, text))
		}
		return c.JSON(http.StatusOK, out)
	}
	if quantity < hooks.MinServers {
		return answer(limit, hooks.MinServers, "error", "Minimum server limit is "+apiwrite.String(int64(hooks.MinServers))+".")
	}
	if quantity == limit {
		return answer(limit, quantity, "", "")
	}
	if err := setQuantity(c, quantity); err != nil {
		var text refusal
		if !errors.As(err, &text) {
			log.Printf("web: change the server limit: %v", err)
			text = "An unexpected error occurred. Please contact support."
		}
		return answer(limit, limit, "error", string(text))
	}
	auditPlan(c, "quantity_updated", "from_server_limit", limit, "to_server_limit", quantity)
	return answer(quantity, quantity, "success", "Server limit updated to "+apiwrite.String(quantity)+".")
}

// deleteUnpaidTeam is Delete Team in the menu of a team without a plan.
func deleteUnpaidTeam(c *webauth.Context) (*webauth.Response, error) {
	password, _ := c.Input["password"].(string)
	if err := c.EnsurePassword(password); err != nil {
		return nil, err
	}
	team := c.Team.ID
	var err error = webauth.Forbidden
	if member := c.User.TeamByID(team); member != nil && member.Role == "owner" {
		err = c.Write(func(u *apiwrite.Unit) error { return deleteEmptyTeam(u, team, c.User.ID) })
	}
	if err != nil {
		return answerError(c, err)
	}
	if err := c.LeaveDeletedTeam(team); err != nil {
		return nil, err
	}
	return c.JSON(http.StatusOK, inertia.P("redirect", c.Path("team.index")))
}

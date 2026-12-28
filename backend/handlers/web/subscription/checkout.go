package subscription

import (
	"errors"
	"log"
	"net/url"
	"slices"
	"strconv"
	"time"

	"app/handlers/web/account"
	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/jobs/hooks"
	"app/internal/phpvalue"
	"app/internal/serversetup"
	"app/internal/stripe"
	"app/internal/webauth"
	"app/models"
)

// form is the body of a Stripe request.
func form(pairs ...string) url.Values {
	values := url.Values{}
	for i := 0; i < len(pairs); i += 2 {
		values.Add(pairs[i], pairs[i+1])
	}
	return values
}

// refusedCheckout has the HTML that the page shows.
type refusedCheckout string

func (r refusedCheckout) Error() string { return string(r) }

// blockingStates says for each state of a subscription why the team cannot buy another one.
var blockingStates = map[string]string{
	"active":     "Team already has an active subscription.",
	"trialing":   "Team already has an active subscription.",
	"incomplete": "This team's subscription payment is incomplete. Complete the payment in the billing portal.",
	"past_due":   "This team's subscription payment is past due. Update the payment method or settle the outstanding invoice in the billing portal.",
	"unpaid":     "This team's subscription is unpaid. Settle the outstanding invoice in the billing portal.",
	"paused":     "This team's subscription is paused. Resume it in the billing portal.",
}

// checkoutURL is StartTeamCheckout with CreateCheckoutSession.
func checkoutURL(c *webauth.Context, kind string) (string, error) {
	billing := account.BillingOf(c)
	subscription, err := billing.Of(c, c.Team.ID)
	if err != nil {
		return "", err
	}
	if subscription != nil && subscription.StripeInvoicePaid {
		return "", refusedCheckout("Team already has an active subscription.")
	}
	price := config.Get().Billing.MonthlyPrice
	if kind == "dynamic-yearly" {
		price = config.Get().Billing.YearlyPrice
	}
	if price == "" {
		return "", refusedCheckout("Price ID not found! Please contact the administrator.")
	}
	cache, err := c.Acting().Cache()
	if err != nil {
		return "", err
	}
	release, ok, err := cache.Lock(c, "stripe-checkout:team:"+strconv.FormatInt(c.Team.ID, 10), 30*time.Second)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", refusedCheckout("A subscription checkout is already being created for this team.")
	}
	defer release()
	client := billing.Stripe()
	client.Retries = 2
	return checkout{c, billing, client}.start(subscription, price)
}

type checkout struct {
	*webauth.Context
	billing hooks.Billing
	client  stripe.Client
}

// unconfirmed is an answer of Stripe that the user cannot change. The log has its reason.
func unconfirmed(err error) error {
	log.Printf("web: checkout: %v", err)
	return refusedCheckout("Unable to confirm checkout with Stripe. Please try again shortly.")
}

func (c checkout) start(subscription *models.Subscription, price string) (string, error) {
	customer, err := c.customer(subscription)
	if err != nil {
		return "", err
	}
	if err := c.refuseSecond(customer); err != nil {
		return "", err
	}
	page, err := c.client.Do(c, "GET", "checkout/sessions", form("customer", customer, "limit", "10", "status", "open"))
	if err != nil {
		return "", unconfirmed(err)
	}
	sessions := stripe.Data(page)
	i := slices.IndexFunc(sessions, func(s *apiwrite.Map) bool { return s.Get("mode") == "subscription" && s.Get("status") == "open" })
	if i >= 0 {
		path, err := stripe.Path("checkout/sessions", apiwrite.String(sessions[i].Get("id")))
		if err != nil {
			return "", unconfirmed(err)
		}
		items, err := c.client.Do(c, "GET", path+"/line_items", nil)
		if err != nil {
			return "", unconfirmed(err)
		}
		if list := stripe.Data(items); len(list) == 1 && stripe.Field(list[0], "price.id") == price {
			return apiwrite.String(sessions[i].Get("url")), nil
		}
		if _, err := c.client.Do(c, "POST", path+"/expire", nil); err != nil {
			return "", unconfirmed(err)
		}
	}
	user, team := strconv.FormatInt(c.User.ID, 10), strconv.FormatInt(c.Team.ID, 10)
	session, err := c.client.Do(c, "POST", "checkout/sessions", form(
		"allow_promotion_codes", "true", "billing_address_collection", "required", "client_reference_id", user+":"+team, "customer", customer,
		"customer_update[name]", "auto", "customer_update[address]", "auto",
		"line_items[0][price]", price, "line_items[0][adjustable_quantity][enabled]", "true",
		"line_items[0][adjustable_quantity][minimum]", strconv.Itoa(hooks.MinServers), "line_items[0][quantity]", strconv.Itoa(hooks.MinServers),
		"tax_id_collection[enabled]", "true", "automatic_tax[enabled]", "true",
		"subscription_data[metadata][user_id]", user, "subscription_data[metadata][team_id]", team,
		"payment_method_collection", "if_required", "mode", "subscription", "expires_at", strconv.FormatInt(c.App.Now().Add(35*time.Minute).Unix(), 10),
		"after_expiration[recovery][enabled]", "true", "after_expiration[recovery][allow_promotion_codes]", "false",
		"success_url", c.RouteURL("dashboard")+"?success=1", "cancel_url", c.RouteURL("subscription.index")+"?cancelled=1"))
	if err != nil {
		return "", unconfirmed(err)
	}
	return apiwrite.String(session.Get("url")), nil
}

// customer is the Stripe customer of the team. The key gives a repeated request the same customer.
func (c checkout) customer(subscription *models.Subscription) (string, error) {
	if subscription != nil && phpvalue.OrEmpty(subscription.StripeCustomerID) != "" {
		return phpvalue.OrEmpty(subscription.StripeCustomerID), nil
	}
	team := strconv.FormatInt(c.Team.ID, 10)
	client := c.client
	client.Key = "coolify-team-" + team + "-customer"
	made, err := client.Do(c, "POST", "customers", form("email", c.User.Email, "metadata[team_id]", team))
	if err != nil {
		return "", unconfirmed(err)
	}
	id := apiwrite.String(made.Get("id"))
	if subscription != nil {
		return id, c.billing.Change(c, subscription, "stripe_customer_id", id)
	}
	return id, c.Write(func(u *apiwrite.Unit) error {
		_, err := models.Create[models.Subscription](u.Ctx, apiwrite.M("team_id", c.Team.ID, "stripe_customer_id", id))
		return err
	})
}

// refuseSecond refuses the checkout when the customer has a subscription that did not end.
func (c checkout) refuseSecond(customer string) error {
	filter := form("customer", customer, "limit", "10", "status", "all")
	for {
		page, err := c.client.Do(c, "GET", "subscriptions", filter)
		if err != nil {
			return unconfirmed(err)
		}
		list := stripe.Data(page)
		for _, subscription := range list {
			state := apiwrite.String(subscription.Get("status"))
			text, blocks := blockingStates[state]
			if !blocks {
				continue
			}
			if state != "active" && state != "trialing" {
				if portal, err := portalURL(c.Context, c.client, customer); err == nil && portal != "" {
					text += ` <a href="` + serversetup.EscapeHTML(portal) + `" target="_blank" rel="noopener noreferrer" class="underline">Open billing portal</a>`
				}
			}
			return refusedCheckout(text)
		}
		if len(list) == 0 || page.Get("has_more") != true {
			return nil
		}
		filter.Set("starting_after", apiwrite.String(list[len(list)-1].Get("id")))
	}
}

func portalURL(c *webauth.Context, client stripe.Client, customer string) (string, error) {
	session, err := client.Do(c, "POST", "billing_portal/sessions", form("customer", customer, "return_url", c.RouteURL("subscription.show")))
	if err != nil {
		return "", errors.New("cannot open the billing portal: " + err.Error())
	}
	return apiwrite.String(session.Get("url")), nil
}

package hooks

import (
	"context"
	"log"
	"net/url"
	"slices"

	"app/internal/apiwrite"
	"app/internal/handoff"
	"app/internal/live"
	"app/internal/stripe"
)

// Billing changes the subscriptions of teams for the jobs and the commands.
type Billing = billing

// NewBilling uses the Stripe account of this installation.
func NewBilling(d *live.Deps) Billing { return billingOf(d) }

// Stripe calls the API of Stripe.
func (b Billing) Stripe() stripe.Client { return b.stripe }

// End is Team::subscriptionEnded().
func (b Billing) End(ctx context.Context, team int64, subscription *apiwrite.Record) error {
	return b.ended(ctx, team, subscription)
}

// Of is the subscription of a team, or nil.
func (b Billing) Of(ctx context.Context, team int64) (*apiwrite.Record, error) {
	return b.find(ctx, "team_id=$1", team)
}

// Change saves the columns at once, so a later error does not undo them.
func (b Billing) Change(ctx context.Context, subscription *apiwrite.Record, pairs ...any) error {
	return b.update(ctx, subscription, pairs...)
}

// MinServers and MaxServers are the limits of UpdateSubscriptionQuantity.
const MinServers, MaxServers = 2, 100

// ClampServers is the server limit for a quantity from Stripe.
func ClampServers(quantity any) int64 {
	if quantity == nil {
		return MinServers
	}
	return max(MinServers, min(apiwrite.Int(quantity), MaxServers))
}

// LimitServers saves the server limit of a team, and disables the servers above it.
func (b Billing) LimitServers(ctx context.Context, id, limit int64) error {
	team, err := b.one(ctx, "team", "id=$1", id)
	if err != nil || team == nil {
		return err
	}
	return b.limitServers(ctx, team, limit)
}

func (b billing) limitServers(ctx context.Context, team *apiwrite.Record, limit int64) error {
	err := b.Write.InTx(ctx, func(u *apiwrite.Unit) error {
		if err := team.Set("custom_server_limit", limit); err != nil {
			return err
		}
		return u.Save(team)
	})
	if err != nil {
		return err
	}
	return b.push(ctx, "ServerLimitCheckJob", 0, handoff.Args{"team": handoff.Model("Team", team.ID())})
}

// Open is FindOpenStripeSubscriptions: the subscriptions that did not end, of the customers and of every customer with one of
// the emails. One email can have more than one Stripe customer.
func (b Billing) Open(ctx context.Context, emails []string, customerIDs ...string) ([]*apiwrite.Map, error) {
	client := stripe.Client{HTTP: b.HTTP, Retries: 2}
	var ids, addresses []string
	add := func(list *[]string, values ...string) {
		for _, value := range values {
			if value != "" && value != "0" && !slices.Contains(*list, value) {
				*list = append(*list, value)
			}
		}
	}
	add(&ids, customerIDs...)
	for _, email := range emails {
		// The email filter of Stripe is case-sensitive.
		add(&addresses, email, apiwrite.Lower(email))
	}
	for _, address := range addresses {
		found, err := client.All(ctx, customers, url.Values{"email": {address}})
		if err != nil {
			return nil, err
		}
		for _, other := range found {
			add(&ids, apiwrite.String(other.Get("id")))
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

// Cancel is CancelSubscription::cancelById(). A subscription that ended at Stripe counts as cancelled.
func (b Billing) Cancel(ctx context.Context, id string) (bool, error) {
	if !b.Instance.Cloud {
		return false, nil
	}
	remote, err := b.stripe.Get(ctx, subscriptions, id)
	switch {
	case stripe.Missing(err):
		err = nil
	case err == nil && remote.Get("status") != "canceled" && remote.Get("status") != "incomplete_expired":
		_, err = b.stripe.Delete(ctx, subscriptions, id)
	}
	if err != nil {
		log.Print("cannot cancel a Stripe subscription")
		return false, nil
	}
	var stored []*apiwrite.Record
	err = b.Write.InTx(ctx, func(u *apiwrite.Unit) (err error) {
		stored, err = u.List("subscription", "id", "stripe_subscription_id=$1", id)
		return err
	})
	if err != nil {
		return false, err
	}
	for _, subscription := range stored {
		team, err := b.team(ctx, subscription)
		if err != nil {
			return false, err
		}
		if team != nil {
			if err := b.ended(ctx, team.ID(), subscription); err != nil {
				return false, err
			}
		}
	}
	return true, nil
}

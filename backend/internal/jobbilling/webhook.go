package jobbilling

import (
	"encoding/json"
	"errors"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Events are synthetic objects from a verified webhook. This handler does
// not accept network requests or verify webhook signatures.
type event struct {
	Type string `json:"type"`
	Data struct {
		Object object `json:"object"`
	} `json:"data"`
}
type item struct {
	Subscription string `json:"subscription"`
	Plan         struct {
		ID string `json:"id"`
	} `json:"plan"`
	Price struct {
		Lookup string `json:"lookup_key"`
	} `json:"price"`
	Quantity int `json:"quantity"`
}
type object struct {
	Charge       string `json:"charge"`
	ID           string `json:"id"`
	Mode         string `json:"mode"`
	Customer     string `json:"customer"`
	Subscription string `json:"subscription"`
	Intent       string `json:"payment_intent"`
	Status       string `json:"status"`
	Reference    string `json:"client_reference_id"`
	Cancel       bool   `json:"cancel_at_period_end"`
	Plan         struct {
		ID string `json:"id"`
	} `json:"plan"`
	Items struct {
		Data []item `json:"data"`
	} `json:"items"`
	Lines struct {
		Data []item `json:"data"`
	} `json:"lines"`
	Metadata struct {
		Team json.Number `json:"team_id"`
		User json.Number `json:"user_id"`
	} `json:"metadata"`
	Expiration struct {
		Recovery struct {
			URL string `json:"url"`
		} `json:"recovery"`
	} `json:"after_expiration"`
	Cancellation struct {
		Feedback string `json:"feedback"`
		Comment  string `json:"comment"`
	} `json:"cancellation_details"`
}

var reference = regexp.MustCompile(`^([0-9]+):([0-9]+)$`)

func (t *team) admin(id int64) bool {
	return slices.ContainsFunc(t.Members, func(m member) bool { return m.ID == id && m.admin() })
}

func (t *team) firstOrCreate(customerID, remoteID string, now time.Time) *subscription {
	if len(t.Subscriptions) == 0 {
		t.Subscriptions = append(t.Subscriptions, subscription{ID: 1, Customer: customerID, RemoteID: remoteID, Created: now})
	}
	return &t.Subscriptions[0]
}

func (t *team) find(customerID, remoteID string) *subscription {
	var first *subscription
	for i := range t.Subscriptions {
		s := &t.Subscriptions[i]
		if s.Customer != customerID || customerID == "" {
			continue
		}
		if first == nil {
			first = s
		}
		if remoteID != "" && s.RemoteID == remoteID {
			return s
		}
	}
	return first
}

func checkout(t *team, j request, now time.Time) []capture {
	d := j.Event.Data.Object
	m := reference.FindStringSubmatch(d.Reference)
	if d.Mode != "subscription" || m == nil {
		return nil
	}
	user, ue := strconv.ParseInt(m[1], 10, 64)
	id, te := strconv.ParseInt(m[2], 10, 64)
	if ue != nil || te != nil || id != *j.TeamID || !t.admin(user) {
		return nil
	}
	if j.Event.Type == "checkout.session.completed" {
		if strings.TrimSpace(d.Subscription) != "" && d.Customer != "" {
			s := t.firstOrCreate(d.Customer, d.Subscription, now)
			s.Customer, s.RemoteID, s.Paid, s.PastDue = d.Customer, d.Subscription, true, false
		}
		return nil
	}
	if !t.Cloud {
		return nil
	}
	claimed := false
	for i := range t.Subscriptions {
		s := &t.Subscriptions[i]
		if !s.Paid && (s.Reminded == nil || s.Reminded.Before(now.AddDate(0, 0, -7))) {
			s.Reminded = &now
			claimed = true
		}
	}
	if !claimed {
		return nil
	}
	url := d.Expiration.Recovery.URL
	if url == "" {
		url = "/subscription/new"
	}
	return []capture{{kind: "SubscriptionCheckoutReminderJob", userID: &user, detail: url}}
}

func webhook(t *team, j request, now time.Time) ([]capture, error) {
	d := j.Event.Data.Object
	if d.Metadata.Team != "" {
		id, err := d.Metadata.Team.Int64()
		if err != nil || id != *j.TeamID {
			return nil, errors.New("mismatched billing team")
		}
	}
	switch j.Event.Type {
	case "radar.early_fraud_warning.created":
		return fraudWarning(t, d)
	case "checkout.session.completed", "checkout.session.expired":
		return checkout(t, j, now), nil
	case "payment_intent.payment_failed":
		return nil, nil
	case "invoice.payment_failed", "invoice.paid":
		s := t.find(d.Customer, "")
		if s == nil {
			return nil, nil
		}
		if j.Event.Type == "invoice.paid" {
			if len(d.Lines.Data) > 0 && slices.Contains(t.ExcludedPlans, d.Lines.Data[0].Plan.ID) {
				return nil, nil
			}
			r := t.Customers[d.Customer].lookup(s.RemoteID)
			switch r.Status {
			case "active", "past_due":
				s.Paid, s.PastDue = true, r.Status == "past_due"
				return nil, nil
			case "canceled", "incomplete_expired", "unpaid":
				return []capture{{kind: "InternalNotification", detail: "paid invoice on inactive subscription"}}, nil
			default:
				pending := []capture{{kind: "VerifyStripeSubscriptionStatusJob", subscriptionID: &s.ID, delay: 20 * time.Second}}
				if s.RemoteID != "" && r.Status == "" {
					pending = append(pending, capture{kind: "InternalNotification", detail: "subscription lookup failed"})
				}
				return pending, nil
			}
		}
		if s.Paid {
			return nil, nil
		}
		warning := capture{kind: "SubscriptionInvoiceFailedJob"}
		if intent, ok := t.PaymentIntents[d.Intent]; ok && d.Intent != "" {
			switch intent {
			case "processing", "succeeded", "requires_action", "requires_confirmation":
				return nil, nil
			}
			if now.Sub(s.Created).Abs() < 5*time.Minute {
				warning.delay = time.Minute
			}
		}
		return []capture{warning}, nil
	case "customer.subscription.created":
		user, err := d.Metadata.User.Int64()
		if d.Metadata.Team == "" || err != nil || !t.admin(user) || d.Customer == "" || d.ID == "" {
			return []capture{{kind: "InternalNotification", detail: "invalid subscription owner"}}, nil
		}
		s := t.firstOrCreate(d.Customer, d.ID, now)
		if s.Customer != d.Customer {
			return []capture{{kind: "InternalNotification", detail: "customer mismatch"}}, nil
		}
		if s.RemoteID == "" {
			s.RemoteID = d.ID
		}
		return nil, nil
	case "customer.subscription.deleted":
		if d.ID == "" {
			return nil, errors.New("missing deleted subscription ID")
		}
		s := t.find(d.Customer, d.ID)
		if s != nil && s.RemoteID == d.ID {
			return t.end(s), nil
		}
		for i := range t.Subscriptions {
			row := &t.Subscriptions[i]
			if row.Customer == d.Customer && d.Customer != "" && row.RemoteID == "" && row.Paid {
				return []capture{{kind: "VerifyStripeSubscriptionStatusJob", subscriptionID: &row.ID}}, nil
			}
		}
		return nil, nil
	case "customer.subscription.updated":
		return updateSubscription(t, d, now)
	default:
		return nil, errors.New("unsupported synthetic billing event")
	}
}

func updateSubscription(t *team, d object, now time.Time) ([]capture, error) {
	var first item
	if len(d.Items.Data) > 0 {
		first = d.Items.Data[0]
	}
	id, plan := d.ID, d.Plan.ID
	if first.Subscription != "" {
		id = first.Subscription
	}
	if first.Plan.ID != "" {
		plan = first.Plan.ID
	}
	if id == "" || d.Customer == "" {
		return nil, errors.New("missing billing identifiers")
	}
	if slices.Contains(t.ExcludedPlans, plan) {
		return nil, nil
	}
	s := t.find(d.Customer, id)
	if s == nil {
		if d.Status == "incomplete_expired" || d.Metadata.Team == "" {
			return []capture{{kind: "InternalNotification", detail: "missing subscription"}}, nil
		}
		s = t.firstOrCreate(d.Customer, id, now)
	}
	// Do not change a paying row on an event for a different subscription.
	if s.Customer != d.Customer || (s.paying() && s.RemoteID != "" && s.RemoteID != id) {
		return nil, nil
	}
	var out []capture
	if strings.Contains(first.Price.Lookup, "dynamic") {
		t.ServerLimit = max(2, min(100, first.Quantity))
		out = append(out, capture{kind: "ServerLimitCheckJob"})
	}
	s.Feedback, s.Comment, s.Plan, s.Cancel = d.Cancellation.Feedback, d.Cancellation.Comment, plan, d.Cancel
	if s.RemoteID == "" && s.Paid {
		out = append(out, capture{kind: "VerifyStripeSubscriptionStatusJob", subscriptionID: &s.ID})
	}
	if s.RemoteID == id {
		switch d.Status {
		case "paused", "incomplete_expired":
			s.Paid = false
		case "past_due":
			s.PastDue = true
		case "unpaid":
			out = append(out, t.end(s)...)
		case "active":
			s.Paid, s.PastDue = true, false
		}
	}
	return out, nil
}

// Capture the proposed actions only. The fixture contains the customer
// lookup and owner IDs of other subscriptions with the same billing email.
// A matching email alone does not establish a shared owner.
func fraudWarning(t *team, d object) ([]capture, error) {
	charged := t.IntentCustomers[d.Intent]
	source, ok := t.Customers[charged]
	if d.Intent == "" || !ok || t.find(charged, "") == nil {
		return nil, errors.New("missing team payment intent")
	}
	var out []capture
	if d.Charge != "" {
		out = append(out, capture{kind: "RefundCharge", detail: d.Charge})
	}
	ids := map[string]bool{}
	for id, c := range t.Customers {
		if id != charged && (source.Email == "" || c.Email != source.Email && c.Email != lowerASCII(source.Email)) {
			continue
		}
		for _, r := range c.Subscriptions {
			if r.ID == "" || r.Status == "canceled" || r.Status == "incomplete_expired" {
				continue
			}
			if id != charged && !slices.ContainsFunc(t.Members, func(m member) bool { return m.Role == "owner" && slices.Contains(r.OwnerIDs, m.ID) }) {
				continue
			}
			ids[r.ID] = true
		}
	}
	for _, s := range t.Subscriptions {
		if s.Customer == charged && s.RemoteID != "" {
			ids[s.RemoteID] = true
		}
	}
	if !t.Cloud || len(ids) == 0 {
		return append(out, capture{kind: "InternalNotification", detail: "no cancellations"}), nil
	}
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		out = append(out, capture{kind: "CancelSubscription", detail: id})
	}
	return out, nil
}

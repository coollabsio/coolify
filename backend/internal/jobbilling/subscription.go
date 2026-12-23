package jobbilling

import (
	"errors"
	"slices"
	"strings"
	"time"
)

// All data belongs to one synthetic team. Lists of provider subscriptions
// and invoices are in provider order, newest first.
type team struct {
	Cloud           bool                `json:"cloud"`
	Members         []member            `json:"members"`
	Subscriptions   []subscription      `json:"subscriptions"`
	Customers       map[string]customer `json:"customers"`
	IntentCustomers map[string]string   `json:"intent_customers"`
	PaymentIntents  map[string]string   `json:"payment_intents"`
	ExcludedPlans   []string            `json:"excluded_plans"`
	ServerLimit     int                 `json:"server_limit"`
}

type member struct {
	ID   int64  `json:"id"`
	Role string `json:"role"`
}

func (m member) admin() bool { return m.Role == "owner" || m.Role == "admin" }

type subscription struct {
	ID         int64      `json:"id"`
	Customer   string     `json:"stripe_customer_id"`
	RemoteID   string     `json:"stripe_subscription_id"`
	Paid       bool       `json:"stripe_invoice_paid"`
	PastDue    bool       `json:"stripe_past_due"`
	Cancel     bool       `json:"stripe_cancel_at_period_end"`
	TrialEnded bool       `json:"stripe_trial_already_ended"`
	Created    time.Time  `json:"created_at"`
	Reminded   *time.Time `json:"stripe_checkout_reminder_sent_at"`
	Plan       string     `json:"stripe_plan_id"`
	Feedback   string     `json:"stripe_feedback"`
	Comment    string     `json:"stripe_comment"`
}

type customer struct {
	Email         string    `json:"email"`
	Portal        string    `json:"portal_url"`
	Subscriptions []remote  `json:"subscriptions"`
	Invoices      []invoice `json:"invoices"`
}
type remote struct {
	OwnerIDs []int64 `json:"owner_ids"`
	ID       string  `json:"id"`
	Status   string  `json:"status"`
	Cancel   bool    `json:"cancel_at_period_end"`
}
type invoice struct {
	Subscription string `json:"subscription"`
	Paid         bool   `json:"paid"`
	Created      int64  `json:"created"`
}

func (s subscription) paying() bool { return s.Paid || s.PastDue }
func (c customer) lookup(id string) remote {
	for _, r := range c.Subscriptions {
		if r.ID == id && id != "" {
			return r
		}
	}
	return remote{}
}

func (t *team) end(s *subscription) []capture {
	s.RemoteID = ""
	s.Cancel, s.Paid, s.PastDue, s.TrialEnded = false, false, false, false
	if slices.ContainsFunc(t.Subscriptions, subscription.paying) {
		return nil
	}
	return []capture{{kind: "MarkTeamServersUnreachable"}}
}

func verifyStatus(t *team, j request, _ time.Time) ([]capture, error) {
	for i := range t.Subscriptions {
		s := &t.Subscriptions[i]
		if s.ID != j.SubscriptionID || s.ID <= 0 {
			continue
		}
		c := t.Customers[s.Customer]
		if s.RemoteID == "" && s.Customer != "" && len(c.Subscriptions) > 0 {
			s.RemoteID = c.Subscriptions[0].ID
			for _, r := range c.Subscriptions[:min(10, len(c.Subscriptions))] {
				if r.Status == "active" || r.Status == "past_due" {
					s.RemoteID = r.ID
					break
				}
			}
		}
		if s.RemoteID == "" {
			return nil, nil
		}
		r := c.lookup(s.RemoteID)
		switch r.Status {
		case "active", "past_due":
			s.Paid = true
			s.PastDue = r.Status == "past_due"
			s.Cancel = r.Cancel
			return nil, nil
		case "canceled", "incomplete_expired", "unpaid":
			return t.end(s), nil
		default:
			return []capture{{kind: "InternalNotification", detail: "unverified subscription status"}}, nil
		}
	}
	return nil, errors.New("subscription missing from billing team")
}

func invoiceFailed(t *team, _ request, now time.Time) ([]capture, error) {
	if len(t.Subscriptions) == 0 {
		return nil, errors.New("billing portal unavailable")
	}
	s := &t.Subscriptions[0]
	c := t.Customers[s.Customer]
	r := c.lookup(s.RemoteID)
	switch r.Status {
	case "active", "trialing":
		if !s.Paid {
			s.Paid, s.PastDue = true, false
		}
		return nil, nil
	case "": // A failed retrieval cannot prove payment.
	default:
		n := 0
		for _, inv := range c.Invoices {
			if inv.Subscription != s.RemoteID {
				continue
			}
			if inv.Paid && inv.Created > now.Unix()-3600 {
				s.Paid, s.PastDue = true, false
				return nil, nil
			}
			n++
			if n == 3 {
				break
			}
		}
	}
	if c.Portal == "" {
		return nil, errors.New("billing portal unavailable")
	}
	var out []capture
	for _, m := range t.Members {
		if m.admin() {
			out = append(out, capture{kind: "subscription-invoice-failed", userID: &m.ID, detail: c.Portal})
		}
	}
	return out, nil
}

// PHP strtolower folds ASCII only. Do not equate distinct international
// mailbox names when authorizing a customer email update.
func lowerASCII(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

func updateEmail(t *team, j request, _ time.Time) ([]capture, error) {
	if !t.Cloud || len(t.Subscriptions) == 0 || j.UserID == nil {
		return nil, nil
	}
	if !slices.ContainsFunc(t.Members, func(m member) bool { return m.ID == *j.UserID && m.Role == "owner" }) {
		return nil, nil
	}
	id := t.Subscriptions[0].Customer
	if id == "" {
		return nil, nil
	}
	c, ok := t.Customers[id]
	if !ok {
		return nil, errors.New("customer lookup failed")
	}
	if j.OldEmail == "" || lowerASCII(j.OldEmail) != lowerASCII(c.Email) {
		return nil, nil
	}
	if j.NewEmail == "" {
		return nil, errors.New("missing updated email")
	}
	c.Email = j.NewEmail
	t.Customers[id] = c
	return []capture{{kind: "UpdateCustomerEmail", userID: j.UserID, detail: j.NewEmail}}, nil
}

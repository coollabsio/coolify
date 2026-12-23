package jobbilling

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

var now = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

func fixture(t *testing.T) team {
	t.Helper()
	raw, err := os.ReadFile("testdata/team.json")
	if err != nil {
		t.Fatal(err)
	}
	var state team
	if err = json.Unmarshal(raw, &state); err != nil {
		t.Fatal(err)
	}
	return state
}

func eventFor(kind string, d object) request {
	id := int64(1)
	j := request{TeamID: &id}
	j.Event.Type = kind
	j.Event.Data.Object = d
	return j
}

func TestVerifyFindsActiveOrPastDueBeforeCanceled(t *testing.T) {
	f := fixture(t)
	s := &f.Subscriptions[0]
	s.RemoteID = ""
	out, err := verifyStatus(&f, request{SubscriptionID: 3}, now)
	if err != nil || len(out) != 0 || s.RemoteID != "current" || !s.Paid || !s.PastDue || !s.Cancel {
		t.Fatal("failed to restore customer subscription")
	}
	if _, err = verifyStatus(&f, request{SubscriptionID: 4}, now); err == nil {
		t.Fatal("accepted another team's subscription")
	}
}

func TestEndOnlyRecordedSubscription(t *testing.T) {
	for _, status := range []string{"canceled", "incomplete_expired", "unpaid"} {
		t.Run(status, func(t *testing.T) {
			f := fixture(t)
			f.Customers["customer"].Subscriptions[1].Status = status
			f.Subscriptions[0].Paid = true
			f.Subscriptions = append(f.Subscriptions, subscription{ID: 5, Paid: true})
			out, err := verifyStatus(&f, request{SubscriptionID: 3}, now)
			if err != nil || len(out) != 0 || f.Subscriptions[0].paying() || f.Subscriptions[0].RemoteID != "" || !f.Subscriptions[1].Paid {
				t.Fatal("ending one row affected another paying row")
			}
			f.Subscriptions[0].RemoteID = "current"
			f.Subscriptions[1].Paid = false
			out, err = verifyStatus(&f, request{SubscriptionID: 3}, now)
			if err != nil || len(out) != 1 || out[0].kind != "MarkTeamServersUnreachable" {
				t.Fatal("last subscription did not end")
			}
		})
	}
}

func TestInvoiceMustBeRecentAndMatchSubscription(t *testing.T) {
	for _, tc := range []struct {
		name, id string
		age      int64
		skip     int
		paid     bool
	}{
		{"previous", "former", 1, 0, false},
		{"cutoff", "current", 3600, 0, false},
		{"recent", "current", 3599, 2, true},
		{"fourth", "current", 60, 3, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := fixture(t)
			c := f.Customers["customer"]
			for range tc.skip {
				c.Invoices = append(c.Invoices, invoice{Subscription: "current"})
			}
			c.Invoices = append(c.Invoices, invoice{Subscription: tc.id, Created: now.Unix() - tc.age, Paid: true})
			f.Customers["customer"] = c
			out, err := invoiceFailed(&f, request{}, now)
			if err != nil || f.Subscriptions[0].Paid != tc.paid {
				t.Fatal("wrong payment decision")
			}
			if tc.paid {
				if len(out) != 0 {
					t.Fatal("sent paid invoice warning")
				}
			} else if len(out) != 2 || *out[0].userID != 41 || *out[1].userID != 42 {
				t.Fatal("warning must reach only owner and admin")
			}
		})
	}
}

func TestCheckoutClaimAndExpiry(t *testing.T) {
	data, err := os.ReadFile("../../../tests/Fixtures/stripe/checkout.session.expired.json")
	if err != nil {
		t.Fatal(err)
	}
	f := fixture(t)
	j := eventFor("", object{})
	if err = json.Unmarshal(data, &j.Event); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"41", "43:1", "41:2", "41:1:2", "40:1"} {
		j.Event.Data.Object.Reference = ref
		if out, err := webhook(&f, j, now); err != nil || len(out) != 0 {
			t.Fatal("accepted a foreign or invalid checkout")
		}
	}
	j.Event.Data.Object.Reference = "41:1"
	out, err := webhook(&f, j, now)
	if err != nil || len(out) != 1 || *out[0].userID != 41 || out[0].detail != j.Event.Data.Object.Expiration.Recovery.URL {
		t.Fatal("missing recovery reminder")
	}
	out, err = webhook(&f, j, now.AddDate(0, 0, 7))
	if err != nil || len(out) != 0 {
		t.Fatal("double reminder")
	}
	j.Event.Data.Object.Expiration.Recovery.URL = ""
	out, err = webhook(&f, j, now.AddDate(0, 0, 7).Add(time.Second))
	if err != nil || len(out) != 1 || out[0].detail != "/subscription/new" {
		t.Fatal("missing fallback reminder")
	}
}

func TestCheckoutIgnoresUnrelatedAndLateEvents(t *testing.T) {
	f := fixture(t)
	j := eventFor("checkout.session.completed", object{Customer: "customer", Subscription: "paid", Reference: "41:1", Mode: "payment"})
	checkout(&f, j, now)
	if f.Subscriptions[0].Paid {
		t.Fatal("one-time payment granted a subscription")
	}
	j.Event.Data.Object.Mode = "subscription"
	checkout(&f, j, now)
	if !f.Subscriptions[0].Paid || f.Subscriptions[0].RemoteID != "paid" {
		t.Fatal("checkout failed")
	}
	d := object{Customer: "customer", ID: "previous", Status: "unpaid"}
	d.Metadata.Team = "1"
	d.Metadata.User = "41"
	for _, event := range []string{"customer.subscription.created", "customer.subscription.updated", "customer.subscription.deleted"} {
		out, err := webhook(&f, eventFor(event, d), now)
		if err != nil || len(out) != 0 || !f.Subscriptions[0].Paid || f.Subscriptions[0].RemoteID != "paid" {
			t.Fatalf("late %s changed payment", event)
		}
	}
}

func TestQuantityAndSubscriptionStatus(t *testing.T) {
	f := fixture(t)
	var i item
	i.Price.Lookup = "dynamic_monthly"
	i.Plan.ID = "plan"
	i.Subscription = "current"
	d := object{Customer: "customer", Status: "active"}
	for quantity, want := range map[int]int{1: 2, 3: 3, 101: 100} {
		i.Quantity = quantity
		d.Items.Data = []item{i}
		out, err := webhook(&f, eventFor("customer.subscription.updated", d), now)
		if err != nil || len(out) != 1 || out[0].kind != "ServerLimitCheckJob" || f.ServerLimit != want || !f.Subscriptions[0].Paid {
			t.Fatalf("failed quantity %d", quantity)
		}
	}
	d.Status = "unpaid"
	d.Items.Data[0].Plan.ID = "excluded"
	out, err := webhook(&f, eventFor("customer.subscription.updated", d), now)
	if err != nil || len(out) != 0 || !f.Subscriptions[0].Paid {
		t.Fatal("processed an excluded plan")
	}
}

func TestFailedInvoicePaymentIntent(t *testing.T) {
	f := fixture(t)
	j := eventFor("invoice.payment_failed", object{Customer: "customer", Intent: "pending"})
	out, err := webhook(&f, j, now)
	if err != nil || len(out) != 0 {
		t.Fatal("premature failure during processing")
	}
	j.Event.Data.Object.Intent = "declined"
	out, err = webhook(&f, j, now)
	if err != nil || len(out) != 1 || out[0].delay != time.Minute {
		t.Fatal("new subscription needs a delay")
	}
	out, err = webhook(&f, j, now.Add(2*time.Minute))
	if err != nil || len(out) != 1 || out[0].delay != 0 {
		t.Fatal("five minute old subscription should dispatch immediately")
	}
}

func TestOwnerAndMatchingEmailRequired(t *testing.T) {
	f := fixture(t)
	owner, admin := int64(41), int64(42)
	for _, j := range []request{
		{UserID: &admin, OldEmail: "owner@example.test", NewEmail: "replacement@example.test"},
		{UserID: &owner, OldEmail: "stale@example.test", NewEmail: "replacement@example.test"},
	} {
		out, err := updateEmail(&f, j, now)
		if err != nil || len(out) != 0 || f.Customers["customer"].Email != "owner@example.test" {
			t.Fatal("invalid update changed customer")
		}
	}
	f.Cloud = false
	out, err := updateEmail(&f, request{UserID: &owner, OldEmail: "owner@example.test", NewEmail: "replacement@example.test"}, now)
	if err != nil || len(out) != 0 {
		t.Fatal("self-hosted update reached Stripe")
	}
}

func TestFraudWarningRequiresSharedOwnership(t *testing.T) {
	f := fixture(t)
	f.IntentCustomers = map[string]string{"pi": "customer"}
	f.Customers["other"] = customer{
		Email: "owner@example.test",
		Subscriptions: []remote{
			{ID: "shared", Status: "active", OwnerIDs: []int64{41}},
			{ID: "unrelated", Status: "active", OwnerIDs: []int64{42}},
			{ID: "ended", Status: "incomplete_expired", OwnerIDs: []int64{41}},
		},
	}
	j := eventFor("radar.early_fraud_warning.created", object{Charge: "charge", Intent: "pi"})
	out, err := webhook(&f, j, now)
	if err != nil || len(out) != 3 || out[0].kind != "RefundCharge" || out[0].detail != "charge" || out[1].kind != "CancelSubscription" || out[1].detail != "current" || out[2].kind != "CancelSubscription" || out[2].detail != "shared" {
		t.Fatal("wrong capture plan for duplicate email")
	}
}

func TestUnlinkedPaidSubscriptionQueuesVerification(t *testing.T) {
	f := fixture(t)
	f.Subscriptions[0].RemoteID = ""
	f.Subscriptions[0].Paid = true
	for _, kind := range []string{"customer.subscription.deleted", "customer.subscription.updated", "invoice.paid"} {
		out, err := webhook(&f, eventFor(kind, object{ID: "current", Customer: "customer", Status: "active"}), now)
		if err != nil || len(out) != 1 || out[0].kind != "VerifyStripeSubscriptionStatusJob" || *out[0].subscriptionID != 3 {
			t.Fatalf("missing verification for %s", kind)
		}
		if kind == "invoice.paid" && out[0].delay != 20*time.Second {
			t.Fatal("missing verification delay")
		}
	}
}

func TestVerificationKeepsExistingCustomerLink(t *testing.T) {
	f := fixture(t)
	d := object{ID: "new", Customer: "unrelated"}
	d.Metadata.Team = "1"
	d.Metadata.User = "41"
	out, err := webhook(&f, eventFor("customer.subscription.created", d), now)
	if err != nil || len(out) != 1 || out[0].kind != "InternalNotification" || f.Subscriptions[0].Customer != "customer" {
		t.Fatal("incorrect customer link")
	}
}

func TestEmailMatchFollowsPHPASCIIOnly(t *testing.T) {
	f := fixture(t)
	c := f.Customers["customer"]
	c.Email = "JÖRG@example.test"
	f.Customers["customer"] = c
	id := int64(41)
	out, err := updateEmail(&f, request{OldEmail: "jörg@example.test", NewEmail: "replacement@example.test", UserID: &id}, now)
	if err != nil || len(out) != 0 || f.Customers["customer"].Email != c.Email {
		t.Fatal("matched different non-ASCII customer email")
	}
}

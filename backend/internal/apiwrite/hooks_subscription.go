package apiwrite

func init() {
	// Subscription::booted(). ended_at starts the data retention period, and a past-due subscription still counts as paying.
	RegisterHook("subscription", "saving", func(u *Unit, rec *Record) error {
		switch {
		case Paying(rec):
			return rec.Set("ended_at", nil)
		case rec.Raw("ended_at") == nil:
			return rec.Set("ended_at", u.Now())
		}
		return nil
	})
}

// Paying is Subscription::isPaying().
func Paying(subscription *Record) bool {
	return Bool(subscription.Get("stripe_invoice_paid")) || Bool(subscription.Get("stripe_past_due"))
}

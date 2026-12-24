package notify

// InvoiceFailed is emails.subscription-invoice-failed.
func InvoiceFailed(portal string) Mail {
	return Mail{
		Subject: "Your last payment was failed for Coolify Cloud.",
		HTML:    layout("Your last invoice has failed to be paid for Coolify Cloud.\n\nPlease update payment details [here](" + e(portal) + ")."),
	}
}

// CheckoutReminder is emails.subscription-checkout-reminder.
func CheckoutReminder(checkout string) Mail {
	return email("Coolify: Finish subscribing to Coolify Cloud", "subscription-checkout-reminder", "checkoutUrl", checkout)
}

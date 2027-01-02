package models

import "time"

// Subscription is a row of subscriptions.
type Subscription struct {
	ID                           int64      `db:"id" json:"id"`
	TeamID                       int64      `db:"team_id" json:"team_id"`
	CreatedAt                    *time.Time `db:"created_at" json:"created_at"`
	UpdatedAt                    *time.Time `db:"updated_at" json:"updated_at"`
	StripeInvoicePaid            bool       `db:"stripe_invoice_paid" json:"stripe_invoice_paid"`
	StripeSubscriptionID         *string    `db:"stripe_subscription_id" json:"stripe_subscription_id"`
	StripeCustomerID             *string    `db:"stripe_customer_id" json:"stripe_customer_id"`
	StripeCancelAtPeriodEnd      bool       `db:"stripe_cancel_at_period_end" json:"stripe_cancel_at_period_end"`
	StripePlanID                 *string    `db:"stripe_plan_id" json:"stripe_plan_id"`
	StripeFeedback               *string    `db:"stripe_feedback" json:"stripe_feedback"`
	StripeComment                *string    `db:"stripe_comment" json:"stripe_comment"`
	StripeTrialAlreadyEnded      bool       `db:"stripe_trial_already_ended" json:"stripe_trial_already_ended"`
	StripePastDue                bool       `db:"stripe_past_due" json:"stripe_past_due"`
	StripeRefundedAt             *time.Time `db:"stripe_refunded_at" json:"stripe_refunded_at"`
	EndedAt                      *time.Time `db:"ended_at" json:"ended_at"`
	StripeCheckoutReminderSentAt *time.Time `db:"stripe_checkout_reminder_sent_at" json:"stripe_checkout_reminder_sent_at"`
}

func (Subscription) TableName() string  { return "subscriptions" }
func (Subscription) RecordKind() string { return "subscription" }

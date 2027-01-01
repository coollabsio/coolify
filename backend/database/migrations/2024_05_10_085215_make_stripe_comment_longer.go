package migrations

import "context"

func makeStripeCommentLonger(ctx context.Context) error {
	// PHP also refuses null here, which fails for a subscription without a comment. 2025_04_01_124212 allows null again.
	return exec(ctx, `
alter table "subscriptions"
    alter column "stripe_comment" type text,
    alter column "stripe_comment" drop default,
    alter column "stripe_comment" drop identity if exists
`)
}

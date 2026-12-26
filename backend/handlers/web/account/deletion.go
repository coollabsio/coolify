package account

import (
	"database/sql"
	"errors"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/accounts"
	"app/internal/apiwrite"
	"app/internal/jobs/hooks"
	"app/internal/phpserialize"
	"app/internal/stripe"
	"app/internal/webauth"
	"app/internal/webreply"
)

func BillingOf(c *webauth.Context) hooks.Billing { return hooks.NewBilling(webreply.Jobs(c)) }

// endingPlan is a Stripe subscription that ends with the account. The team is 0 when no team has it.
type endingPlan struct {
	id   string
	team int64
	name string
}

// endingPlans is DeleteUserAccount::subscriptionsToCancel(): the subscriptions of the teams that the user owns, and every open one
// at Stripe of the email and of the customers of these teams. A subscription of a team of somebody else stays.
func endingPlans(c *webauth.Context) ([]endingPlan, error) {
	if !c.Cloud() {
		return nil, nil
	}
	var plans []endingPlan
	var customers []string
	owned := []int64{}
	for _, team := range c.User.Teams() {
		if team.ID == 0 || team.Role != "owner" {
			continue
		}
		owned = append(owned, team.ID)
		err := webreply.RowsTemp(c, `SELECT COALESCE(stripe_subscription_id,''),COALESCE(stripe_customer_id,'') FROM subscriptions WHERE team_id=$1 ORDER BY id`, func(rows *sql.Rows) error {
			var id, customer string
			err := rows.Scan(&id, &customer)
			if id != "" {
				plans = append(plans, endingPlan{id, team.ID, team.Name})
			}
			customers = append(customers, customer)
			return err
		}, team.ID)
		if err != nil {
			return nil, err
		}
	}
	open, err := BillingOf(c).Open(c, []string{c.User.Email}, customers...)
	if err != nil {
		return nil, err
	}
	for _, subscription := range open {
		plan := endingPlan{id: apiwrite.String(subscription.Get("id"))}
		if slices.ContainsFunc(plans, func(known endingPlan) bool { return known.id == plan.id }) {
			continue
		}
		var recorded any // A subscription without a team is not one of the root team 0.
		if id, err := strconv.ParseInt(apiwrite.String(stripe.Field(subscription, "metadata.team_id")), 10, 64); err == nil {
			recorded = id
		}
		err := c.App.DB.QueryRowContext(c, `SELECT id,name FROM teams WHERE id=COALESCE((SELECT team_id FROM subscriptions WHERE stripe_subscription_id=$1 LIMIT 1),$2::bigint)`, plan.id, recorded).Scan(&plan.team, &plan.name)
		if errors.Is(err, sql.ErrNoRows) {
			plans = append(plans, plan)
			continue
		}
		if err != nil {
			return nil, err
		}
		if slices.Contains(owned, plan.team) {
			plans = append(plans, plan)
		}
	}
	return plans, nil
}

// endingPlanTexts says which subscriptions end. The page asks Stripe at most once a minute, also while Stripe is down. cancelled is
// the team whose subscription the page itself announces, or 0.
func endingPlanTexts(c *webauth.Context, cancelled int64) ([]string, error) {
	if !c.Cloud() {
		return nil, nil
	}
	key := c.App.CachePrefix + "account-deletion-subscriptions:" + strconv.FormatInt(c.User.ID, 10) + ":"
	if cancelled != 0 {
		key += strconv.FormatInt(cancelled, 10)
	}
	texts := []string{}
	if raw, err := c.App.Redis.Get(c, key).Result(); err == nil {
		if stored, err := phpserialize.FromCache(raw); err == nil {
			for _, item := range stored.Items() {
				text, _ := item.Value.Str()
				texts = append(texts, text)
			}
			return texts, nil
		}
	}
	plans, err := endingPlans(c)
	if c.Err() != nil {
		return nil, c.Err()
	}
	if err != nil {
		log.Printf("web: cannot list the subscriptions of an account: %v", err)
		texts = append(texts, "Every subscription of your teams and your email will be cancelled immediately. This is required.")
	}
	for _, plan := range plans {
		text := "The Stripe subscription " + plan.id + " of your email, which is not linked to a team, will be cancelled immediately. This is required."
		if plan.name != "" {
			text = `The subscription of the team "` + plan.name + `" will be cancelled immediately. This is required.`
		}
		if (plan.team == 0 || plan.team != cancelled) && !slices.Contains(texts, text) {
			texts = append(texts, text)
		}
	}
	stored := phpserialize.List()
	for _, text := range texts {
		stored.Append(phpserialize.Text(text))
	}
	return texts, c.App.Redis.Set(c, key, stored.ForCache(), time.Minute).Err()
}

// DeletionTexts gives why the user cannot delete the own account, or what the user confirms.
func DeletionTexts(c *webauth.Context, cancelled int64) (blockers, actions []string, err error) {
	err = c.Write(func(u *apiwrite.Unit) (err error) {
		if blockers, err = accounts.Blockers(u, c.User.ID, cancelled); err == nil {
			actions, err = accounts.Actions(u, c.User.ID, cancelled)
		}
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	plans, err := endingPlanTexts(c, cancelled)
	return blockers, append(plans, actions...), err
}

// Delete is DeleteUserAccount::handle(), and ends the session. Its accounts.Refusal has a text for the user.
func Delete(c *webauth.Context, cancelled int64) error {
	blockers, err := Blockers(c, cancelled)
	if err != nil {
		return err
	}
	if len(blockers) > 0 {
		return accounts.Refusal(strings.Join(blockers, " "))
	}
	plans, err := endingPlans(c)
	if err != nil {
		return accounts.Refusal(err.Error())
	}
	billing := BillingOf(c)
	for _, plan := range plans {
		if done, err := billing.Cancel(c, plan.id); err != nil {
			return err
		} else if !done {
			owner := "your email"
			if plan.name != "" {
				owner = `the team "` + plan.name + `"`
			}
			return accounts.Refusal("Could not cancel the subscription of " + owner + ". Your account was not deleted. Please try again.")
		}
	}
	var teamPurged bool
	err = c.Write(func(u *apiwrite.Unit) (err error) {
		teamPurged, err = accounts.DeleteOwn(u, c.User.ID, c.Team.ID, cancelled)
		return err
	})
	if err != nil {
		return err
	}
	if teamPurged {
		c.Team = nil
		c.Session.Forget("currentTeam")
	}
	return c.SignOut()
}

func Blockers(c *webauth.Context, cancelled int64) (blockers []string, err error) {
	err = c.Write(func(u *apiwrite.Unit) (err error) {
		blockers, err = accounts.Blockers(u, c.User.ID, cancelled)
		return err
	})
	return blockers, err
}

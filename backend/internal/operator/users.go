package operator

import (
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"app/internal/accounts"
	"app/internal/apiwrite"
	"app/internal/jobs/hooks"
	"app/models"
)

func init() {
	add(Command{Name: "admin:delete-user", Input: `{email} {--dry-run : Preview what will be deleted without actually deleting} {--skip-stripe : Skip Stripe subscription cancellation}
 {--skip-resources : Stop when a team of the user still has resources} {--auto-confirm : Accepted for compatibility: there is only one question}
 {--force : Bypass the lock check and force deletion (use with caution)}`,
		Help: "Delete a user with the teams that have no other member, and their servers, resources, and subscriptions (works on cloud and self-hosted)", Run: deleteUser})
}

func deleteUser(c *Console) error {
	email := c.Text("email")
	var id int64
	var name, created string
	var verified, guarded bool
	err := c.DB.QueryRowContext(c, `SELECT id,COALESCE(name,''),COALESCE(created_at::text,''),email_verified_at IS NOT NULL,two_factor_confirmed_at IS NOT NULL FROM users WHERE email=$1`, email).
		Scan(&id, &name, &created, &verified, &guarded)
	if err != nil {
		return c.Fail("User with email '%s' not found.", email)
	}
	release, ok, err := c.cache().Lock(c, fmt.Sprintf("user_deletion_%d", id), 10*time.Minute)
	switch {
	case err != nil:
		return err
	case ok:
		defer release()
	case !c.Flag("force"):
		return c.Fail("Another deletion process is already running for this user.\nUse --force to bypass this lock (use with extreme caution).")
	default:
		c.Line("Another deletion process may be running. It continues because of --force.")
	}
	var plans []accounts.TeamPlan
	if err := c.Write.InTx(c, func(u *apiwrite.Unit) (err error) {
		plans, err = accounts.PlanRemoval(u, id)
		return err
	}); err != nil {
		return err
	}
	yes := map[bool]string{true: "Yes", false: "No"}
	c.Table([]string{"Property", "Value"}, [][]string{{"User ID", fmt.Sprint(id)}, {"Email", email}, {"Name", name}, {"Created", created}, {"Email Verified", yes[verified]}, {"2FA Enabled", yes[guarded]}})
	blocked, resources := false, 0
	for _, plan := range plans {
		text := map[string]string{accounts.DeletesTeam: "is deleted with its data", accounts.TransfersTeam: "gets an admin as its new owner", accounts.LeavesTeam: "loses the user", accounts.BlockedByTeam: "blocks the deletion"}[plan.Action]
		c.Line("Team %d %q (%s) %s. %s", plan.ID, plan.Name, plan.Role, text, plan.Problem)
		for _, server := range plan.Servers {
			c.Line("  - server %s", server)
		}
		for _, resource := range plan.Resources {
			c.Line("  - %s", resource)
		}
		blocked = blocked || plan.Action == accounts.BlockedByTeam
		resources += len(plan.Resources)
	}
	if blocked {
		return c.Fail("The user cannot be deleted. Solve the problems above first. Nothing was changed.")
	}
	if c.Flag("skip-resources") && resources > 0 {
		return c.Fail("The teams above still have %d %s. Delete them first, or run the command without --skip-resources. Nothing was changed.", resources, plural("resource", resources))
	}
	billing := hooks.NewBilling(c.Deps)
	var cancel []string
	if c.Instance.Cloud && !c.Flag("skip-stripe") {
		if cancel, err = c.subscriptionsOf(billing, email, plans); err != nil {
			return c.Fail("Cannot read the subscriptions at Stripe: %v\nNothing was changed. Use --skip-stripe to delete the user without them.", err)
		}
	}
	for _, id := range cancel {
		c.Line("The Stripe subscription %s ends immediately.", id)
	}
	c.Line("The containers on the servers keep running.")
	if c.Flag("dry-run") {
		c.Line("DRY RUN: no data was deleted.")
		return nil
	}
	answer, err := c.Ask("Type 'DELETE " + email + "' to delete all of this permanently")
	if err != nil {
		return err
	}
	if answer != "DELETE "+email {
		return c.Fail("Confirmation text does not match. Deletion cancelled.")
	}
	err = c.Write.InTx(c, func(u *apiwrite.Unit) error { return accounts.Remove(u, id) })
	if reason := accounts.Refusal(""); errors.As(err, &reason) {
		return c.Fail("%s Nothing was changed.", reason)
	}
	if err != nil {
		return fmt.Errorf("nothing was changed: %w", err)
	}
	log.Printf("operator: deleted user %d with admin:delete-user", id)
	c.Line("The user was deleted.")
	// Stripe has no transaction, so it comes after the commit.
	var failed []string
	for _, id := range cancel {
		if ok, err := billing.Cancel(c, id); err != nil || !ok {
			failed = append(failed, id)
			continue
		}
		c.Line("Cancelled the Stripe subscription %s.", id)
	}
	if len(failed) > 0 {
		log.Printf("operator: cancel these Stripe subscriptions of the deleted user %d by hand: %s", id, strings.Join(failed, ", "))
		return c.Fail("The user is deleted, but these subscriptions are still active. Cancel them at %ssubscriptions: %s", dashboard, strings.Join(failed, ", "))
	}
	return nil
}

// subscriptionsOf finds the open subscriptions of the deleted teams and of the email. The subscription of a team that stays is
// not cancelled. PHP looks for them after it deleted the teams, so it finds none.
func (c *Console) subscriptionsOf(billing hooks.Billing, email string, plans []accounts.TeamPlan) ([]string, error) {
	var customers, ids []string
	deleted := []int64{}
	for _, plan := range plans {
		if plan.Action != accounts.DeletesTeam {
			continue
		}
		deleted = append(deleted, plan.ID)
		found, err := models.Pluck[models.Subscription, string](c, "stripe_customer_id", "", "team_id=$1 AND stripe_customer_id IS NOT NULL", plan.ID)
		if err != nil {
			return nil, err
		}
		customers = append(customers, found...)
	}
	open, err := billing.Open(c, []string{email}, customers...)
	if err != nil {
		return nil, err
	}
	for _, subscription := range open {
		other, err := c.ofOtherTeam(subscription, deleted...)
		if err != nil {
			return nil, err
		}
		if !other {
			ids = append(ids, apiwrite.String(subscription.Get("id")))
		}
	}
	return ids, nil
}

// ofOtherTeam tells that the subscription is recorded for a team that exists and is not one of these teams. Without a record,
// the team in its metadata counts.
func (c *Console) ofOtherTeam(subscription *apiwrite.Map, teams ...int64) (other bool, err error) {
	var recorded any // No team is not the root team 0.
	if metadata, ok := subscription.Get("metadata").(*apiwrite.Map); ok {
		if id, err := strconv.ParseInt(apiwrite.String(metadata.Get("team_id")), 10, 64); err == nil {
			recorded = id
		}
	}
	err = c.DB.QueryRowContext(c, `SELECT EXISTS(SELECT 1 FROM teams WHERE id<>ALL($1) AND id=COALESCE((SELECT team_id FROM subscriptions WHERE stripe_subscription_id=$2 LIMIT 1),$3::bigint))`,
		teams, apiwrite.String(subscription.Get("id")), recorded).Scan(&other)
	return other, err
}

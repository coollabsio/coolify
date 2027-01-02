package operator

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/jobs/hooks"
	"app/internal/notify"
	"app/internal/phpvalue"
	"app/internal/remote"
	"app/internal/sqltext"
	"app/internal/stripe"
	"app/models"
)

func init() {
	add(Command{Name: "cloud:sync-stripe-subscriptions", Input: "{--fix : Actually fix discrepancies (default is check only)}",
		Help: "Sync subscription status with Stripe. By default only checks, use --fix to apply changes.", Run: onCloud(syncSubscriptions)})
	add(Command{Name: "cloud:fix-subscription", Input: `{--fix-canceled-subs : Fix canceled subscriptions in database} {--verify-all : Verify all active subscriptions against Stripe}
 {--fix-verified : Fix discrepancies found during verification} {--dry-run : Show what would be fixed without making changes} {--one : Only fix the first found subscription}
 {--csv= : Path of the CSV file that --verify-all writes (default: storage/app/subscription-verification-<date>.csv)}`,
		Help: "Fix Cloud subscriptions", Run: onCloud(fixSubscriptions)})
}

const dashboard = "https://dashboard.stripe.com/"

func running(status string) bool { return status == "active" || status == "past_due" }

// biller has the Stripe calls of the billing commands.
type biller struct {
	*Console
	hooks.Billing
}

func (c *Console) biller() biller { return biller{c, hooks.NewBilling(c.Deps)} }

func (b biller) status(id string) (string, *apiwrite.Map, error) {
	found, err := b.Stripe().Get(b.Context, "subscriptions", id)
	if err != nil {
		return "", nil, err
	}
	return apiwrite.String(found.Get("status")), found, nil
}

func (b biller) change(subscription *models.Subscription, pairs ...any) error {
	return b.Console.Write.InTx(b.Context, func(u *apiwrite.Unit) error {
		return models.Update(u.Ctx, subscription, apiwrite.M(pairs...))
	})
}

func (b biller) subscriptions(where sqltext.SQL, args ...any) ([]*models.Subscription, error) {
	return models.List[models.Subscription](b.Console.Write.Context(b.Context), "id", where, args...)
}

// listed gives the first page of a list.
func (b biller) listed(collection string, filter url.Values) ([]*apiwrite.Map, error) {
	page, err := b.Stripe().Do(b.Context, "GET", collection, filter)
	if err != nil {
		return nil, err
	}
	return stripe.Data(page), nil
}

type discrepancy struct {
	subscription *models.Subscription
	id           string // At Stripe.
	status       string
	resolution   string
	replacement  *models.Subscription // The row that ends instead of the deleted one.
}

var resolutions = map[string]string{
	"delete_stale": "Delete stale local row", "link_subscription": "Link the active Stripe subscription",
	"manual_review": "Manual review required", "end_subscription": "End local subscription",
}

type resubscribed struct {
	subscription                       *models.Subscription
	email, customer, old, id, newOwner string
	status                             string
	linked                             bool
}

// syncSubscriptions is SyncStripeSubscriptions.
func syncSubscriptions(c *Console) error {
	if config.Get().Billing.Provider != "stripe" {
		return c.Fail("Stripe is not configured.")
	}
	fix := c.Flag("fix")
	if fix {
		c.Line("Running with --fix: discrepancies will be corrected.")
	} else {
		c.Line("Running in check mode (no changes will be made). Use --fix to apply corrections.")
	}
	b := c.biller()
	// Paid rows without a subscription ID are included: no webhook can end them.
	paid, err := b.subscriptions("stripe_invoice_paid")
	if err != nil {
		return err
	}
	valid := map[string]string{} // The customer of each running subscription.
	var ids []string
	for _, status := range []string{"active", "past_due"} {
		list, err := b.Stripe().All(c, "subscriptions", url.Values{"status": {status}})
		if err != nil {
			return err
		}
		for _, subscription := range list {
			id := apiwrite.String(subscription.Get("id"))
			valid[id] = apiwrite.String(subscription.Get("customer"))
			ids = append(ids, id)
		}
	}
	var found []*discrepancy
	var moved []*resubscribed
	var problems []string
	fixed, manual := 0, 0
	for _, subscription := range paid {
		id := phpvalue.OrEmpty(subscription.StripeSubscriptionID)
		if _, ok := valid[id]; ok && id != "" {
			continue
		}
		d, again, err := b.compare(subscription, valid, ids)
		if c.Err() != nil {
			return c.Err()
		}
		if err != nil {
			problems = append(problems, fmt.Sprintf("  - Subscription %d: %v", subscription.ID, err))
			continue
		}
		if d == nil {
			continue
		}
		found = append(found, d)
		if again != nil {
			moved = append(moved, again)
		}
		switch {
		case !fix:
		case d.resolution == "manual_review":
			manual++
		default:
			if err := b.resolve(d); err != nil {
				return err
			}
			fixed++
		}
	}
	if fixed > 0 {
		list := make([]any, len(found))
		for i, d := range found {
			var id any
			if d.id != "" {
				id = d.id
			}
			list[i] = apiwrite.M("subscription_id", d.subscription.ID, "team_id", d.subscription.TeamID, "stripe_subscription_id", id, "stripe_status", d.status, "resolution", d.resolution)
		}
		text, err := json.MarshalIndent(list, "", "    ")
		if err != nil {
			return err
		}
		notify.Internal(c, c.Deps, fmt.Sprintf("SyncStripeSubscriptions: Fixed %d discrepancies:\n%s", fixed, text))
	}
	c.Line("Total subscriptions checked: %d", len(paid))
	if len(found) == 0 {
		c.Line("No discrepancies found. All subscriptions are in sync.")
	} else {
		c.Line("Discrepancies found: %d", len(found))
		for _, d := range found {
			id := d.id
			if id == "" {
				id = "none"
			}
			c.Line("  - Subscription ID: %d\n    Team ID: %s\n    Stripe ID: %s\n    Stripe Status: %s\n    Resolution: %s\n", d.subscription.ID, apiwrite.String(d.subscription.TeamID), id, d.status, resolutions[d.resolution])
		}
		if fix {
			c.Line("Automatic corrections applied: %d", fixed)
			if manual > 0 {
				c.Line("Skipped for manual review: %d", manual)
			}
		} else {
			c.Line("Run with --fix to apply automatic corrections.")
		}
	}
	if len(moved) > 0 {
		c.Line("Resubscribed users (same email, different customer): %d", len(moved))
		for _, r := range moved {
			linked := "No"
			if r.linked {
				linked = "Yes"
			}
			c.Line("  - Team ID: %s | Email: %s\n    Old: %s (cus: %s)\n    New: %s (cus: %s) [%s]\n    Linked to this team: %s", apiwrite.String(r.subscription.TeamID), r.email, r.old, r.customer, r.id, r.newOwner, r.status, linked)
		}
	}
	if len(problems) > 0 {
		c.Line("Errors encountered: %d", len(problems))
		for _, problem := range problems {
			c.Line("%s", problem)
		}
	}
	return nil
}

// compare finds what is wrong with a paid row whose subscription does not run at Stripe. It is nil when nothing is wrong.
func (b biller) compare(subscription *models.Subscription, valid map[string]string, ids []string) (*discrepancy, *resubscribed, error) {
	d := &discrepancy{subscription: subscription, id: phpvalue.OrEmpty(subscription.StripeSubscriptionID), status: "missing"}
	customer := phpvalue.OrEmpty(subscription.StripeCustomerID)
	if d.id == "" {
		at := slices.IndexFunc(ids, func(id string) bool { return customer != "" && valid[id] == customer })
		if at >= 0 {
			used, err := b.subscriptions("stripe_subscription_id=$1", ids[at])
			if err != nil {
				return nil, nil, err
			}
			if len(used) == 0 {
				d.id, d.resolution = ids[at], "link_subscription"
				return d, nil, nil
			}
		}
	} else {
		status, found, err := b.status(d.id)
		if err != nil || running(status) {
			return nil, nil, err
		}
		d.status, customer = status, apiwrite.String(found.Get("customer"))
	}
	again := b.resubscribed(customer)
	others, err := b.subscriptions("team_id=$1 AND id<>$2", subscription.TeamID, subscription.ID)
	if err != nil {
		return nil, nil, err
	}
	var replacement, inactive *models.Subscription
	for _, other := range others {
		_, ok := valid[phpvalue.OrEmpty(other.StripeSubscriptionID)]
		switch {
		case other.StripeInvoicePaid && ok && replacement == nil:
			replacement = other
		case !other.StripeInvoicePaid && inactive == nil:
			inactive = other
		}
	}
	if again != nil {
		again.subscription, again.old = subscription, d.id
		again.linked = replacement != nil && phpvalue.OrEmpty(replacement.StripeSubscriptionID) == again.id
	}
	switch {
	case replacement != nil:
		d.resolution = "delete_stale"
	case again != nil:
		d.resolution = "manual_review"
	case inactive != nil:
		d.resolution, d.replacement = "delete_stale", inactive
	default:
		d.resolution = "end_subscription"
	}
	return d, again, nil
}

// resubscribed finds a running subscription of another customer with the same email. Without an answer there is none.
func (b biller) resubscribed(customer string) *resubscribed {
	if customer == "" {
		return nil
	}
	found, err := b.Stripe().Get(b.Context, "customers", customer)
	if err != nil {
		return nil
	}
	email := apiwrite.String(found.Get("email"))
	if email == "" {
		return nil
	}
	customers, err := b.listed("customers", url.Values{"email": {email}, "limit": {"10"}})
	if err != nil {
		return nil
	}
	for _, other := range customers {
		id := apiwrite.String(other.Get("id"))
		if id == customer {
			continue
		}
		list, err := b.listed("subscriptions", url.Values{"customer": {id}, "limit": {"10"}})
		if err != nil {
			return nil
		}
		for _, subscription := range list {
			if status := apiwrite.String(subscription.Get("status")); running(status) {
				return &resubscribed{email: email, customer: customer, id: apiwrite.String(subscription.Get("id")), newOwner: id, status: status}
			}
		}
	}
	return nil
}

func (b biller) resolve(d *discrepancy) error {
	switch d.resolution {
	case "link_subscription":
		return b.change(d.subscription, "stripe_subscription_id", d.id)
	case "delete_stale":
		if err := b.Console.Write.InTx(b.Context, func(u *apiwrite.Unit) error { return models.Delete(u.Ctx, d.subscription) }); err != nil {
			return err
		}
		if d.replacement == nil {
			return nil
		}
		return b.end(d.replacement)
	}
	return b.end(d.subscription)
}

// end ends a subscription also when its team is gone.
func (b biller) end(subscription *models.Subscription) error {
	team, err := models.Exists[models.Team](b, "id=$1", subscription.TeamID)
	if err != nil {
		return err
	}
	if !team {
		return b.change(subscription, "stripe_invoice_paid", false, "stripe_past_due", false)
	}
	return b.End(b.Context, subscription.TeamID, subscription)
}

// payer is a team with its paid subscription. PHP takes the first row of the team, also one that is not paid.
type payer struct {
	id           int64
	name, emails string
	addresses    []string
	*models.Subscription
}

func (b biller) payers() ([]*payer, error) {
	list, err := b.subscriptions("stripe_invoice_paid AND id=(SELECT MIN(o.id) FROM subscriptions o WHERE o.team_id=subscriptions.team_id AND o.stripe_invoice_paid)")
	if err != nil {
		return nil, err
	}
	var payers []*payer
	for _, subscription := range list {
		p := &payer{id: subscription.TeamID, Subscription: subscription}
		names, err := models.Pluck[models.Team, string](b, "name", "", "id=$1", p.id)
		if err != nil {
			return nil, err
		}
		if len(names) == 0 {
			continue
		}
		p.name = names[0]
		if p.addresses, err = apiwrite.Column[string](b, b.Console.DB, `SELECT u.email FROM users u JOIN team_user m ON m.user_id=u.id WHERE m.team_id=$1 ORDER BY m.id`, p.id); err != nil {
			return nil, err
		}
		p.emails = strings.Join(p.addresses, ", ")
		payers = append(payers, p)
	}
	slices.SortFunc(payers, func(a, b *payer) int { return int(a.id - b.id) })
	return payers, nil
}

func (p *payer) customer() string { return phpvalue.OrEmpty(p.StripeCustomerID) }
func (p *payer) stripeID() string { return phpvalue.OrEmpty(p.StripeSubscriptionID) }

func link(kind, id string) string {
	if id == "" {
		return "N/A"
	}
	return dashboard + kind + "/" + id
}

func fixSubscriptions(c *Console) error {
	b := c.biller()
	payers, err := b.payers()
	switch {
	case err != nil:
		return err
	case c.Flag("verify-all"):
		return b.verifyAll(payers)
	case c.Flag("fix-canceled-subs") || c.Flag("dry-run"):
		return b.fixCanceled(payers)
	}
	if err := writeCSV(c.Out, []string{"team_id", "invoice_status", "stripe_customer_url", "stripe_subscription_id", "subscription_status", "subscription_url", "note"}); err != nil {
		return err
	}
	for _, p := range payers {
		customer, status, address, note := "", "", "", "Missing subscription ID while invoice not past_due"
		if p.customer() != "" {
			customer = link("customers", p.customer())
		}
		if p.stripeID() != "" {
			if status, _, err = b.status(p.stripeID()); err != nil {
				return err
			}
			if status == "active" {
				continue
			}
			address, note = link("subscriptions", p.stripeID()), "Subscription not active"
		}
		if err := writeCSV(c.Out, []string{fmt.Sprint(p.id), "1", customer, p.stripeID(), status, address, note}); err != nil {
			return err
		}
	}
	return nil
}

func (b biller) details(p *payer, indent string) (string, error) {
	var out strings.Builder
	err := b.Console.Write.InTx(b.Context, func(u *apiwrite.Unit) error {
		subscription, err := models.Record(u.Ctx, p.Subscription)
		if err != nil {
			return err
		}
		for _, name := range subscription.Fields() {
			value := subscription.Raw(name)
			text := apiwrite.String(value)
			switch v := value.(type) {
			case nil:
				text = "null"
			case bool:
				text = fmt.Sprint(v)
			}
			fmt.Fprintf(&out, "%s- %s: %s\n", indent, name, text)
		}
		return nil
	})
	return out.String(), err
}

func (b biller) fixCanceled(payers []*payer) error {
	c := b.Console
	dry, count := c.Flag("dry-run"), 0
	if dry {
		c.Line("DRY RUN MODE - No changes will be made")
	}
	var problems []string
	for _, p := range payers {
		if p.stripeID() == "" {
			continue
		}
		status, _, err := b.status(p.stripeID())
		missing := stripe.Missing(err)
		if err != nil && !missing {
			problems = append(problems, fmt.Sprintf("  - Team ID %d: %v", p.id, err))
			continue
		}
		if !missing && status != "canceled" {
			continue
		}
		count++
		what := "canceled subscription"
		id := "Subscription URL: " + link("subscriptions", p.stripeID())
		if missing {
			what, id = "missing subscription (not found in Stripe)", "Subscription ID (missing): "+p.stripeID()
		}
		about := []string{fmt.Sprintf("Team ID: %d", p.id), "Team Name: " + p.name, "Team Members: " + p.emails, "Customer URL: " + dashboard + "customers/" + p.customer(), id}
		indent := "  "
		if dry {
			indent = "    "
		}
		details, err := b.details(p, indent)
		if err != nil {
			return err
		}
		if dry {
			c.Line("Would fix %s:\n  %s\n  Current Subscription Data:\n%s", what, strings.Join(about, "\n  "), details)
		} else {
			notify.Internal(b.Context, c.Deps, "Fixing "+what+":\n"+strings.Join(about, "\n")+"\nSubscription Data:\n"+details)
			if err := b.End(b.Context, p.id, p.Subscription); err != nil {
				return err
			}
			c.Line("  ✓ Fixed %s for Team ID: %d\n    %s", what, p.id, strings.Join(about[2:], "\n    "))
		}
		if c.Flag("one") {
			break
		}
	}
	c.Line("\nSummary:")
	if dry {
		c.Line("  - Found %d canceled/missing subscriptions that would be fixed", count)
		if count > 0 {
			c.Line("Run with --fix-canceled-subs to apply these changes")
		}
	} else {
		c.Line("  - Fixed %d canceled/missing subscriptions", count)
	}
	if len(problems) > 0 {
		c.Line("Errors encountered:\n%s", strings.Join(problems, "\n"))
	}
	return nil
}

// match is a subscription that a search at Stripe found.
type match struct{ id, status, customer, method string }

// search finds the subscription of a customer. A running one is first, and without one the newest counts, unless only a running
// one is wanted.
func (b biller) search(customer string, onlyRunning bool) *match {
	if customer == "" {
		return nil
	}
	list, err := b.listed("subscriptions", url.Values{"customer": {customer}, "limit": {"10"}, "status": {"all"}})
	if err != nil {
		b.detail("  Error searching by customer ID: %v", err)
		return nil
	}
	for _, subscription := range list {
		if status := apiwrite.String(subscription.Get("status")); running(status) {
			return &match{apiwrite.String(subscription.Get("id")), status, customer, "customer_id"}
		}
	}
	if onlyRunning || len(list) == 0 {
		return nil
	}
	return &match{apiwrite.String(list[0].Get("id")), apiwrite.String(list[0].Get("status")), customer, "customer_id_first"}
}

func (b biller) searchEmails(emails []string) *match {
	for _, email := range emails {
		customers, err := b.listed("customers", url.Values{"email": {email}, "limit": {"5"}})
		if err != nil {
			b.detail("  Error searching for email %s: %v", email, err)
		}
		for _, customer := range customers {
			if found := b.search(apiwrite.String(customer.Get("id")), true); found != nil {
				found.method = "email:" + email
				return found
			}
		}
	}
	return nil
}

func (b biller) detail(format string, args ...any) {
	if b.Console.Flag("verbose") {
		b.Line(format, args...)
	}
}

type verification struct {
	biller
	out   io.Writer
	fix   bool
	stats map[string]int
}

func (b biller) verifyAll(payers []*payer) error {
	c := b.Console
	dry := c.Flag("dry-run")
	v := verification{biller: b, fix: c.Flag("fix-verified") && !dry, stats: map[string]int{}}
	c.Line("Verifying all active subscriptions against Stripe...")
	if dry {
		c.Line("DRY RUN MODE - No changes will be made")
	}
	if v.fix {
		c.Line("FIX MODE - Discrepancies will be corrected")
	}
	c.Line("Found %d teams with active subscriptions in database", len(payers))
	path := c.Text("csv")
	if path == "" {
		path = filepath.Join(remote.ConfigFromEnv().StorageDir, "app/subscription-verification-"+c.Now().UTC().Format("2006-01-02-150405")+".csv")
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return c.Fail("Cannot write the CSV file: %s", path)
	}
	defer file.Close()
	v.out = file
	if err := writeCSV(file, []string{"team_id", "team_name", "customer_id", "subscription_id", "db_status", "stripe_status", "action", "member_emails", "customer_url", "subscription_url"}); err != nil {
		return err
	}
	for i, p := range payers {
		check := v.known
		if p.stripeID() == "" {
			check = v.unknown
		}
		if err := check(p); err != nil {
			return err
		}
		if done := i + 1; done%100 == 0 {
			c.Line("Processed %d/%d subscriptions...", done, len(payers))
		}
	}
	if err := file.Close(); err != nil {
		return err
	}
	s := v.stats
	invalid := s["canceled"] + s["missing"] + s["invalid"]
	c.Line("\n=== Verification Summary ===\nTotal subscriptions checked: %d\n\nValid subscriptions in Stripe:\n  - Active: %d\n  - Past Due: %d\n  Total valid: %d\n", len(payers), s["active"], s["past_due"], s["active"]+s["past_due"])
	c.Line("Invalid subscriptions:\n  - Canceled/Expired: %d\n  - Missing/Not Found: %d\n  - Unknown status: %d\n  Total invalid: %d\n", s["canceled"], s["missing"], s["invalid"], invalid)
	if s["errors"] > 0 {
		c.Line("Errors encountered: %d", s["errors"])
	}
	if v.fix {
		c.Line("Fixed subscriptions: %d", s["fixed"])
	} else if invalid > 0 && !c.Flag("fix-verified") {
		c.Line("Run with --fix-verified to fix the discrepancies")
	}
	c.Line("Problem rows written to: %s", path)
	return nil
}

func (v verification) row(p *payer, id, status, action, address string) error {
	stored := "active"
	if p.StripePastDue {
		stored = "past_due"
	}
	return writeCSV(v.out, []string{fmt.Sprint(p.id), p.name, p.customer(), id, stored, status, action, p.emails, link("customers", p.customer()), address})
}

// adopt links the running subscription that the search found.
func (v verification) adopt(p *payer, found *match) error {
	v.stats[found.status]++
	if !v.fix {
		return nil
	}
	v.stats["fixed"]++
	return v.change(p.Subscription, "stripe_customer_id", found.customer, "stripe_subscription_id", found.id, "stripe_invoice_paid", true, "stripe_past_due", found.status == "past_due")
}

func (v verification) deactivate(p *payer, status string) error {
	if !v.fix {
		return nil
	}
	v.stats["fixed"]++
	notify.Internal(v.Context, v.Console.Deps, fmt.Sprintf("Fixing subscription for Team ID: %d (Status: %s)\nTeam Name: %s\nCustomer ID: %s\nSubscription ID: %s\n", p.id, status, p.name, p.customer(), p.stripeID()))
	return v.End(v.Context, p.id, p.Subscription)
}

// unknown checks a paid row without the ID of its subscription.
func (v verification) unknown(p *payer) error {
	found := v.search(p.customer(), false)
	if found == nil {
		found = v.searchEmails(p.addresses)
	}
	var err error
	switch {
	case found == nil:
		v.stats["missing"]++
		err = cmpErr(v.row(p, "N/A", "not_found", "needs_fix", "N/A"), v.deactivate(p, "not_found"))
	case running(found.status):
		err = v.adopt(p, found)
		err = cmpErr(err, v.row(p, "FOUND: "+found.id, found.status, "will_update (via "+found.method+")", link("subscriptions", found.id)))
	default:
		v.stats["missing"]++
		err = cmpErr(v.row(p, found.id, found.status, "needs_fix", link("subscriptions", found.id)), v.deactivate(p, found.status))
	}
	return err
}

// known checks a paid row with the ID of its subscription.
func (v verification) known(p *payer) error {
	id := p.stripeID()
	status, _, err := v.status(id)
	switch {
	case err == nil && running(status):
		v.stats[status]++
		if v.fix && status == "past_due" && !p.StripePastDue {
			return v.change(p.Subscription, "stripe_past_due", true)
		}
		return nil
	case err == nil && slices.Contains([]string{"canceled", "incomplete_expired", "unpaid", "incomplete"}, status):
		v.stats["canceled"]++
		return cmpErr(v.row(p, id, status, "needs_fix", link("subscriptions", id)), v.deactivate(p, status))
	case err == nil:
		v.stats["invalid"]++
		return v.row(p, id, status, "unknown", link("subscriptions", id))
	case !stripe.Missing(err):
		v.stats["errors"]++
		v.detail("Team %d: %v", p.id, err)
		text := "error"
		var failed *stripe.Error
		if errors.As(err, &failed) && failed.Status >= 400 && failed.Status < 500 {
			text = "error: " + failed.Code
		}
		return cmpErr(v.Context.Err(), v.row(p, id, text, "error", link("subscriptions", id)))
	}
	found := v.search(p.customer(), false)
	if found != nil && running(found.status) {
		if err := v.row(p, "WRONG ID: "+id+" → "+found.id, found.status, "id_mismatch", link("subscriptions", found.id)); err != nil {
			return err
		}
		return v.adopt(p, found)
	}
	v.stats["missing"]++
	status, address := "not_found", "N/A"
	if found != nil {
		status, address = found.status, link("subscriptions", found.id)
	}
	return cmpErr(v.row(p, id, status, "needs_fix", address), v.deactivate(p, status))
}

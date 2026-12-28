package operator

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"app/internal/accounts"
	"app/internal/apiwrite"
	"app/internal/config"
	"app/internal/jobs/hooks"
	"app/internal/notify"
	"app/internal/remote"
	"app/models"
)

func init() {
	add(Command{Name: "cloud:cleanup-unverified-users", Input: "{--yes : Delete eligible users instead of running a dry run}",
		Help: "Delete unverified users without Stripe subscriptions or defined resources", Run: onCloud(cleanupUnverified)})
	add(Command{Name: "cloud:export-users", Help: "Export subscribed and unsubscribed verified Coolify Cloud users to separate CSV files", Run: onCloud(exportUsers)})
	add(Command{Name: "cloud:cleanup-unsubscribed-teams", Input: `{--days= : Days since the subscription ended or the never-paid team was created (default: CLOUD_DATA_RETENTION_DAYS or 60)}
 {--yes : Delete eligible teams instead of running a dry run}`,
		Help: "Delete teams that stopped paying or never paid, with their servers, resources, projects, and users without another team (their emails are saved first). A personal team of a member of another team keeps only the team and its members",
		Run:  onCloud(cleanupUnsubscribed)})
}

// onCloud refuses a command on a self-hosted instance.
func onCloud(run func(*Console) error) func(*Console) error {
	return func(c *Console) error {
		if !c.Instance.Cloud {
			return c.Fail("This command can only be run on Coolify Cloud.")
		}
		return run(c)
	}
}

func plural(word string, count int) string {
	if count == 1 {
		return word
	}
	return word + "s"
}

// The resources that keep an unverified user are the ones of Project.
func cleanupUnverified(c *Console) error {
	tables := []string{"services"}
	for _, kind := range append([]string{"application"}, apiwrite.Databases...) {
		tables = append(tables, apiwrite.ModelOf(kind).Table)
	}
	resources := make([]string, len(tables))
	for i, table := range tables {
		resources[i] = `EXISTS(SELECT 1 FROM ` + table + ` r JOIN environments e ON e.id=r.environment_id JOIN projects p ON p.id=e.project_id WHERE p.team_id=t.id AND r.deleted_at IS NULL)`
	}
	users, err := c.ids(`SELECT u.id FROM users u WHERE u.id<>0 AND u.email_verified_at IS NULL AND NOT EXISTS(SELECT 1 FROM team_user m JOIN teams t ON t.id=m.team_id
 WHERE m.user_id=u.id AND (t.id=0 OR EXISTS(SELECT 1 FROM subscriptions s WHERE s.team_id=t.id) OR EXISTS(SELECT 1 FROM servers s WHERE s.team_id=t.id AND s.deleted_at IS NULL) OR ` +
		strings.Join(resources, " OR ") + `)) ORDER BY u.id`)
	if err != nil {
		return err
	}
	c.Line("Found %d %s eligible for deletion.", len(users), plural("unverified user", len(users)))
	if !c.Flag("yes") {
		c.Line("Dry run only. Use --yes to delete eligible users.")
		return nil
	}
	deleted := 0
	for _, id := range users {
		if err := c.Write.InTx(c, func(u *apiwrite.Unit) error {
			user, err := models.Load[models.User](u.Ctx, "id=$1 AND email_verified_at IS NULL", id)
			if err != nil || user == nil {
				return err
			}
			deleted++
			return models.Delete(u.Ctx, user)
		}); err != nil {
			return err
		}
	}
	c.Line("Deleted %d %s.", deleted, plural("unverified user", deleted))
	return nil
}

func backupsPath(name string) string {
	return filepath.Join(remote.ConfigFromEnv().StorageDir, "app/backups", name)
}

// The import format of the email platform.
var userColumns = []string{"email", "first_name", "last_name", "lifetime_value_currency", "lifetime_value_amount", "utm_campaign", "utm_source", "utm_medium", "utm_content", "utm_term", "phone"}

var spaces = regexp.MustCompile(`[\s\p{Z}\x85]+`)

func userRow(email, name string) []string {
	first, last := strings.Trim(name, " \t\n\r\x00\v"), ""
	if at := spaces.FindStringIndex(first); at != nil {
		first, last = first[:at[0]], first[at[1]:]
	}
	return append([]string{email, first, last}, make([]string, 8)...)
}

// writeCSV is fputcsv(). encoding/csv puts no quotes around a field with a space.
func writeCSV(out io.Writer, fields []string) error {
	cells := make([]string, len(fields))
	for i, field := range fields {
		if strings.ContainsAny(field, ",\"\n\r\t ") {
			field = `"` + strings.ReplaceAll(field, `"`, `""`) + `"`
		}
		cells[i] = field
	}
	_, err := io.WriteString(out, strings.Join(cells, ",")+"\n")
	return err
}

func exportUsers(c *Console) error {
	if err := os.Remove(backupsPath("cloud-users.csv")); err != nil && !os.IsNotExist(err) {
		return err
	}
	paths, counts := []string{backupsPath("cloud-users-subscribed.csv"), backupsPath("cloud-users-unsubscribed.csv")}, []int{0, 0}
	files := make([]*os.File, 2)
	for i, path := range paths {
		file, err := os.Create(path)
		if err != nil {
			return c.Fail("Unable to open %s for writing.", path)
		}
		defer file.Close()
		files[i] = file
		if err := writeCSV(file, userColumns); err != nil {
			return err
		}
	}
	rows, err := c.DB.QueryContext(c, `SELECT u.email,COALESCE(u.name,''),EXISTS(SELECT 1 FROM team_user m JOIN subscriptions s ON s.team_id=m.team_id WHERE m.user_id=u.id AND s.stripe_invoice_paid)
 FROM users u WHERE u.id<>0 AND u.email_verified_at IS NOT NULL ORDER BY u.id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var email, name string
		var subscribed bool
		if err := rows.Scan(&email, &name, &subscribed); err != nil {
			return err
		}
		i := 1
		if subscribed {
			i = 0
		}
		if err := writeCSV(files[i], userRow(email, name)); err != nil {
			return c.Fail("Unable to export users: %v", err)
		}
		counts[i]++
	}
	if err := cmpErr(rows.Err(), files[0].Close(), files[1].Close()); err != nil {
		return err
	}
	c.Line("Exported %d subscribed verified users to %s", counts[0], paths[0])
	c.Line("Exported %d unsubscribed verified users to %s", counts[1], paths[1])
	return nil
}

// expired finds a team without a paying subscription, where either every subscription ended before the cutoff ($1), or the team
// never had a Stripe customer, was created before the cutoff, and none of its members belongs to another team.
const expired = `t.id<>0 AND NOT EXISTS(SELECT 1 FROM subscriptions s WHERE s.team_id=t.id AND (s.stripe_invoice_paid OR s.stripe_past_due)) AND (
 EXISTS(SELECT 1 FROM subscriptions s WHERE s.team_id=t.id AND s.stripe_customer_id IS NOT NULL)
 AND NOT EXISTS(SELECT 1 FROM subscriptions s WHERE s.team_id=t.id AND (s.ended_at IS NULL OR s.ended_at>=$1::timestamp))
 OR NOT EXISTS(SELECT 1 FROM subscriptions s WHERE s.team_id=t.id AND s.stripe_customer_id IS NOT NULL) AND t.created_at<$1::timestamp
 AND NOT EXISTS(SELECT 1 FROM team_user m JOIN team_user o ON o.user_id=m.user_id WHERE m.team_id=t.id AND o.team_id<>t.id))`

// keeps is the personal team of a user who also belongs to another team. It keeps its row and its members.
const keeps = `t.personal_team AND EXISTS(SELECT 1 FROM team_user m JOIN team_user o ON o.user_id=m.user_id WHERE m.team_id=t.id AND o.team_id<>t.id)`

type expiredTeam struct {
	id                         int64
	name, ended, created       string
	servers, projects, members int
	kept                       bool
	hold                       string   // Why the team stays.
	cancel                     []string // Open subscriptions that nobody pays.
}

func (c *Console) expiredTeams(cutoff string) ([]*expiredTeam, error) {
	rows, err := c.DB.QueryContext(c, `SELECT t.id,t.name,COALESCE((SELECT MAX(ended_at)::date::text FROM subscriptions s WHERE s.team_id=t.id),'never paid'),COALESCE(t.created_at::date::text,''),
 (SELECT COUNT(*) FROM servers s WHERE s.team_id=t.id AND s.deleted_at IS NULL),(SELECT COUNT(*) FROM projects p WHERE p.team_id=t.id),
 (SELECT COUNT(*) FROM team_user m JOIN users ON users.id=m.user_id WHERE m.team_id=t.id),COALESCE(`+keeps+`,false) FROM teams t WHERE `+expired+` ORDER BY t.id`, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var teams []*expiredTeam
	for rows.Next() {
		t := &expiredTeam{}
		if err := rows.Scan(&t.id, &t.name, &t.ended, &t.created, &t.servers, &t.projects, &t.members, &t.kept); err != nil {
			return nil, err
		}
		teams = append(teams, t)
	}
	return teams, rows.Err()
}

func (c *Console) texts(query string, args ...any) ([]string, error) {
	rows, err := c.DB.QueryContext(c, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []string
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			return nil, err
		}
		list = append(list, text)
	}
	return list, rows.Err()
}

// askStripe finds the open subscriptions of the customers of the team and of its owners and admins. A subscription of another
// team that exists does not count. A paying one, or a failed check, keeps the team.
func (c *Console) askStripe(billing hooks.Billing, t *expiredTeam) error {
	emails, err := c.texts(`SELECT u.email FROM users u JOIN team_user m ON m.user_id=u.id WHERE m.team_id=$1 AND m.role IN ('owner','admin')`, t.id)
	if err != nil {
		return err
	}
	customers, err := models.Pluck[models.Subscription, string](c, "stripe_customer_id", "", "team_id=$1 AND stripe_customer_id IS NOT NULL", t.id)
	if err != nil {
		return err
	}
	open, err := billing.Open(c, emails, customers...)
	if err != nil {
		t.hold = "keep: Stripe check failed (" + err.Error() + ")"
		return c.Err()
	}
	for _, subscription := range open {
		id, status := apiwrite.String(subscription.Get("id")), apiwrite.String(subscription.Get("status"))
		other, err := c.ofOtherTeam(subscription, t.id)
		if err != nil {
			return err
		}
		if other {
			continue
		}
		if slices.Contains([]string{"active", "trialing", "past_due"}, status) {
			t.hold, t.cancel = "keep: Stripe subscription "+id+" is "+status, nil
			return nil
		}
		t.cancel = append(t.cancel, id)
	}
	return nil
}

func (t *expiredTeam) action() string {
	action := "delete team"
	if t.kept {
		action = "remove data, keep team"
	}
	switch {
	case t.hold != "":
		return t.hold
	case len(t.cancel) > 0:
		return action + ", cancel " + strings.Join(t.cancel, ", ")
	}
	return action
}

func cleanupUnsubscribed(c *Console) error {
	days := config.Get().Billing.RetentionDays
	if days == "" {
		days = "60"
	}
	if c.Has("days") {
		days = c.Text("days")
	}
	number, err := strconv.Atoi(strings.TrimSpace(days))
	if err != nil || number < 1 {
		return c.Fail("The --days option must be a positive integer.")
	}
	cutoff := c.Now().UTC().AddDate(0, 0, -number).Format(time.DateTime)
	teams, err := c.expiredTeams(cutoff)
	if err != nil {
		return err
	}
	billing := hooks.NewBilling(c.Deps)
	table := make([][]string, len(teams))
	for i, t := range teams {
		if err := c.askStripe(billing, t); err != nil {
			return err
		}
		table[i] = []string{fmt.Sprint(t.id), t.name, t.action(), fmt.Sprint(t.servers), fmt.Sprint(t.projects), fmt.Sprint(t.members), t.ended, t.created}
	}
	c.Line("Found %d %s that stopped paying or never paid before %s.", len(teams), plural("team", len(teams)), cutoff[:10])
	if len(teams) > 0 {
		c.Table([]string{"Team", "Name", "Action", "Servers", "Projects", "Members", "Subscription ended", "Created"}, table)
	}
	if !c.Flag("yes") {
		c.Line("Dry run only. Use --yes to delete eligible teams.")
		return nil
	}
	return c.deleteExpired(billing, teams, cutoff)
}

func (c *Console) deleteExpired(billing hooks.Billing, teams []*expiredTeam, cutoff string) error {
	var deleted, kept, users int
	var skipped, failed []string
	for _, t := range teams {
		if t.hold != "" {
			skipped = append(skipped, fmt.Sprintf("- team %d: %s", t.id, t.hold))
			log.Printf("operator: skipped the unsubscribed team %d: %s", t.id, t.hold)
			continue
		}
		gone, removed, err := c.deleteExpiredTeam(billing, t, cutoff)
		switch {
		case c.Err() != nil:
			return c.Err()
		case err != nil:
			failed = append(failed, fmt.Sprintf("- team %d: %v", t.id, err))
			log.Printf("operator: cannot delete the unsubscribed team %d: %v", t.id, err)
		case gone && t.kept:
			kept++
		case gone:
			deleted++
		}
		if err == nil {
			users += removed
		}
	}
	c.Line("Deleted %d %s and %d %s.", deleted, plural("team", deleted), users, plural("user", users))
	if users > 0 {
		c.Line("Saved the deleted users to %s.", backupsPath("cloud-deleted-users.csv"))
	}
	if kept > 0 {
		c.Line("Removed the data of %d personal %s and kept the %s.", kept, plural("team", kept), plural("team", kept))
	}
	if len(skipped) > 0 {
		c.Line("Skipped %d %s because of Stripe. See the log for details.", len(skipped), plural("team", len(skipped)))
	}
	if len(failed) > 0 {
		c.Line("Could not delete %d %s. See the log for details.", len(failed), plural("team", len(failed)))
	}
	if len(skipped)+len(failed) > 0 {
		// One notification for each run, so a large run or an outage of Stripe does not send one for each team.
		lines := []string{"cloud:cleanup-unsubscribed-teams:"}
		for _, part := range []struct {
			label string
			teams []string
		}{{"Skipped", skipped}, {"Could not delete", failed}} {
			if count := len(part.teams); count > 0 {
				lines = append(lines, fmt.Sprintf("%s %d %s:", part.label, count, plural("team", count)))
				lines = append(lines, part.teams[:min(count, 20)]...)
				if count > 20 {
					lines = append(lines, fmt.Sprintf("- and %d more. See the log.", count-20))
				}
			}
		}
		notify.Internal(c, c.Deps, strings.Join(lines, "\n"))
	}
	if len(failed) > 0 {
		return Failed
	}
	return nil
}

// deleteExpiredTeam deletes the team and its members without another team as one unit. gone is false when the team pays again.
func (c *Console) deleteExpiredTeam(billing hooks.Billing, t *expiredTeam, cutoff string) (gone bool, users int, err error) {
	// Cancel first, so a failed cancel keeps the team for the next run.
	for _, id := range t.cancel {
		if ok, err := billing.Cancel(c, id); err != nil {
			return false, 0, err
		} else if !ok {
			return false, 0, fmt.Errorf("Could not cancel the Stripe subscription %s.", id)
		}
	}
	err = c.Write.InTx(c, func(u *apiwrite.Unit) error {
		rows, err := u.Tx.QueryContext(u.Ctx, `SELECT COALESCE(`+keeps+`,false) FROM teams t WHERE `+expired+` AND t.id=$2 FOR UPDATE OF t`, cutoff, t.id)
		if err != nil {
			return err
		}
		for rows.Next() {
			gone = true
			if err := rows.Scan(&t.kept); err != nil {
				return err
			}
		}
		if err := cmpErr(rows.Err(), rows.Close()); err != nil || !gone {
			return err
		}
		if t.kept {
			_, err := accounts.Purge(u, t.id)
			return err
		}
		members, err := models.List[models.User](u.Ctx, "id", "id<>0 AND id IN (SELECT user_id FROM team_user WHERE team_id=$1) AND NOT EXISTS(SELECT 1 FROM team_user o JOIN teams ON teams.id=o.team_id WHERE o.user_id=users.id AND o.team_id<>$1)", t.id)
		if err != nil {
			return err
		}
		if _, err := accounts.DeleteTeam(u, t.id, false); err != nil {
			return err
		}
		users = len(members)
		if err := saveDeletedUsers(members); err != nil {
			return err
		}
		for _, user := range members {
			if err := models.Refresh(u.Ctx, user); err != nil {
				return err
			}
			if err := accounts.DeleteTeamless(u, user); err != nil {
				return err
			}
		}
		return nil
	})
	return gone, users, err
}

// saveDeletedUsers appends the users in the format of cloud:export-users before they are deleted, so the email platform can
// reach them later. A failed write undoes the deletion.
func saveDeletedUsers(users []*models.User) error {
	if len(users) == 0 {
		return nil
	}
	path := backupsPath("cloud-deleted-users.csv")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err == nil && info.Size() == 0 {
		err = writeCSV(file, userColumns)
	}
	for _, user := range users {
		if err == nil {
			err = writeCSV(file, userRow(user.Email, user.Name))
		}
	}
	return cmpErr(err, file.Close())
}

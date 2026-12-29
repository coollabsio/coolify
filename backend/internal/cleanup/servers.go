package cleanup

import (
	"context"

	"app/internal/apiwrite"
	"app/internal/live"
	"app/models"
)

// UnreachableServers is cleanup:unreachable-servers: it stops the checks of servers that nobody repaired for a week after
// the notification. It never touches the server of Coolify itself.
func UnreachableServers(ctx context.Context, d *live.Deps) error {
	list, err := apiwrite.Column[int64](ctx, d.DB, `SELECT s.id FROM servers s WHERE s.deleted_at IS NULL AND s.id <> 0 AND s.unreachable_count >= 3 AND s.updated_at < $1
 AND EXISTS (SELECT 1 FROM notification_throttles t WHERE t.notifiable_type = 'App\Models\Server' AND t.notifiable_id = s.id AND t.notification = 'App\Notifications\Server\Unreachable')
 ORDER BY s.id`, d.Now().UTC().AddDate(0, 0, -7).Format(datetime))
	if err != nil {
		return err
	}
	for _, id := range list {
		if err := d.Write.InTx(ctx, func(u *apiwrite.Unit) error { return abandon(u, id) }); err != nil {
			return err
		}
	}
	return nil
}

func abandon(u *apiwrite.Unit, id int64) error {
	server, err := models.Load[models.Server](u.Ctx, "id=$1", id)
	if err != nil || server == nil {
		return err
	}
	if u.Cloud {
		return models.Update(u.Ctx, server, apiwrite.M("ip", "1.2.3.4"))
	}
	settings, err := models.SettingsOf(u.Ctx, id)
	if err != nil || settings == nil {
		return err
	}
	if err := models.Update(u.Ctx, settings, apiwrite.M("force_disabled", true)); err != nil {
		return err
	}
	u.AfterCommit(func(context.Context) error {
		u.Remote.DeleteServerKey(server.UUID)
		return nil
	})
	return nil
}

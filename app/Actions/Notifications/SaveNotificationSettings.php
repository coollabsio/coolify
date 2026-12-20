<?php

namespace App\Actions\Notifications;

use App\Models\Team;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The save step of the notification settings pages (Livewire\Notifications\* and Web\Notifications\*): save the
 * settings model and record the changed column names in the audit log, never their values. The caller authorizes
 * the user (NotificationPolicy::update) and validates the fields.
 */
class SaveNotificationSettings
{
    use AsAction;

    /**
     * @param  'email'|'discord'|'telegram'|'slack'|'pushover'|'ntfy'|'gotify'|'webhook'  $channel
     * @param  list<string>  $unauditedColumns  columns that never appear in the audit log (secrets)
     */
    public function handle(Model $settings, Team $team, string $channel, array $unauditedColumns = []): void
    {
        $changedFields = array_keys($settings->getDirty());
        $settings->save();

        if ($changedFields !== []) {
            auditLog("ui.notifications.{$channel}.updated", [
                'team_id' => $team->id,
                'changed_fields' => array_values(array_diff($changedFields, $unauditedColumns)),
            ]);
        }
    }
}

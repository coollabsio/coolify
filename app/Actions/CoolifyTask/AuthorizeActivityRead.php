<?php

namespace App\Actions\CoolifyTask;

use App\Models\Server;
use App\Models\Service;
use App\Models\User;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;
use Spatie\Activitylog\Models\Activity;

/**
 * Activity output can contain secrets, so only users who can edit the resource that the activity ran for
 * (or its server) may read it. The policy uses the team of that resource, not the session team.
 * Livewire\ActivityMonitor and the Svelte activity endpoints use this check.
 */
class AuthorizeActivityRead
{
    use AsAction;

    public function handle(?User $user, Activity $activity): bool
    {
        if (! $user) {
            return false;
        }

        $subject = $activity->subject;
        if ($subject instanceof Model) {
            return $user->can('update', $subject);
        }

        // Service starts store the service uuid instead of a subject.
        $typeUuid = data_get($activity, 'properties.type_uuid');
        $service = filled($typeUuid) ? Service::where('uuid', $typeUuid)->first() : null;
        if ($service !== null && $this->ranForTeam($activity, $service->team()?->id)) {
            return $user->can('update', $service);
        }

        $serverUuid = data_get($activity, 'properties.server_uuid');
        $server = filled($serverUuid) ? Server::where('uuid', $serverUuid)->first() : null;

        // Fail closed: an activity without a resource or server cannot be authorized.
        return $server !== null && $this->ranForTeam($activity, $server->team_id) && $user->can('update', $server);
    }

    /**
     * The uuids stay in the activity after its resource or server is deleted, and another team can
     * then create one with the same uuid. A record found by uuid counts only when it belongs to the
     * team stored in the activity. A missing team id never matches, so it cannot become the root team (0).
     */
    private function ranForTeam(Activity $activity, mixed $teamId): bool
    {
        $activityTeamId = data_get($activity, 'properties.team_id');

        return is_numeric($activityTeamId) && is_numeric($teamId) && (int) $activityTeamId === (int) $teamId;
    }
}

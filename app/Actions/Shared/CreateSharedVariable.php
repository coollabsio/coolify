<?php

namespace App\Actions\Shared;

use App\Models\Environment;
use App\Models\Project;
use App\Models\Server;
use App\Models\SharedEnvironmentVariable;
use App\Models\Team;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Creates a shared variable of a team, project, environment, or server from the "Add variable" modal of the
 * shared variables canvas (Livewire\SharedVariables\Canvas::saveKey() and Web\Canvas\CanvasController::storeSharedVariable()).
 * The caller validates the form (Livewire\Project\Shared\EnvironmentVariable\Add rules) and authorizes `update` on the owner.
 */
class CreateSharedVariable
{
    use AsAction;

    /**
     * @param  'team'|'project'|'environment'|'server'  $scope
     * @param  array{key: string, value: ?string, is_multiline: bool, is_literal: bool, comment?: ?string}  $data
     *
     * @throws \Exception
     */
    public function handle(Team|Project|Environment|Server $owner, string $scope, array $data): SharedEnvironmentVariable
    {
        if ($scope === 'server' && in_array($data['key'], ['COOLIFY_SERVER_UUID', 'COOLIFY_SERVER_NAME'])) {
            throw new \Exception('Cannot create predefined variable.');
        }
        if ($owner->environment_variables()->where('key', $data['key'])->exists()) {
            throw new \Exception('Variable already exists.');
        }

        return $owner->environment_variables()->create([
            'key' => $data['key'],
            'value' => $data['value'],
            'is_multiline' => $data['is_multiline'],
            'is_literal' => $data['is_literal'],
            'comment' => $data['comment'] ?? null,
            'type' => $scope,
            'team_id' => match (true) {
                $owner instanceof Team => $owner->id,
                $owner instanceof Environment => $owner->project->team_id,
                default => $owner->team_id,
            },
        ]);
    }
}

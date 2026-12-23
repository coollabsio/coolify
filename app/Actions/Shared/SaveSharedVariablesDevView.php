<?php

namespace App\Actions\Shared;

use App\Models\Environment;
use App\Models\Project;
use App\Models\Server;
use App\Models\SharedEnvironmentVariable;
use App\Models\Team;
use App\Services\SharedVariableCanvas;
use Illuminate\Support\Facades\DB;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the developer view (KEY=value lines) of the shared variables of a team, project, environment, or server:
 * deletes the variables whose line is gone, updates the changed ones, and creates the new ones, in one transaction
 * (Livewire\SharedVariables\{Team\Index,Project\Show,Environment\Show,Server\Show}::submit() and
 * Web\SharedVariables\SharedVariablesController::saveDevView()). Locked, multiline, and values that the developer
 * view cannot show stay as they are. The built-in server variables never change.
 *
 * The caller authorizes `update` on the owner.
 */
class SaveSharedVariablesDevView
{
    use AsAction;

    /**
     * Parse before the save (and before the transaction), so that an invalid "# coolify:" line changes nothing and
     * the page keeps the edited text.
     *
     * @return array<string, mixed> the result of parseEnvDevView()
     *
     * @throws \Throwable an invalid line
     */
    public function parse(?string $text): array
    {
        return parseEnvDevView($text, SharedEnvironmentVariable::DEV_VIEW_FLAG_DEFAULTS);
    }

    /**
     * @param  'team'|'project'|'environment'|'server'  $scope
     * @param  array<string, mixed>  $variables  the result of parse()
     * @return bool true when a variable was deleted, changed, or created
     */
    public function handle(Team|Project|Environment|Server $owner, string $scope, array $variables): bool
    {
        return DB::transaction(function () use ($owner, $scope, $variables) {
            $deletedCount = $this->deleteRemovedVariables($owner, $scope, $variables);
            $updatedCount = $this->updateOrCreateVariables($owner, $scope, $variables);

            return $deletedCount > 0 || $updatedCount > 0;
        });
    }

    private function deleteRemovedVariables(Team|Project|Environment|Server $owner, string $scope, array $variables): int
    {
        $query = $owner->environment_variables()->whereNotIn('key', array_keys($variables));
        if ($scope === 'server') {
            $query->whereNotIn('key', SharedVariableCanvas::BUILT_IN_SERVER_KEYS);
        }
        $variablesToDelete = $query->get();

        // Delete each model, so the audit log records each deletion.
        $variablesToDelete->each->delete();

        return $variablesToDelete->count();
    }

    private function updateOrCreateVariables(Team|Project|Environment|Server $owner, string $scope, array $variables): int
    {
        $count = 0;
        foreach ($variables as $key => $data) {
            $value = is_array($data) ? ($data['value'] ?? '') : $data;
            // Only the server page keeps the comment of a developer view line.
            $withComment = $scope === 'server';
            $comment = is_array($data) ? ($data['comment'] ?? null) : null;

            if ($scope === 'server' && in_array($key, SharedVariableCanvas::BUILT_IN_SERVER_KEYS)) {
                continue;
            }

            $found = $owner->environment_variables()->where('key', $key)->first();

            if ($found) {
                if (! $found->is_shown_once && ! $found->is_multiline && formatEnvValueForDevView($found->value) !== null) {
                    if ($found->value !== $value) {
                        $found->value = $value;
                    }
                    if ($withComment) {
                        $found->comment = $comment;
                    }
                    $found->fill($data['settings']);
                    if ($found->isDirty()) {
                        $found->save();
                        $count++;
                    }
                }
            } else {
                $owner->environment_variables()->create([
                    'key' => $key,
                    'value' => $value,
                    ...($withComment ? ['comment' => $comment] : []),
                    'is_multiline' => false,
                    'is_literal' => false,
                    ...$data['settings'],
                    'type' => $scope,
                    'team_id' => $this->teamId($owner),
                ]);
                $count++;
            }
        }

        return $count;
    }

    private function teamId(Team|Project|Environment|Server $owner): int
    {
        return match (true) {
            $owner instanceof Team => $owner->id,
            $owner instanceof Environment => $owner->project->team_id,
            default => $owner->team_id,
        };
    }
}

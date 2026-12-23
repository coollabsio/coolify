<?php

namespace App\Actions\Shared;

use App\Models\User;
use App\Services\ProjectConfig\ConfigExporter;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Export as coolify.json" of the Resource operations page: the current settings of one resource as a coolify.json
 * file. Used by Livewire Project\Shared\ResourceOperations::downloadExport() and the Svelte section. The caller
 * authorizes `view` on the resource.
 */
class ExportResourceConfig
{
    use AsAction;

    /**
     * Commands and Compose files can hold credentials, so only a team admin of the resource can export it.
     */
    public static function allows(?User $user, Model $resource): bool
    {
        return $user?->isAdminOfTeam(ResourceOperationTargets::teamId($resource)) ?? false;
    }

    /**
     * @return string The pretty-printed file, with a final newline.
     */
    public function handle(?User $user, Model $resource): string
    {
        abort_unless(self::allows($user, $resource), 403, 'Only a team admin can do this.');

        return json_encode(app(ConfigExporter::class)->export($resource->environment, $resource), JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n";
    }
}

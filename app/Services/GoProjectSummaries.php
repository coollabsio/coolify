<?php

namespace App\Services;

use App\Models\User;
use App\Services\Access\AccessResolver;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Process;
use Throwable;

class GoProjectSummaries
{
    /** @return array<string,array{servers:list<string>,count:int}>|null */
    public function read(string $binary, User $user, Collection $projects): ?array
    {
        $team = $user->currentTeam();
        $db = DB::connection()->getConfig();
        if (! $team || ! str_starts_with($binary, '/') || ! is_executable($binary)
            || $db['driver'] !== 'pgsql' || ! is_string($db['host']) || ! is_string($db['search_path'])) {
            return null;
        }

        // Match VisibleThroughAccessGrants. Multiple restricted layers need
        // intersection, so keep that uncommon case on the original reader.
        $restricted = [];
        foreach (app(AccessResolver::class)->layersFor($user, $team->id) as $layer) {
            if (! $layer->coversWholeTeam()) {
                $restricted[] = $layer;
            }
        }
        if (count($restricted) > 1) {
            return null;
        }
        $scope = $restricted[0] ?? null;
        $environments = $projects->flatMap(fn ($project) => $project->environments->modelKeys())->all();
        $uuids = $projects->pluck('uuid')->all();
        try {
            $result = Process::timeout(4)->env([
                'PGHOST' => $db['host'],
                'PGPORT' => (string) $db['port'],
                'PGUSER' => $db['username'],
                'PGPASSWORD' => (string) $db['password'],
                'PGDATABASE' => $db['database'],
                'PGSSLMODE' => $db['sslmode'],
                'COOLIFY_PROJECT_SCHEMA' => $db['search_path'],
            ])->input(json_encode([
                'team' => $team->id,
                'user' => $user->id,
                'projects' => $uuids,
                'environments' => $environments,
                'full' => $scope?->fullEnvironmentIds() ?? $environments,
                'resources' => $scope?->resourceUuids() ?? [],
            ], JSON_THROW_ON_ERROR))->run([$binary]);

            if (! $result->successful()) {
                return null;
            }
            $data = json_decode($result->output(), true, flags: JSON_THROW_ON_ERROR);
        } catch (Throwable) {
            // A timeout or bad response must not expose connection details.
            return null;
        }

        if (! is_array($data) || count($data) !== count($uuids)) {
            return null;
        }
        foreach ($uuids as $uuid) {
            $summary = $data[$uuid] ?? null;
            if (! is_int($summary['count'] ?? null) || $summary['count'] < 0
                || ! is_array($summary['servers'] ?? null) || ! array_is_list($summary['servers'])
                || ! array_all($summary['servers'], fn ($name) => is_string($name))) {
                return null;
            }
            sort($data[$uuid]['servers'], SORT_NATURAL | SORT_FLAG_CASE);
        }

        return $data;
    }
}

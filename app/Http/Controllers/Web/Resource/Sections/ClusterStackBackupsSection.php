<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Models\NodeStack;
use App\Support\ClusterStackData;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\Request;
use Illuminate\Support\Arr;

/**
 * The Backups page of a cluster stack (livewire/project/cluster-stack/partials/backups.blade.php):
 * components/resource/sections/ClusterStackBackups.svelte.
 */
class ClusterStackBackupsSection implements ResourceSection
{
    public static function routeNames(): array
    {
        return ['project.cluster-stack.backups'];
    }

    public static function component(): string
    {
        return 'ClusterStackBackups';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var NodeStack $resource */
        $workloads = ClusterStackData::workloads($resource);

        return [
            'pollInterval' => 10000,
            'services' => collect(ClusterStackData::services($resource, $workloads))
                ->map(fn (array $service, int $index): array => [
                    ...Arr::only($service, ['uuid', 'title', 'isDatabase', 'backupsHref']),
                    'backupSchedules' => ClusterStackData::backupSchedules($workloads[$index]),
                ])
                ->all(),
        ];
    }
}

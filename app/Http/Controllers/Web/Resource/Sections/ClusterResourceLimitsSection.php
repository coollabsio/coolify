<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Node\UpdateNodeWorkloadResources;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\Sections\Concerns\UpdatesClusterWorkload;
use App\Models\NodeWorkload;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Route;

/**
 * The Resource Limits page of a cluster application or cluster database
 * (cluster-application/partials/resource-limits.blade.php): components/resource/sections/ClusterResourceLimits.svelte.
 * The v4 resources have other limits (ResourceLimitsSection).
 */
class ClusterResourceLimitsSection extends Controller implements ResourceSection, SectionRoutes
{
    use UpdatesClusterWorkload;

    /** The keys of UpdateNodeWorkloadResources::fromInput() and the fields of the form. */
    private const FIELDS = [
        'cpu_limit' => 'cpuLimit',
        'cpu_reservation' => 'cpuReservation',
        'memory_limit_mb' => 'memoryLimitMb',
        'memory_reservation_mb' => 'memoryReservationMb',
    ];

    public static function routeNames(): array
    {
        return ['project.cluster-application.resource-limits'];
    }

    public static function component(): string
    {
        return 'ClusterResourceLimits';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var NodeWorkload $resource */
        $input = UpdateNodeWorkloadResources::toInput($resource->revisions()->latest('id')->first());

        return [
            'form' => collect(self::FIELDS)->mapWithKeys(fn (string $field, string $key): array => [$field => $input[$key]])->all(),
            'url' => self::url($request, 'resource-limits.save'),
        ];
    }

    public static function routes(string $type): void
    {
        Route::post('/resource-limits', [self::class, 'saveResources'])->name('project.cluster-application.resource-limits.save');
    }

    /**
     * Livewire Show::saveResources().
     */
    public function saveResources(Request $request): JsonResponse
    {
        $workload = $this->workloadToUpdate($request);

        return $this->save(function () use ($workload, $request): string {
            $input = array_map(fn (string $field): mixed => $request->input($field), self::FIELDS);
            UpdateNodeWorkloadResources::run($workload, UpdateNodeWorkloadResources::fromInput($input));

            return 'Resource settings saved. Redeploy to apply them.';
        }, self::FIELDS);
    }
}

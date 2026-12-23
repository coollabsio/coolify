<?php

namespace App\Actions\Dashboard;

use App\Enums\ApplicationDeploymentStatus;
use App\Models\ApplicationDeploymentQueue;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\DB;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The "Deployments" lists of the dashboard: up to five running or queued deployments and the five newest finished
 * ones of the team. Livewire\Dashboard\ActiveDeployments and the Svelte dashboard (Web\Dashboard\DashboardController)
 * use this action.
 */
class LoadDashboardDeployments
{
    use AsAction;

    private const COLUMNS = [
        'id',
        'application_id',
        'application_name',
        'deployment_url',
        'deployment_uuid',
        'pull_request_id',
        'server_name',
        'server_id',
        'status',
        'scan_gate_result',
        'created_at',
        'finished_at',
    ];

    private const ACTIVE_STATUSES = [
        ApplicationDeploymentStatus::IN_PROGRESS->value,
        ApplicationDeploymentStatus::QUEUED->value,
    ];

    /**
     * @param  Collection<int, string>  $teamApplicationIds  teamApplicationIds()
     * @return Collection<int, ApplicationDeploymentQueue>
     */
    public function active(Collection $teamApplicationIds): Collection
    {
        return $this->deploymentsQuery()
            ->whereIn('application_id', $teamApplicationIds)
            ->whereIn('status', self::ACTIVE_STATUSES)
            ->orderBy('status')
            ->orderBy('id')
            ->limit(5)
            ->get(self::COLUMNS);
    }

    /**
     * @param  Collection<int, string>  $teamApplicationIds  teamApplicationIds()
     * @return Collection<int, ApplicationDeploymentQueue>
     */
    public function recent(Collection $teamApplicationIds): Collection
    {
        if (DB::connection()->getDriverName() !== 'pgsql') {
            return $this->deploymentsQuery()
                ->whereIn('application_id', $teamApplicationIds)
                ->whereNotIn('status', self::ACTIVE_STATUSES)
                ->orderByDesc('id')
                ->limit(5)
                ->get(self::COLUMNS);
        }

        // With "application_id IN (...) ORDER BY id DESC" PostgreSQL scans the primary key backwards and can
        // read most of the table for a team without recent deployments. Take the five newest of each
        // application from idx_deployment_queues_app_id instead; the five newest of the team are among them.
        $newestPerApplication = ApplicationDeploymentQueue::query()
            ->select(self::COLUMNS)
            ->whereColumn('application_id', 'team_applications.id')
            ->whereNotIn('status', self::ACTIVE_STATUSES)
            ->orderByDesc('id')
            ->limit(5);

        return $this->deploymentsQuery()
            ->fromRaw('unnest(?::varchar[]) as team_applications(id)', ['{'.$teamApplicationIds->implode(',').'}'])
            ->joinLateral($newestPerApplication, 'application_deployment_queues')
            ->orderByDesc('application_deployment_queues.id')
            ->limit(5)
            ->get(array_map(fn (string $column) => "application_deployment_queues.{$column}", self::COLUMNS));
    }

    /**
     * The Application access grant scope also limits the IDs to the applications the current actor can see.
     *
     * @return Collection<int, string>
     */
    public function teamApplicationIds(int $teamId): Collection
    {
        return ApplicationDeploymentQueue::applicationIdsOwnedByTeam($teamId);
    }

    /**
     * The status label and badge type of livewire/dashboard/active-deployments.blade.php.
     *
     * @return array{0: string, 1: string}
     */
    public static function statusMeta(ApplicationDeploymentQueue $deployment): array
    {
        $status = (string) $deployment->status;
        if ($deployment->isImageScanBlocked()) {
            return ['Blocked', 'error'];
        }

        $label = match ($status) {
            'finished' => 'Success',
            'in_progress' => 'In progress',
            'cancelled-by-user' => 'Cancelled',
            'queued' => 'Queued',
            'failed' => 'Failed',
            default => str($status)->headline()->toString(),
        };

        $type = match ($status) {
            'finished' => 'success',
            'in_progress', 'queued' => 'warning',
            'failed' => 'error',
            default => 'neutral',
        };

        return [$label, $type];
    }

    private function deploymentsQuery(): Builder
    {
        return ApplicationDeploymentQueue::query()->with([
            'application' => fn ($query) => $query->withoutGlobalScope('withRelations')->select(['id', 'environment_id']),
            'application.environment.project',
        ]);
    }
}

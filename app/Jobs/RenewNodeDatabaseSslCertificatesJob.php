<?php

namespace App\Jobs;

use App\Actions\Node\EnsureNodeDatabaseSslCertificate;
use App\Models\NodeWorkload;
use App\Models\SslCertificate;
use App\Models\Team;
use App\Notifications\SslExpirationNotification;
use App\Services\Access\AccessResolver;
use Illuminate\Bus\Queueable;
use Illuminate\Contracts\Queue\ShouldBeEncrypted;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Bus\Dispatchable;
use Illuminate\Queue\InteractsWithQueue;
use Illuminate\Support\Facades\Log;
use Throwable;

/**
 * Renews the certificates of cluster databases 30 days before they expire, and notifies the team
 * of each database (decision 0034). The database gets the new certificate at its next deploy:
 * Coolify does not restart it.
 */
class RenewNodeDatabaseSslCertificatesJob implements ShouldBeEncrypted, ShouldQueue
{
    use Dispatchable, InteractsWithQueue, Queueable;

    public $tries = 1;

    public function handle(): void
    {
        $workloadIds = SslCertificate::query()
            ->where('resource_type', NodeWorkload::class)
            ->where('is_ca_certificate', false)
            ->where('valid_until', '<=', now()->addDays(EnsureNodeDatabaseSslCertificate::RENEW_DAYS_BEFORE_EXPIRY))
            ->pluck('resource_id');
        if ($workloadIds->isEmpty()) {
            return;
        }

        app(AccessResolver::class)->withoutVisibilityScope(function () use ($workloadIds): void {
            NodeWorkload::query()->whereKey($workloadIds)->where('enable_ssl', true)->with('environment.project')->get()
                ->filter(function (NodeWorkload $workload): bool {
                    try {
                        return EnsureNodeDatabaseSslCertificate::run($workload) !== null;
                    } catch (Throwable $exception) {
                        Log::error("Cannot renew the SSL certificate of cluster database {$workload->uuid}: {$exception->getMessage()}");

                        return false;
                    }
                })
                ->groupBy('team_id')
                ->each(fn ($workloads, $teamId) => Team::query()->find($teamId)?->notify(new SslExpirationNotification($workloads->values())));
        });
    }
}

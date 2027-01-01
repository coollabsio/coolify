<?php

namespace App\Jobs;

use App\Actions\Node\EnsureNodeDatabaseSslCertificate;
use App\Enums\NodeDatabaseType;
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
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Log;
use Throwable;

/**
 * Renews the certificates of cluster databases 30 days before they expire, and notifies the team
 * of each database (decision 0034). The database gets the new certificate at its next deploy:
 * Coolify does not restart it. A database that still runs with a certificate that expires within
 * REMIND_DAYS_BEFORE_EXPIRY days gets a second notice.
 */
class RenewNodeDatabaseSslCertificatesJob implements ShouldBeEncrypted, ShouldQueue
{
    use Dispatchable, InteractsWithQueue, Queueable;

    public $tries = 1;

    /** The second notice: the running certificate of a database that was not redeployed expires within these days. */
    public const REMIND_DAYS_BEFORE_EXPIRY = 7;

    public function handle(): void
    {
        $this->renew();
        $this->remindStaleRunningCertificates();
    }

    /**
     * Notifies once more when a database still runs with a certificate that expires soon, because
     * it was not redeployed after the renewal. The certificate of the deployed revision is the one
     * that the container loaded.
     */
    private function remindStaleRunningCertificates(): void
    {
        app(AccessResolver::class)->withoutVisibilityScope(function (): void {
            NodeWorkload::query()->where('enable_ssl', true)->with('environment.project')->get()
                ->filter(function (NodeWorkload $workload): bool {
                    try {
                        $secrets = $workload->deployedRevision()?->secrets ?? [];
                        $pem = $secrets[NodeDatabaseType::SSL_CERTIFICATE_FILE] ?? $secrets[NodeDatabaseType::SSL_PEM_FILE] ?? null;
                        $pem = is_array($pem) ? ($pem['value'] ?? null) : $pem;
                        $validTo = is_string($pem) ? (openssl_x509_parse($pem)['validTo_time_t'] ?? null) : null;
                        if (! is_int($validTo) || $validTo > now()->addDays(self::REMIND_DAYS_BEFORE_EXPIRY)->getTimestamp()) {
                            return false;
                        }

                        return Cache::add("node-database-ssl-reminder:{$workload->id}:{$validTo}", true, now()->addDays(self::REMIND_DAYS_BEFORE_EXPIRY + 1));
                    } catch (Throwable $exception) {
                        Log::error("Cannot check the running SSL certificate of cluster database {$workload->uuid}: {$exception->getMessage()}");

                        return false;
                    }
                })
                ->groupBy('team_id')
                ->each(fn ($workloads, $teamId) => Team::query()->find($teamId)?->notify(new SslExpirationNotification($workloads->values())));
        });
    }

    private function renew(): void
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

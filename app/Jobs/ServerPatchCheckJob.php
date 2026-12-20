<?php

namespace App\Jobs;

use App\Actions\Server\CheckUpdates;
use App\Actions\Server\ConfigureAutomaticSecurityUpdates;
use App\Events\ServerPatchCheckFinished;
use App\Models\Server;
use App\Notifications\Server\ServerPatchCheck;
use Illuminate\Bus\Queueable;
use Illuminate\Contracts\Queue\ShouldBeEncrypted;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Bus\Dispatchable;
use Illuminate\Queue\InteractsWithQueue;
use Illuminate\Queue\Middleware\WithoutOverlapping;
use Illuminate\Queue\SerializesModels;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Log;

class ServerPatchCheckJob implements ShouldBeEncrypted, ShouldQueue
{
    use Dispatchable, InteractsWithQueue, Queueable, SerializesModels;

    public $timeout = 600;

    public $tries = 1;

    /**
     * @param  bool  $manual  A check that a user started from the patches page, or the refresh after a run of the
     *                        automatic security updates. It saves the result also for a server that is not
     *                        functional, and it sends no "updates available" notification.
     */
    public function __construct(public Server $server, public bool $manual = false)
    {
        $this->onQueue(maintenance_queue());
    }

    public static function runningCacheKey(Server $server): string
    {
        return "server-patch-check-running:{$server->uuid}";
    }

    /**
     * Queues a manual check and marks it as running, so the patches page shows the progress after a reload.
     */
    public static function dispatchManual(Server $server): void
    {
        Cache::put(self::runningCacheKey($server), true, now()->addMinutes(15));
        self::dispatch($server, true);
    }

    public function middleware(): array
    {
        return [(new WithoutOverlapping('server-patch-check-'.$this->server->uuid))->expireAfter(600)->dontRelease()];
    }

    public function handle(): void
    {
        try {
            $team = data_get($this->server, 'team');
            if (! $team || $this->server->isTransferredAway()) {
                return;
            }

            if ($this->server->isFunctional() === false) {
                if ($this->manual) {
                    $this->saveResult(['error' => 'Server is not reachable or not ready.']);
                }

                return;
            }

            $previousError = $this->server->settings->patch_check_error;
            $patchData = CheckUpdates::run($this->server);
            $this->saveResult($patchData);

            if (isset($patchData['error'])) {
                // Notify only when the state changes from ok to error, not on every check of a broken server.
                if (blank($previousError)) {
                    $team->notify(new ServerPatchCheck($this->server, $patchData));
                }

                return;
            }

            $this->ensureAutomaticSecurityUpdates($patchData['package_manager'] ?? null);

            if (! $this->manual && $this->hasUpdatesToReport($patchData)) {
                $team->notify(new ServerPatchCheck($this->server, $patchData));
            }
        } catch (\Throwable $e) {
            Log::error('ServerPatchCheckJob failed: '.$e->getMessage(), [
                'server_id' => $this->server->id,
                'server_name' => $this->server->name,
                'error' => $e->getMessage(),
                'trace' => $e->getTraceAsString(),
            ]);
            $this->saveResult(['error' => $e->getMessage()]);
        } finally {
            Cache::forget(self::runningCacheKey($this->server));
            ServerPatchCheckFinished::dispatch($this->server->team_id, $this->server->uuid);
        }
    }

    /**
     * True when the check found updates that the user must install. While the automatic security updates are on,
     * security updates alone are not reported: the next run installs them, and the "Automatic security updates" notification
     * tells what it installed or that it failed.
     *
     * @param  array<string, mixed>  $patchData
     */
    private function hasUpdatesToReport(array $patchData): bool
    {
        $totalUpdates = (int) ($patchData['total_updates'] ?? 0);
        $securityUpdates = $patchData['security_updates'] ?? null;
        $automaticSecurityUpdates = $this->server->settings->is_auto_security_updates_enabled
            && ConfigureAutomaticSecurityUpdates::supportFor($patchData['package_manager'] ?? null);

        if ($automaticSecurityUpdates && $securityUpdates !== null) {
            return $totalUpdates - (int) $securityUpdates > 0;
        }

        return $totalUpdates > 0;
    }

    /**
     * Applies the automatic security updates configuration again when it is on in Coolify but missing on the server.
     * A failure is only logged, so that the patch check result is still saved and notified.
     */
    private function ensureAutomaticSecurityUpdates(?string $packageManager): void
    {
        $settings = $this->server->settings;
        if (! $settings->is_auto_security_updates_enabled || ! ConfigureAutomaticSecurityUpdates::supportFor($packageManager)) {
            return;
        }

        try {
            if (ConfigureAutomaticSecurityUpdates::ensureConfigured($this->server, $packageManager, (string) $settings->auto_security_updates_time)) {
                Log::info('Automatic security updates were configured again on the server.', ['server_id' => $this->server->id]);
            }
        } catch (\Throwable $e) {
            Log::warning('Could not configure automatic security updates again: '.$e->getMessage(), ['server_id' => $this->server->id]);
        }
    }

    /**
     * @param  array<string, mixed>  $patchData
     */
    private function saveResult(array $patchData): void
    {
        $error = $patchData['error'] ?? null;

        $this->server->settings->forceFill([
            'patch_check_result' => $error === null ? $patchData : Arr::only($patchData, ['osId', 'package_manager']),
            'patch_check_error' => $error === null ? null : (string) $error,
            'patch_checked_at' => now(),
        ])->saveQuietly();
    }
}

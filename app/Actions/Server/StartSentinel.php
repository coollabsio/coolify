<?php

namespace App\Actions\Server;

use App\Enums\TrafficIpMode;
use App\Events\SentinelRestarted;
use App\Jobs\PullSentinelReportJob;
use App\Jobs\ServerManagerJob;
use App\Models\Server;
use Illuminate\Contracts\Cache\LockTimeoutException;
use Illuminate\Support\Facades\Cache;
use Lorisleiva\Actions\Concerns\AsAction;

class StartSentinel
{
    use AsAction;

    /** Longer than one start, including the image pull. */
    public const LOCK_SECONDS = 300;

    /** Shorter than the 120 second timeout of CheckAndStartSentinelJob. */
    public const LOCK_WAIT_SECONDS = 90;

    /**
     * A PEM file of CA certificates in the Sentinel directory of the server (mounted on /app/db).
     * When it exists, Sentinel gets PUSH_ENDPOINT_CA_PATH and trusts these CAs for HTTPS requests
     * to Coolify, for an instance with a certificate from a private CA. Older Sentinel versions ignore the variable.
     */
    public const PUSH_ENDPOINT_CA_FILE = 'push-endpoint-ca.pem';

    public static function lockKey(Server $server): string
    {
        return 'sentinel-start:'.$server->uuid;
    }

    /**
     * Sentinel and the proxy both mount this host path, and Sentinel reads the access log at the same path.
     */
    public static function trafficLogDirectory(Server $server): string
    {
        return devHostDockerPath($server, rtrim($server->proxyPath(), '/'));
    }

    /**
     * Sentinel reads the proxy access log only when analytics is on and a Traefik or Caddy proxy writes it.
     * After a switch to a proxy without analytics support, Sentinel must not keep the old log mount.
     */
    public static function collectsTraffic(Server $server): bool
    {
        return $server->isTrafficAnalyticsEnabled() && $server->hasTrafficAnalyticsProxy();
    }

    public static function sentinelTrafficEnvironment(Server $server): array
    {
        if (! self::collectsTraffic($server)) {
            return [];
        }

        $logPath = self::trafficLogDirectory($server).'/access.log';
        $settings = $server->settings;
        $env = [
            'TRAFFIC_ENABLED' => 'true',
            'TRAFFIC_PROXY_TYPE' => 'auto',
            'TRAFFIC_ACCESS_LOG_PATH' => $logPath,
            'TRAFFIC_TOPN' => (string) ($settings->traffic_topn ?: 50),
            'TRAFFIC_SAMPLE_THRESHOLD' => (string) ($settings->traffic_sample_threshold ?? 0),
            'TRAFFIC_RETENTION_1H_DAYS' => (string) ($settings->traffic_retention_1h_days ?: 30),
            'TRAFFIC_RETENTION_1D_DAYS' => (string) ($settings->traffic_retention_1d_days ?: 395),
            'GEOIP_ENABLED' => $settings->is_geoip_enabled ? 'true' : 'false',
            'GEOIP_REFRESH_DAYS' => (string) ($settings->geoip_refresh_days ?: 30),
            'TRAFFIC_IP_MODE' => TrafficIpMode::forServer($server)->value,
        ];
        $license = data_get($settings, 'geoip_maxmind_license_key');
        if ($settings->is_geoip_enabled && filled($license)) {
            $env['GEOIP_MAXMIND_LICENSE_KEY'] = $license;
        }

        return $env;
    }

    /**
     * Sentinel 1.1.8 and later archive the logs of Coolify-managed containers under /app/db/container-logs.
     * Older Sentinel versions ignore these variables.
     *
     * @return array<string, string>
     */
    public static function sentinelLogArchiveEnvironment(Server $server): array
    {
        $settings = $server->settings;

        return [
            'LOG_ARCHIVE_ENABLED' => $settings->is_container_log_archive_enabled ? 'true' : 'false',
            'LOG_ARCHIVE_MAX_FILE_MB' => (string) $settings->log_archive_max_file_mb,
            'LOG_ARCHIVE_MAX_TOTAL_MB' => (string) $settings->log_archive_max_total_mb,
            'LOG_ARCHIVE_RETENTION_DAYS' => (string) $settings->log_archive_retention_days,
        ];
    }

    /**
     * Sentinel opens the access log once at startup and never retries, so the file must exist
     * before the container starts. `touch` keeps an existing log intact.
     *
     * @return array<int, string>
     */
    public static function trafficLogPreparationCommands(Server $server): array
    {
        if (! $server->isTrafficAnalyticsEnabled() || ! $server->supportsTrafficAnalytics()) {
            return [];
        }

        $directory = self::trafficLogDirectory($server);

        return [
            'mkdir -p '.escapeshellarg($directory),
            'touch '.escapeshellarg($directory.'/access.log'),
        ];
    }

    /**
     * Docker reads an env file line by line, so a line break in a value would add a variable.
     *
     * @param  array<string, mixed>  $environments
     */
    public static function envFileContent(array $environments): string
    {
        $lines = [];
        foreach ($environments as $key => $value) {
            if (preg_match('/[\r\n]/', (string) $value)) {
                throw new \RuntimeException("The Sentinel setting {$key} must not contain a line break.");
            }
            $lines[] = "{$key}={$value}";
        }

        return implode("\n", $lines)."\n";
    }

    /**
     * @throws LockTimeoutException when another start for the server does not finish in time
     */
    public function handle(Server $server, bool $restart = false, ?string $latestVersion = null, ?string $customImage = null): void
    {
        if (! $server->isSentinelEnabled()) {
            return;
        }

        // Two starts at the same time both remove the container, and then the second `docker run`
        // fails because the first one already uses the coolify-sentinel name.
        Cache::lock(self::lockKey($server), self::LOCK_SECONDS)->block(
            self::LOCK_WAIT_SECONDS,
            fn () => $this->start($server, $restart, $latestVersion, $customImage),
        );
    }

    private function start(Server $server, bool $restart, ?string $latestVersion, ?string $customImage): void
    {
        // A start that waited for the lock must use the settings saved in the meantime,
        // and must not start Sentinel again after it was turned off in the meantime.
        $server->refresh();
        if (! $server->isSentinelEnabled()) {
            return;
        }
        if ($restart) {
            StopSentinel::removeContainer($server);
        }
        $version = $latestVersion ?? get_latest_sentinel_version();
        $metricsHistory = data_get($server, 'settings.sentinel_metrics_history_days');
        $refreshRate = data_get($server, 'settings.sentinel_metrics_refresh_rate_seconds');
        $pushInterval = data_get($server, 'settings.sentinel_push_interval_seconds');
        $token = $server->settings->ensureValidSentinelToken();
        $debug = data_get($server, 'settings.is_sentinel_debug_enabled');
        $mountDir = devHostDockerPath($server, base_configuration_dir().'/sentinel');
        $image = coolifyRegistryUrl().'/coollabsio/sentinel:'.$version;
        // In pull mode Coolify reads the report over SSH (PullSentinelReportJob), so the server needs no route to Coolify.
        // Older Sentinel versions exit without PUSH_ENDPOINT even when push is off, so pull mode still sends one when it exists.
        $push = $server->settings->is_sentinel_pull_enabled
            ? array_filter(['PUSH_ENABLED' => 'false', 'PUSH_ENDPOINT' => rescue(fn () => $server->settings->ensureSentinelUrl(), null, false)])
            : ['PUSH_ENDPOINT' => $server->settings->ensureSentinelUrl()];
        $environments = [
            'TOKEN' => $token,
            'DEBUG' => $debug ? 'true' : 'false',
            ...$push,
            'PUSH_INTERVAL_SECONDS' => $pushInterval,
            'COLLECTOR_ENABLED' => $server->isMetricsEnabled() ? 'true' : 'false',
            'COLLECTOR_REFRESH_RATE_SECONDS' => $refreshRate,
            'COLLECTOR_RETENTION_PERIOD_DAYS' => $metricsHistory,
        ];
        $environments = array_merge(
            $environments,
            self::sentinelTrafficEnvironment($server),
            self::sentinelLogArchiveEnvironment($server),
        );
        $labels = [
            'coolify.managed' => 'true',
        ];
        if (isDev()) {
            // data_set($environments, 'DEBUG', 'true');
            if ($customImage && ! empty($customImage)) {
                $image = $customImage;
            }
        }
        $envFile = devHostDockerPath($server, base_configuration_dir().'/sentinel.env');
        $envFileContent = self::envFileContent($environments);
        $dockerLabels = implode(' ', array_map(fn ($key, $value) => "$key=$value", array_keys($labels), $labels));
        $trafficLogDirectory = self::trafficLogDirectory($server);
        $trafficMount = self::collectsTraffic($server)
            ? '-v '.escapeshellarg("{$trafficLogDirectory}:{$trafficLogDirectory}:ro").' '
            : '';
        $network = $server->isLocalhost() ? ' --network coolify' : '';
        // A userns-remap daemon refuses --pid host unless the container opts out of remapping.
        // On other daemons --userns host has no effect. https://docs.docker.com/engine/security/userns-remap/
        $dockerCommand = "docker run -d$network --env-file $envFile --name coolify-sentinel --restart unless-stopped -v /var/run/docker.sock:/var/run/docker.sock -v $mountDir:/app/db {$trafficMount}--userns host --pid host --health-cmd \"curl --fail http://127.0.0.1:8888/api/health || exit 1\" --health-start-period 120s --health-interval 10s --health-retries 3 --add-host=host.docker.internal:host-gateway --label $dockerLabels $image";

        $server->sentinelHeartbeat(isReset: true);
        $server->forceFill(['sentinel_waiting_since' => now()])->save();

        instant_remote_process([
            'docker rm -f coolify-sentinel || true',
            "mkdir -p $mountDir",
            // Sentinel does not clean up the archive when it is off, so the saved logs are deleted here.
            ...($server->settings->is_container_log_archive_enabled ? [] : ['rm -rf '.escapeshellarg("{$mountDir}/container-logs")]),
            ...self::trafficLogPreparationCommands($server),
            'sh -ec '.escapeshellarg(implode("\n", [
                'trap '.escapeshellarg("rm -f $envFile").' EXIT',
                // The mode is set before the token is written, so it does not depend on the umask of the server.
                "rm -f $envFile",
                "touch $envFile",
                "chmod 600 $envFile",
                "echo '".base64_encode($envFileContent)."' | base64 -d | tee $envFile > /dev/null",
                'if [ -f '.escapeshellarg("{$mountDir}/".self::PUSH_ENDPOINT_CA_FILE).' ]; then echo '.escapeshellarg('PUSH_ENDPOINT_CA_PATH=/app/db/'.self::PUSH_ENDPOINT_CA_FILE)." >> $envFile; fi",
                $dockerCommand,
                // Docker keeps the environment in the container configuration, so restarts do not read the file again.
                "rm -f $envFile",
                'trap - EXIT',
            ])),
            "chown -R 9999:root $mountDir",
            "chmod -R 700 $mountDir",
        ], $server);

        $server->settings->is_sentinel_enabled = true;
        $server->settings->save();
        $server->refresh();
        if ($server->sentinel_waiting_since !== null) {
            $server->forceFill(['sentinel_waiting_since' => now()])->save();
        }

        // Dispatch event to notify UI components
        SentinelRestarted::dispatch($server, $version);

        // The first scheduled pull can be up to a minute away, so pull as soon as the Sentinel API is up
        // and start the pull interval from this pull.
        if ($server->settings->is_sentinel_pull_enabled) {
            Cache::put(ServerManagerJob::sentinelPullDueCacheKey($server), true, ServerManagerJob::sentinelPullSpacingSeconds($server));
            PullSentinelReportJob::dispatch($server)->delay(now()->addSeconds(10));
        }
    }
}

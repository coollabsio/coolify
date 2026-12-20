<?php

namespace App\Actions\Server\Patching;

use App\Actions\Server\ConfigureAutomaticSecurityUpdates;
use App\Jobs\ServerAutoSecurityUpdatesCheckJob;
use App\Models\Server;
use Cron\CronExpression;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the check frequency and the maintenance window of the Patching page of a server (Livewire\Server\Security\Patches
 * and Web\Server\ServerSecurityPatchesController). The caller authorizes `update` on the server.
 */
class SaveServerPatchSettings
{
    use AsAction;

    public const INVALID_TIME_MESSAGE = 'Invalid time. Use the 24-hour format HH:MM, for example 03:00.';

    /**
     * @throws \Exception with the message for the user
     */
    public function handle(Server $server, string $patchCheckFrequency, string $autoSecurityUpdatesTime): void
    {
        $settings = $server->settings;

        $frequency = trim($patchCheckFrequency);
        if ($frequency !== '' && ! self::isValidPatchCheckFrequency($frequency)) {
            throw new \Exception('Invalid check frequency. Use a cron expression or a preset (daily, weekly, monthly) that runs at most once per hour.');
        }
        $time = trim($autoSecurityUpdatesTime);
        if (preg_match(ConfigureAutomaticSecurityUpdates::TIME_PATTERN, $time) !== 1) {
            throw new \Exception(self::INVALID_TIME_MESSAGE);
        }

        if ($settings->is_auto_security_updates_enabled && $time !== $settings->auto_security_updates_time) {
            self::applyAutomaticSecurityUpdates($server, true, $time);
        }

        $settings->patch_check_frequency = $frequency === '' ? null : $frequency;
        $settings->auto_security_updates_time = $time;
        $changedFields = auditChangedFields($settings);
        $settings->save();
        if ($changedFields !== []) {
            ServerPatching::audit($server, 'patch_settings_updated', ['changed_fields' => $changedFields]);
        }
    }

    /**
     * Turns automatic security updates on or off ("Turn on" / "Turn off" after the confirmation).
     *
     * @return bool the new state
     *
     * @throws \Exception with the message for the user
     */
    public static function toggleAutomaticSecurityUpdates(Server $server, string $autoSecurityUpdatesTime): bool
    {
        $settings = $server->settings;
        $enabled = ! $settings->is_auto_security_updates_enabled;
        $time = trim($autoSecurityUpdatesTime);
        if (preg_match(ConfigureAutomaticSecurityUpdates::TIME_PATTERN, $time) !== 1) {
            throw new \Exception(self::INVALID_TIME_MESSAGE);
        }

        self::applyAutomaticSecurityUpdates($server, $enabled, $time);
        $settings->is_auto_security_updates_enabled = $enabled;
        $settings->auto_security_updates_time = $time;
        $settings->auto_security_updates_last_run = null;
        $settings->save();
        if ($enabled) {
            ServerAutoSecurityUpdatesCheckJob::dispatch($server);
        }

        return $enabled;
    }

    /**
     * Reads the timers, the journal, and the log of the automatic updates from the server ("Show log" of the
     * Patching page). The caller authorizes `viewSecurity` and checks that this instance manages the server.
     */
    public static function automaticUpdatesLog(Server $server): string
    {
        $packageManager = data_get($server->settings->patch_check_result, 'package_manager');
        if (! ConfigureAutomaticSecurityUpdates::supportFor($packageManager)) {
            throw new \Exception('The update log is available only on Debian, Ubuntu, and RHEL-family servers. Run "Check for updates" first, so Coolify knows the package manager.');
        }
        $output = trim((string) instant_remote_process([ConfigureAutomaticSecurityUpdates::logCommand($packageManager)], $server));

        return $output === '' ? 'The server returned no log output.' : $output;
    }

    /**
     * A valid cron expression or preset that runs at most once per hour, because every check runs the package manager.
     */
    public static function isValidPatchCheckFrequency(string $frequency): bool
    {
        if (! validate_cron_expression($frequency)) {
            return false;
        }
        $runs = (new CronExpression(VALID_CRON_STRINGS[$frequency] ?? $frequency))->getMultipleRunDates(5);
        for ($i = 1; $i < count($runs); $i++) {
            if ($runs[$i]->getTimestamp() - $runs[$i - 1]->getTimestamp() < 3600) {
                return false;
            }
        }

        return true;
    }

    private static function applyAutomaticSecurityUpdates(Server $server, bool $enabled, string $time): void
    {
        ServerPatching::ensureManagedHere($server);
        $packageManager = data_get($server->settings->patch_check_result, 'package_manager');
        if (! ConfigureAutomaticSecurityUpdates::supportFor($packageManager)) {
            throw new \Exception('Automatic security updates are supported only on Debian, Ubuntu, and RHEL-family servers. Run "Check for updates" first, so Coolify knows the package manager.');
        }

        $auditContext = ['enabled' => $enabled, 'time' => $time, 'package_manager' => $packageManager];
        try {
            ConfigureAutomaticSecurityUpdates::run($server, $packageManager, $enabled, $time);
        } catch (\Throwable $e) {
            ServerPatching::audit($server, 'auto_security_updates_updated', [...$auditContext, 'result' => 'failed', 'error' => class_basename($e)], 'error');

            throw $e;
        }
        ServerPatching::audit($server, 'auto_security_updates_updated', [...$auditContext, 'result' => 'success']);
    }
}

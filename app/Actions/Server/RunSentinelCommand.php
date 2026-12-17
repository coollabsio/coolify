<?php

namespace App\Actions\Server;

use App\Models\Server;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The buttons of the "Sentinel" page of a server: restart Sentinel, regenerate its token (which restarts it), and
 * restore the default configuration (then restart). Each writes its audit log entry. The Livewire component
 * (Livewire\Server\Sentinel) and its Svelte version (Web\Server\ServerSentinelController) use this action.
 * The caller authorizes `manageSentinel` on the server.
 */
class RunSentinelCommand
{
    use AsAction;

    public const RESTART = 'restart';

    public const REGENERATE_TOKEN = 'regenerate-token';

    public const RESTORE_DEFAULTS = 'restore-defaults';

    /**
     * @param  string|null  $customImage  a Sentinel image for a restart (development instances only)
     * @param  (\Closure(): mixed)|null  $beforeRestart  For RESTORE_DEFAULTS: runs after the defaults are saved, before the restart.
     */
    public function handle(Server $server, string $command, ?string $customImage = null, ?\Closure $beforeRestart = null): void
    {
        $event = match ($command) {
            self::RESTART => 'ui.server.sentinel.restarted',
            self::REGENERATE_TOKEN => 'ui.server.sentinel.token_regenerated',
            self::RESTORE_DEFAULTS => 'ui.server.sentinel.defaults_restored',
        };

        match ($command) {
            self::RESTART => $server->restartSentinel(isDev() ? $customImage : null),
            self::REGENERATE_TOKEN => $server->settings->generateSentinelToken(),
            self::RESTORE_DEFAULTS => $server->settings->restoreDefaultSentinelConfiguration(),
        };

        if ($command === self::RESTORE_DEFAULTS) {
            if ($beforeRestart !== null) {
                $beforeRestart();
            }
            $server->restartSentinel();
        }

        auditLog($event, [
            'team_id' => $server->team_id,
            'server_uuid' => $server->uuid,
            'server_name' => $server->name,
        ]);
    }
}

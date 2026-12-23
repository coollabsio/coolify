<?php

namespace App\Actions\Server;

use App\Helpers\SshMultiplexingHelper;
use App\Jobs\ServerConnectionCheckJob;
use App\Models\Server;
use App\Models\ServerSetting;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Changes the SSH host key settings of a server (the "SSH host key" section of the Security page:
 * Livewire\Server\Security\HostKey and Web\Server\ServerSecurityController), then checks the connection again in
 * the queue. The caller authorizes `update` on the server, calls ensureManagedHere(), and confirms the password
 * (all changes but the mode) before it calls this action.
 */
class ChangeServerHostKey
{
    use AsAction;

    public const SAVED_MESSAGE = 'The host key settings were saved. Coolify now checks the connection again.';

    /**
     * @param  'trust'|'reset'|'disable'|'mode'  $change
     * @param  array{pendingKeyHash?: string, disabled?: bool, mode?: string}  $input
     */
    public function handle(Server $server, string $change, array $input = []): void
    {
        [$action, $apply] = match ($change) {
            'trust' => ['trusted', function (ServerSetting $settings) use ($input) {
                if (blank($settings->ssh_host_key_pending)) {
                    throw new \RuntimeException('There is no new host key to trust.');
                }
                if (! hash_equals(hash('sha256', $settings->ssh_host_key_pending), (string) ($input['pendingKeyHash'] ?? ''))) {
                    throw new \RuntimeException('The server sent another new host key. Reload the page and compare the key again.');
                }
                $settings->forceFill([
                    'ssh_host_key' => $settings->ssh_host_key_pending,
                    'ssh_host_key_source' => 'manual',
                    'ssh_host_key_trusted_at' => now(),
                    'ssh_host_key_pending' => null,
                ]);
            }],
            'reset' => ['reset', fn (ServerSetting $settings) => $settings->forceFill([
                'ssh_host_key' => null,
                'ssh_host_key_source' => null,
                'ssh_host_key_trusted_at' => null,
                'ssh_host_key_pending' => null,
            ])],
            'disable' => [($input['disabled'] ?? false) ? 'check_disabled' : 'check_enabled', fn (ServerSetting $settings) => $settings->forceFill([
                'is_ssh_host_key_check_disabled' => (bool) ($input['disabled'] ?? false),
                'is_ssh_host_key_check_enforced' => ($input['disabled'] ?? false) ? false : $settings->is_ssh_host_key_check_enforced,
            ])],
            'mode' => [($input['mode'] ?? null) === 'enforce' ? 'check_enforced' : 'check_not_enforced', function (ServerSetting $settings) use ($input) {
                if ($settings->is_ssh_host_key_check_disabled) {
                    throw new \RuntimeException('The host key check is disabled for this server. Reload the page and enable the check first.');
                }
                $settings->forceFill(['is_ssh_host_key_check_enforced' => ($input['mode'] ?? null) === 'enforce']);
            }],
        };

        // The change ends with a connection check, which logs in to the server like a validation.
        Server::throttleValidation($server->team_id, $server->ip);

        $settings = $server->settings->refresh();
        $previousFingerprints = ServerSetting::sshHostKeyFingerprints($settings->ssh_host_key);
        $apply($settings);
        $settings->save();

        auditLog("ui.server.ssh_host_key.{$action}", [
            'team_id' => $server->team_id,
            'server_uuid' => $server->uuid,
            'server_name' => $server->name,
            'previous_fingerprints' => $previousFingerprints,
            'fingerprints' => ServerSetting::sshHostKeyFingerprints($settings->ssh_host_key),
        ]);

        SshMultiplexingHelper::removeMuxFileAfterHostKeyChange($server);
        // The check can take up to a minute on a slow server, so it runs in the queue and the page polls for the result.
        ServerConnectionCheckJob::dispatch($server);
    }

    /**
     * A transferred server is an archive: another instance manages the host.
     */
    public static function ensureManagedHere(Server $server): void
    {
        if (! $server->refresh()->canBeValidated()) {
            throw new \RuntimeException('This server was transferred to another Coolify instance.');
        }
    }
}

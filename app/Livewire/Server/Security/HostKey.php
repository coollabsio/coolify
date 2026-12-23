<?php

namespace App\Livewire\Server\Security;

use App\Actions\Server\ChangeServerHostKey;
use App\Helpers\SshMultiplexingHelper;
use App\Models\Server;
use App\Models\ServerSetting;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Component;
use Livewire\Features\SupportEvents\Event;

class HostKey extends Component
{
    use AuthorizesRequests;

    public Server $server;

    public array $parameters = [];

    /** The dropdown value: "warn" or "enforce". */
    public string $checkMode = 'warn';

    public function mount(string $server_uuid)
    {
        try {
            $this->server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
            $this->authorize('update', $this->server);
            $this->parameters = get_route_parameters();
        } catch (\Throwable) {
            return redirect()->route('server.index');
        }
    }

    /**
     * @param  string  $pendingKeyHash  SHA-256 of the pending key that the page showed, so that a key that changed later is not trusted.
     */
    public function trustPendingKey(string $pendingKeyHash, ?string $password): bool|string|Event
    {
        return $this->changeHostKey($password, 'trust', ['pendingKeyHash' => $pendingKeyHash]);
    }

    public function resetHostKey(?string $password): bool|string|Event
    {
        return $this->changeHostKey($password, 'reset');
    }

    /**
     * @param  bool  $disabled  The state that the button showed, so that a page open in another tab cannot turn the check back on.
     */
    public function setHostKeyCheckDisabled(bool $disabled, ?string $password): bool|string|Event
    {
        return $this->changeHostKey($password, 'disable', ['disabled' => $disabled]);
    }

    /**
     * Refuses a changed host key on this server ("enforce"), also when the instance only warns, or follows the instance
     * again ("warn"). Saved at once from the dropdown, without a password: warn still reports a changed key.
     * Refused while the check is disabled, so that a page open in another tab cannot turn the check back on without a password.
     */
    public function setHostKeyCheckMode(string $mode): bool|string|Event
    {
        if (! in_array($mode, ['warn', 'enforce'], true)) {
            return false;
        }

        return $this->changeHostKey(null, 'mode', ['mode' => $mode], confirmPassword: false);
    }

    /**
     * @param  'trust'|'reset'|'disable'|'mode'  $change
     * @param  array<string, mixed>  $input
     */
    private function changeHostKey(?string $password, string $change, array $input = [], bool $confirmPassword = true): bool|string|Event
    {
        try {
            $this->authorize('update', $this->server);
            ChangeServerHostKey::ensureManagedHere($this->server);
            if ($confirmPassword && ! verifyPasswordConfirmation($password, $this)) {
                return 'The provided password is incorrect.';
            }
            ChangeServerHostKey::run($this->server, $change, $input);
            $this->dispatch('hostKeySettingsChanged')->to(Index::class);
            $this->dispatch('success', ChangeServerHostKey::SAVED_MESSAGE);

            return true;
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function render(): View
    {
        $settings = $this->server->settings;
        $this->checkMode = $settings->is_ssh_host_key_check_enforced ? 'enforce' : 'warn';

        return view('livewire.server.security.host-key', [
            'mode' => SshMultiplexingHelper::hostKeyCheckingMode($this->server),
            'instanceMode' => config('constants.ssh.host_key_checking'),
            'fingerprints' => ServerSetting::sshHostKeyFingerprints($settings->ssh_host_key),
            'pendingFingerprints' => ServerSetting::sshHostKeyFingerprints($settings->ssh_host_key_pending),
        ]);
    }
}

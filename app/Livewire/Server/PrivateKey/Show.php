<?php

namespace App\Livewire\Server\PrivateKey;

use App\Models\PrivateKey;
use App\Models\Server;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Http\Exceptions\ThrottleRequestsException;
use Illuminate\Support\Facades\DB;
use Livewire\Component;

class Show extends Component
{
    use AuthorizesRequests;

    public Server $server;

    public $privateKeys = [];

    public $parameters = [];

    public function mount(string $server_uuid)
    {
        try {
            $this->server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
            $this->loadPrivateKeys();
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    private function loadPrivateKeys(): void
    {
        $this->privateKeys = PrivateKey::where('team_id', $this->server->team_id)->get()
            ->where('is_git_related', false)
            ->sortBy(fn (PrivateKey $privateKey) => $privateKey->id !== $this->server->private_key_id)
            ->values();
    }

    public function setPrivateKey($privateKeyId)
    {
        $ownedPrivateKey = PrivateKey::where('team_id', $this->server->team_id)->find(filter_var($privateKeyId, FILTER_VALIDATE_INT, FILTER_NULL_ON_FAILURE));
        if (is_null($ownedPrivateKey)) {
            $this->dispatch('error', 'You are not allowed to use this private key.');

            return;
        }
        $this->authorize('update', $this->server);
        if ($this->server->isTransferredAway()) {
            $this->dispatch('error', 'The private key of a transferred server cannot be changed.');

            return;
        }
        try {
            Server::throttleValidation($this->server->team_id, $this->server->ip);
        } catch (ThrottleRequestsException $e) {
            return handleError($e, $this);
        }
        try {
            DB::transaction(function () use ($ownedPrivateKey) {
                $this->server->privateKey()->associate($ownedPrivateKey);
                $this->server->save();
                ['uptime' => $uptime, 'error' => $error] = $this->server->validateConnection(justCheckingNewKey: true);
                if (! $uptime) {
                    throw new \Exception($this->unreachableMessage($error));
                }
            });
            $this->loadPrivateKeys();
            $this->dispatch('success', 'Private key updated successfully.');
            $this->dispatch('refreshServerShow');
        } catch (\Exception $e) {
            $this->server->refresh();
            $this->server->validateConnection();
            $this->dispatch('error', $e->getMessage());
        }
    }

    public function generatePrivateKey(string $type): void
    {
        try {
            $this->authorize('create', PrivateKey::class);
            $this->authorize('update', $this->server);

            if (! in_array($type, PrivateKey::GENERATABLE_TYPES, true)) {
                $this->dispatch('error', 'Invalid private key type.');

                return;
            }

            $keyData = PrivateKey::generateNewKeyPair($type);
            $privateKey = PrivateKey::createAndStore([
                'name' => $keyData['name'],
                'description' => $keyData['description'],
                'private_key' => $keyData['private_key'],
                'team_id' => $this->server->team_id,
            ]);

            $this->loadPrivateKeys();
            $this->dispatch('copyPublicKeyToClipboard', publicKey: $privateKey->public_key);
            $this->dispatch('success', 'Private key created successfully.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function checkConnection()
    {
        try {
            $this->authorize('update', $this->server);
            Server::throttleValidation($this->server->team_id, $this->server->ip);
            ['uptime' => $uptime, 'error' => $error] = $this->server->validateConnection();
            if ($uptime) {
                $this->dispatch('success', 'Server is reachable.');
                $this->dispatch('refreshServerShow');
            } else {
                $this->dispatch('error', $this->unreachableMessage($error));

                return;
            }
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    private function unreachableMessage(?string $error): string
    {
        $sanitizedError = htmlspecialchars($error ?? '', ENT_QUOTES, 'UTF-8');

        return 'Server is not reachable.<br><br>Check this <a target="_blank" class="underline" href="https://coolify.io/docs/knowledge-base/server/openssh">documentation</a> for further help.<br><br>Error: '.$sanitizedError;
    }

    public function render()
    {
        return view('livewire.server.private-key.show');
    }
}

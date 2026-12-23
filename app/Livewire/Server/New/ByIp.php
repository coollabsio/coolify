<?php

namespace App\Livewire\Server\New;

use App\Actions\Server\NewServer\CreateManualServer;
use App\Actions\Server\NewServer\GenerateNewServerPrivateKey;
use App\Actions\Server\NewServer\NewServerRejected;
use App\Enums\ServerRole;
use App\Livewire\Server\New\Concerns\SetsImageScanning;
use App\Models\PrivateKey;
use App\Models\Server;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Locked;
use Livewire\Component;

class ByIp extends Component
{
    use AuthorizesRequests;
    use SetsImageScanning;

    #[Locked]
    public $private_keys;

    #[Locked]
    public $limit_reached;

    public ?int $private_key_id = null;

    public $new_private_key_name;

    public $new_private_key_description;

    public $new_private_key_value;

    public string $name;

    public ?string $description = null;

    public string $ip;

    public string $user = 'root';

    public int $port = 22;

    public string $server_role = ServerRole::BOTH->value;

    public function mount()
    {
        $this->name = generate_random_name();
        $this->private_key_id = $this->private_keys->first()?->id;
    }

    protected function rules(): array
    {
        return CreateManualServer::rules(currentTeam()->id);
    }

    protected function messages(): array
    {
        return CreateManualServer::messages();
    }

    public function getListeners(): array
    {
        return [
            'privateKeyCreated' => 'handlePrivateKeyCreated',
        ];
    }

    public function setPrivateKey(string $private_key_id)
    {
        $this->private_key_id = $private_key_id;
    }

    public function generatePrivateKey(string $type): void
    {
        try {
            $this->authorize('create', PrivateKey::class);

            if (! in_array($type, GenerateNewServerPrivateKey::TYPES, true)) {
                $this->dispatch('error', 'Invalid private key type.');

                return;
            }

            $privateKey = GenerateNewServerPrivateKey::run($type, currentTeam()->id);

            $this->handlePrivateKeyCreated($privateKey->id);
            $this->dispatch('success', 'Private key created successfully.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function handlePrivateKeyCreated($keyId): void
    {
        $this->private_keys = PrivateKey::ownedAndOnlySShKeys()->where('id', '!=', 0)->get();
        $this->private_key_id = $keyId;
        $this->resetErrorBag('private_key_id');
    }

    public function instantSave()
    {
        // $this->dispatch('success', 'Application settings updated!');
    }

    public function submit()
    {
        $this->validate();
        try {
            $this->authorize('create', Server::class);
            $this->ip = Server::normalizeIp($this->ip);
            try {
                $server = CreateManualServer::run([
                    'name' => $this->name,
                    'description' => $this->description,
                    'ip' => $this->ip,
                    'user' => $this->user,
                    'port' => $this->port,
                    'private_key_id' => $this->private_key_id,
                    'server_role' => $this->server_role,
                ], currentTeam()->id, $this->scan_images === 'on');
            } catch (NewServerRejected $e) {
                return $this->dispatch('error', $e->getMessage());
            }

            return redirectRoute($this, 'server.show', [$server->uuid]);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }
}

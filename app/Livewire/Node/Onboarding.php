<?php

namespace App\Livewire\Node;

use App\Models\Node;
use App\Support\NodeOnboarding;
use DomainException;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Validation\ValidationException;
use Illuminate\View\View;
use Livewire\Attributes\Locked;
use Livewire\Attributes\Url;
use Livewire\Component;

class Onboarding extends Component
{
    use AuthorizesRequests;

    public int $step = 1;

    public string $name = '';

    public string $ip = '';

    public string $user = 'root';

    public int $port = 22;

    public ?int $privateKeyId = null;

    public string $coolifyUrl = '';

    public string $clusterMode = 'existing';

    public string $clusterUuid = '';

    public string $clusterName = '';

    public string $imageStorage = 'local';

    public string $imageRepository = '';

    public string $imageRegistryCredentialUuid = '';

    #[Locked]
    #[Url(as: 'server', except: '')]
    public ?string $nodeUuid = null;

    /** @var array<string, mixed> */
    public array $inspection = [];

    public function mount(): void
    {
        abort_unless(nodesEnabled(), 404);
        $this->authorize('create', Node::class);

        if ($this->nodeUuid !== null) {
            $this->restoreOnboardingNode();

            return;
        }

        $this->fill(NodeOnboarding::connectionDefaults());
        $this->fill(NodeOnboarding::clusterDefaults(currentTeam()->id));
    }

    public function connect(): void
    {
        $this->authorize('create', Node::class);
        try {
            $node = NodeOnboarding::connect(currentTeam(), auth()->user(), $this->only(['name', 'ip', 'user', 'port', 'privateKeyId', 'coolifyUrl']));
        } catch (ValidationException $exception) {
            $this->dispatch('error', $exception->validator->errors()->first());

            throw $exception;
        }
        $this->coolifyUrl = $node->sentinel_url;
        $this->inspection = collect($node->metadata)->except('onboarding')->all();
        $this->nodeUuid = $node->uuid;
        $this->step = 2;
    }

    public function install(): void
    {
        try {
            NodeOnboarding::install($this->onboardingNode(), auth()->user(), $this->only(['clusterMode', 'clusterUuid', 'clusterName']));
        } catch (DomainException $exception) {
            $this->addError($this->clusterMode === 'new' ? 'clusterName' : 'clusterUuid', $exception->getMessage());
            $this->dispatch('error', $exception->getMessage());

            return;
        }
        $this->step = 3;
    }

    public function retry(): void
    {
        NodeOnboarding::retry($this->onboardingNode(), auth()->user());
        $this->step = 3;
    }

    public function refreshStatus(): void
    {
        if ($this->nodeUuid === null) {
            return;
        }
        $node = $this->onboardingNode();
        if (data_get($node->metadata, 'onboarding.status') === 'ready') {
            $this->step = 3;
        }
    }

    public function saveImageStorage(): void
    {
        NodeOnboarding::saveImageStorage($this->onboardingNode(), auth()->user(), $this->imageStorage, $this->imageRepository, $this->imageRegistryCredentialUuid);
        $this->resetErrorBag();
        $this->dispatch('success', 'Image storage saved.');
    }

    public function render(): View
    {
        $node = $this->nodeUuid ? Node::query()->where('team_id', currentTeam()->id)->where('uuid', $this->nodeUuid)->first() : null;

        return view('livewire.node.onboarding', [
            'privateKeys' => NodeOnboarding::privateKeys(),
            'clusters' => NodeOnboarding::clusters(currentTeam()->id),
            'node' => $node,
            'progress' => $node === null ? null : NodeOnboarding::progress($node),
            'registryCredentialOptions' => $node === null ? null : NodeOnboarding::imageStorageCredentials($node, auth()->user()),
        ]);
    }

    private function onboardingNode(): Node
    {
        return Node::query()->where('team_id', currentTeam()->id)->where('uuid', $this->nodeUuid)->firstOrFail();
    }

    private function restoreOnboardingNode(): void
    {
        $node = $this->onboardingNode();
        $this->authorize('view', $node);
        $this->fill(NodeOnboarding::connectionOf($node));
        $this->fill(NodeOnboarding::clusterDefaults($node->team_id, $node));
        $this->inspection = collect($node->metadata ?? [])->except('onboarding')->all();
        $this->step = NodeOnboarding::step($node);
    }
}

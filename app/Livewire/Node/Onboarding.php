<?php

namespace App\Livewire\Node;

use App\Actions\Node\AssignNodeToCluster;
use App\Actions\Node\CreateNodeCluster;
use App\Actions\Node\InspectNodeHost;
use App\Actions\Node\ManageNodeClusterSettings;
use App\Actions\Node\ValidateNodeCallback;
use App\Jobs\OnboardNodeJob;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\PrivateKey;
use App\Models\RegistryCredential;
use App\Models\Server;
use App\Rules\ValidServerIp;
use App\Support\ValidationPatterns;
use Closure;
use DomainException;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Facades\Cache;
use Illuminate\Validation\Rule;
use Illuminate\Validation\ValidationException;
use Illuminate\View\View;
use Livewire\Attributes\Locked;
use Livewire\Attributes\Url;
use Livewire\Component;
use Throwable;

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

        $this->name = generate_random_name();
        $this->coolifyUrl = rtrim(base_url(), '/');
        $this->privateKeyId = PrivateKey::ownedAndOnlySShKeys()->where('id', '!=', 0)->value('id');
        $firstCluster = NodeCluster::query()->where('team_id', currentTeam()->id)->orderBy('name')->first();
        if ($firstCluster === null) {
            $this->clusterMode = 'new';
            $this->clusterName = 'My cluster';
        } else {
            $this->clusterUuid = $firstCluster->uuid;
        }
    }

    public function connect(): void
    {
        $this->authorize('create', Node::class);
        try {
            $validated = $this->validate([
                'name' => ValidationPatterns::nameRules(),
                'ip' => [
                    'required', 'string', new ValidServerIp, Rule::unique('nodes', 'ip')->where('team_id', currentTeam()->id),
                    function (string $attribute, mixed $value, Closure $fail): void {
                        if (Server::query()->where('team_id', currentTeam()->id)->where('ip', $value)->exists()) {
                            $fail('This address belongs to a server of this team. A v4 server cannot be a Node: Docker Engine and its resources would stop working. Move its resources with Move to cluster instead.');
                        }
                    },
                ],
                'user' => ValidationPatterns::serverUsernameRules(),
                'port' => ['required', 'integer', 'between:1,65535'],
                'privateKeyId' => ['required', 'integer'],
                'coolifyUrl' => ['required', 'url', 'starts_with:http://,https://'],
            ]);
        } catch (ValidationException $exception) {
            $this->dispatch('error', $exception->validator->errors()->first());

            throw $exception;
        }
        $privateKey = PrivateKey::ownedAndOnlySShKeys()->whereKey($validated['privateKeyId'])->firstOrFail();
        $callbackUrl = rtrim($validated['coolifyUrl'], '/');
        $this->coolifyUrl = $callbackUrl;
        $node = Node::query()->create([
            'team_id' => currentTeam()->id,
            'private_key_id' => $privateKey->id,
            'name' => $validated['name'],
            'ip' => $validated['ip'],
            'user' => $validated['user'],
            'port' => $validated['port'],
            'sentinel_url' => $callbackUrl,
            'metadata' => ['onboarding' => ['status' => 'inspecting', 'step' => 'connect', 'label' => 'Inspecting server']],
        ]);

        try {
            $this->inspection = InspectNodeHost::run($node);
        } catch (Throwable $exception) {
            $node->delete();
            report($exception);
            $message = 'Coolify could not connect to this server. Check the address, SSH key, user, and port.';
            $this->addError('ip', $message);
            $this->dispatch('error', $message);

            return;
        }

        // Preparing a Node links /run/docker.sock to Podman, which breaks Docker Engine and every v4 resource of the server.
        if (($this->inspection['docker_engine'] ?? false) || ($this->inspection['coolify_v4'] ?? false)) {
            $node->delete();
            $message = ($this->inspection['coolify_v4'] ?? false)
                ? 'This server runs Coolify v4 resources. A v4 server cannot be a Node yet. Move its resources with Move to cluster instead.'
                : 'Docker Engine runs on this server. A Node needs a server without Docker. Use a clean server.';
            $this->addError('ip', $message);
            $this->dispatch('error', $message);

            return;
        }

        try {
            ValidateNodeCallback::run($node, $callbackUrl);
        } catch (Throwable $exception) {
            $node->delete();
            report($exception);
            $message = 'This server could not reach Coolify through the callback URL. Check the URL, protocol, port, DNS, and firewall.';
            $this->addError('coolifyUrl', $message);
            $this->dispatch('error', $message);

            return;
        }

        $node->update(['metadata' => [...$this->inspection, 'onboarding' => ['status' => 'review', 'step' => 'review', 'label' => 'Ready to install']]]);
        $this->nodeUuid = $node->uuid;
        $this->step = 2;
    }

    public function install(): void
    {
        $node = $this->onboardingNode();
        $this->authorize('update', $node);
        abort_unless(data_get($node->metadata, 'onboarding.status') === 'review', 422, 'This server is not waiting for installation.');
        $validated = $this->validate([
            'clusterMode' => ['required', Rule::in(['existing', 'new'])],
            'clusterUuid' => [
                $this->clusterMode === 'existing' ? 'required' : 'nullable',
                'string',
                Rule::exists('node_clusters', 'uuid')->where('team_id', currentTeam()->id),
            ],
            'clusterName' => [$this->clusterMode === 'new' ? 'required' : 'nullable', 'string', 'max:255'],
        ]);

        $createCluster = $validated['clusterMode'] === 'new';
        abort_if($createCluster && $node->node_cluster_id !== null, 422, 'This server already belongs to a cluster.');

        try {
            $cluster = $createCluster
                ? CreateNodeCluster::run(currentTeam(), auth()->user(), $validated['clusterName'])
                : NodeCluster::query()->where('team_id', currentTeam()->id)->where('uuid', $validated['clusterUuid'])->firstOrFail();
            try {
                AssignNodeToCluster::run($cluster, $node);
            } catch (DomainException $exception) {
                if ($createCluster) {
                    $cluster->delete();
                }
                throw $exception;
            }
        } catch (DomainException $exception) {
            $field = $createCluster ? 'clusterName' : 'clusterUuid';
            $this->addError($field, $exception->getMessage());
            $this->dispatch('error', $exception->getMessage());

            return;
        }
        $this->setQueued($node);
        OnboardNodeJob::dispatch($node->id, auth()->id());
        $this->step = 3;
    }

    public function retry(): void
    {
        $node = $this->onboardingNode();
        $this->authorize('update', $node);
        abort_unless(data_get($node->metadata, 'onboarding.status') === 'failed', 422, 'Only a failed installation can be retried.');
        abort_if($node->cluster === null, 422, 'Select a cluster before retrying installation.');
        $this->setQueued($node);
        OnboardNodeJob::dispatch($node->id, auth()->id());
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

    /**
     * Saves where the cluster stores its images. The last step of the onboarding asks once, when the
     * cluster gets its second server. Builds do not wait for it: they stay on the servers by default.
     */
    public function saveImageStorage(): void
    {
        $cluster = $this->onboardingNode()->cluster;
        abort_if($cluster === null, 422, 'This server has no cluster.');
        $this->authorize('update', $cluster);
        $this->resetErrorBag();
        $fields = ['image_storage' => 'imageStorage', 'image_repository' => 'imageRepository', 'image_registry_credential_uuid' => 'imageRegistryCredentialUuid'];
        try {
            ManageNodeClusterSettings::make()->updateImageStorage($cluster, $this->imageStorage, $this->imageRepository, $this->imageRegistryCredentialUuid, auth()->user());
        } catch (ValidationException $exception) {
            foreach ($exception->errors() as $key => $messages) {
                $this->addError($fields[$key] ?? $key, $messages[0]);
            }

            return;
        }
        $this->dispatch('success', 'Image storage saved.');
    }

    public function render(): View
    {
        $privateKeys = PrivateKey::ownedAndOnlySShKeys()->where('id', '!=', 0)->orderBy('name')->get(['id', 'name']);
        $clusters = NodeCluster::query()->where('team_id', currentTeam()->id)->orderBy('name')->get();
        $node = $this->nodeUuid ? Node::query()->where('team_id', currentTeam()->id)->where('uuid', $this->nodeUuid)->first() : null;
        $onboarding = data_get($node?->metadata, 'onboarding', []);
        $cluster = $node?->cluster;
        $needsImageStorageChoice = data_get($onboarding, 'status') === 'ready'
            && $cluster !== null
            && $cluster->needsImageStorageChoice()
            && auth()->user()->can('update', $cluster);
        $registryCredentialOptions = $needsImageStorageChoice ? RegistryCredential::query()
            ->where('team_id', $cluster->team_id)
            ->orderBy('name')
            ->get()
            ->map(fn (RegistryCredential $credential): array => [
                'value' => $credential->uuid,
                'label' => $credential->name,
                'description' => $credential->registry.' · '.$credential->username,
            ])
            ->prepend(['value' => '', 'label' => 'None', 'description' => 'A registry without a login'])
            ->values()
            ->all() : [];

        return view('livewire.node.onboarding', compact('privateKeys', 'clusters', 'node', 'onboarding', 'needsImageStorageChoice', 'registryCredentialOptions'));
    }

    private function onboardingNode(): Node
    {
        return Node::query()->where('team_id', currentTeam()->id)->where('uuid', $this->nodeUuid)->firstOrFail();
    }

    private function setQueued(Node $node): void
    {
        $node->refresh();
        $node->update(['metadata' => [
            ...($node->metadata ?? []),
            'onboarding' => ['status' => 'queued', 'step' => 'queued', 'label' => 'Waiting to start', 'error' => null, 'updated_at' => now()->toIso8601String()],
        ]]);
        Cache::forget($node->cacheKey());
    }

    private function restoreOnboardingNode(): void
    {
        $node = $this->onboardingNode();
        $this->authorize('view', $node);
        $onboardingStatus = data_get($node->metadata, 'onboarding.status');

        $this->name = $node->name;
        $this->ip = $node->ip;
        $this->user = $node->user;
        $this->port = $node->port;
        $this->privateKeyId = $node->private_key_id;
        $this->coolifyUrl = $node->sentinel_url ?? '';
        $this->inspection = collect($node->metadata ?? [])->except('onboarding')->all();

        if ($node->cluster !== null) {
            $this->clusterMode = 'existing';
            $this->clusterUuid = $node->cluster->uuid;
        }

        $this->step = match ($onboardingStatus) {
            'review' => 2,
            'queued', 'running', 'failed', 'ready' => 3,
            default => 1,
        };
    }
}

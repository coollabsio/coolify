<?php

namespace App\Support;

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
use App\Models\Team;
use App\Models\User;
use App\Rules\ValidServerIp;
use Closure;
use DomainException;
use Illuminate\Database\Eloquent\Collection;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\Rule;
use Illuminate\Validation\ValidationException;
use Throwable;

/**
 * The steps of the "Add cluster server" page, for Livewire\Node\Onboarding and Web\Cluster\NodeOnboardingController.
 *
 * A server belongs to the session team until it exists; after that each step uses the team of the server. A
 * ValidationException uses the field names of the Livewire form.
 */
final class NodeOnboarding
{
    /** @var array<string, array{0: string, 1: string}> The title and the description of each installation step. */
    private const STEPS = [
        'preparing' => ['Preparing server', 'Checking the host and packages'],
        'installing' => ['Installing server components', 'Installing Podman and Sentinel'],
        'connecting' => ['Connecting to Coolify', 'Starting the secure control channel'],
        'networking' => ['Configuring network', 'Joining the private cluster mesh'],
        'verifying' => ['Running final checks', 'Checking the server connection'],
    ];

    /** The field names of ManageNodeClusterSettings to the field names of the form. */
    private const IMAGE_STORAGE_FIELDS = [
        'image_storage' => 'imageStorage',
        'image_repository' => 'imageRepository',
        'image_registry_credential_uuid' => 'imageRegistryCredentialUuid',
    ];

    /** @return Collection<int, PrivateKey> The SSH keys of the session team. */
    public static function privateKeys(): Collection
    {
        return PrivateKey::ownedAndOnlySShKeys()->where('id', '!=', 0)->orderBy('name')->get(['id', 'name']);
    }

    /** @return Collection<int, NodeCluster> */
    public static function clusters(int $teamId): Collection
    {
        return NodeCluster::query()->where('team_id', $teamId)->orderBy('name')->get();
    }

    /** @return array{name: string, ip: string, user: string, port: int, privateKeyId: ?int, coolifyUrl: string} */
    public static function connectionDefaults(): array
    {
        return [
            'name' => generate_random_name(),
            'ip' => '',
            'user' => 'root',
            'port' => 22,
            'privateKeyId' => PrivateKey::ownedAndOnlySShKeys()->where('id', '!=', 0)->value('id'),
            'coolifyUrl' => rtrim(base_url(), '/'),
        ];
    }

    /** @return array{name: string, ip: string, user: string, port: int, privateKeyId: ?int, coolifyUrl: string} */
    public static function connectionOf(Node $node): array
    {
        return [
            'name' => $node->name,
            'ip' => $node->ip,
            'user' => $node->user,
            'port' => $node->port,
            'privateKeyId' => $node->private_key_id,
            'coolifyUrl' => $node->sentinel_url ?? '',
        ];
    }

    /**
     * The cluster of the server, else the first cluster of the team, else a new cluster.
     *
     * @return array{clusterMode: 'existing'|'new', clusterUuid: string, clusterName: string}
     */
    public static function clusterDefaults(int $teamId, ?Node $node = null): array
    {
        $cluster = $node?->cluster ?? NodeCluster::query()->where('team_id', $teamId)->orderBy('name')->first();

        return $cluster === null
            ? ['clusterMode' => 'new', 'clusterUuid' => '', 'clusterName' => 'My cluster']
            : ['clusterMode' => 'existing', 'clusterUuid' => $cluster->uuid, 'clusterName' => ''];
    }

    /** The step that the page shows for a server that exists. */
    public static function step(Node $node): int
    {
        return match (data_get($node->metadata, 'onboarding.status')) {
            'review' => 2,
            'queued', 'running', 'failed', 'ready' => 3,
            default => 1,
        };
    }

    /**
     * Step 1: checks the SSH connection, the host, and the callback URL, and creates the server.
     *
     * @param  array<string, mixed>  $input
     *
     * @throws ValidationException
     */
    public static function connect(Team $team, User $user, array $input): Node
    {
        Gate::forUser($user)->authorize('create', Node::class);
        $validated = Validator::make($input, [
            'name' => ValidationPatterns::nameRules(),
            'ip' => [
                'required', 'string', new ValidServerIp, Rule::unique('nodes', 'ip')->where('team_id', $team->id),
                function (string $attribute, mixed $value, Closure $fail) use ($team): void {
                    if (Server::query()->where('team_id', $team->id)->where('ip', $value)->exists()) {
                        $fail('This address belongs to a server of this team. A v4 server cannot be a Node: Docker Engine and its resources would stop working. Move its resources with Move to cluster instead.');
                    }
                },
            ],
            'user' => ValidationPatterns::serverUsernameRules(),
            'port' => ['required', 'integer', 'between:1,65535'],
            'privateKeyId' => ['required', 'integer'],
            'coolifyUrl' => ['required', 'url', 'starts_with:http://,https://'],
        ])->validate();
        $privateKey = PrivateKey::ownedAndOnlySShKeys()->whereKey($validated['privateKeyId'])->firstOrFail();
        $callbackUrl = rtrim($validated['coolifyUrl'], '/');
        $node = Node::query()->create([
            'team_id' => $team->id,
            'private_key_id' => $privateKey->id,
            'name' => $validated['name'],
            'ip' => $validated['ip'],
            'user' => $validated['user'],
            'port' => $validated['port'],
            'sentinel_url' => $callbackUrl,
            'metadata' => ['onboarding' => ['status' => 'inspecting', 'step' => 'connect', 'label' => 'Inspecting server']],
        ]);

        try {
            $inspection = InspectNodeHost::run($node);
        } catch (Throwable $exception) {
            $node->delete();
            report($exception);
            throw ValidationException::withMessages(['ip' => 'Coolify could not connect to this server. Check the address, SSH key, user, and port.']);
        }

        // Preparing a Node links /run/docker.sock to Podman, which breaks Docker Engine and every v4 resource of the server.
        if (($inspection['docker_engine'] ?? false) || ($inspection['coolify_v4'] ?? false)) {
            $node->delete();
            throw ValidationException::withMessages(['ip' => ($inspection['coolify_v4'] ?? false)
                ? 'This server runs Coolify v4 resources. A v4 server cannot be a Node yet. Move its resources with Move to cluster instead.'
                : 'Docker Engine runs on this server. A Node needs a server without Docker. Use a clean server.']);
        }

        try {
            ValidateNodeCallback::run($node, $callbackUrl);
        } catch (Throwable $exception) {
            $node->delete();
            report($exception);
            throw ValidationException::withMessages(['coolifyUrl' => 'This server could not reach Coolify through the callback URL. Check the URL, protocol, port, DNS, and firewall.']);
        }

        $node->update(['metadata' => [...$inspection, 'onboarding' => ['status' => 'review', 'step' => 'review', 'label' => 'Ready to install']]]);

        return $node;
    }

    /**
     * Step 2: puts the server in a cluster and queues the installation.
     *
     * @param  array{clusterMode?: mixed, clusterUuid?: mixed, clusterName?: mixed}  $input
     *
     * @throws ValidationException
     * @throws DomainException When the cluster refuses the server.
     */
    public static function install(Node $node, User $user, array $input): void
    {
        Gate::forUser($user)->authorize('update', $node);
        abort_unless(data_get($node->metadata, 'onboarding.status') === 'review', 422, 'This server is not waiting for installation.');
        $createCluster = ($input['clusterMode'] ?? null) === 'new';
        $validated = Validator::make($input, [
            'clusterMode' => ['required', Rule::in(['existing', 'new'])],
            'clusterUuid' => [
                $createCluster ? 'nullable' : 'required',
                'string',
                Rule::exists('node_clusters', 'uuid')->where('team_id', $node->team_id),
            ],
            'clusterName' => [$createCluster ? 'required' : 'nullable', 'string', 'max:255'],
        ])->validate();
        abort_if($createCluster && $node->node_cluster_id !== null, 422, 'This server already belongs to a cluster.');

        $cluster = $createCluster
            ? CreateNodeCluster::run($node->team, $user, $validated['clusterName'])
            : NodeCluster::query()->where('team_id', $node->team_id)->where('uuid', $validated['clusterUuid'])->firstOrFail();
        try {
            AssignNodeToCluster::run($cluster, $node);
        } catch (DomainException $exception) {
            if ($createCluster) {
                $cluster->delete();
            }
            throw $exception;
        }
        self::queueInstallation($node, $user);
    }

    public static function retry(Node $node, User $user): void
    {
        Gate::forUser($user)->authorize('update', $node);
        abort_unless(data_get($node->metadata, 'onboarding.status') === 'failed', 422, 'Only a failed installation can be retried.');
        abort_if($node->cluster === null, 422, 'Select a cluster before retrying installation.');
        self::queueInstallation($node, $user);
    }

    /**
     * Saves where the cluster stores its images. The last step of the onboarding asks once, when the
     * cluster gets its second server. Builds do not wait for it: they stay on the servers by default.
     *
     * @throws ValidationException
     */
    public static function saveImageStorage(Node $node, User $user, string $storage, ?string $repository, ?string $credentialUuid): void
    {
        $cluster = $node->cluster;
        abort_if($cluster === null, 422, 'This server has no cluster.');
        Gate::forUser($user)->authorize('update', $cluster);
        try {
            ManageNodeClusterSettings::make()->updateImageStorage($cluster, $storage, $repository, $credentialUuid, $user);
        } catch (ValidationException $exception) {
            throw ValidationException::withMessages(collect($exception->errors())
                ->mapWithKeys(fn (array $messages, string $field): array => [self::IMAGE_STORAGE_FIELDS[$field] ?? $field => $messages[0]])
                ->all());
        }
    }

    /**
     * The registry credentials for the image storage form, or null when the page does not show the form.
     *
     * @return list<array{value: string, label: string, description: string}>|null
     */
    public static function imageStorageCredentials(Node $node, User $user): ?array
    {
        $cluster = $node->cluster;
        if (data_get($node->metadata, 'onboarding.status') !== 'ready' || $cluster === null
            || ! $cluster->needsImageStorageChoice() || ! $user->can('update', $cluster)) {
            return null;
        }

        return RegistryCredential::query()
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
            ->all();
    }

    /**
     * The host details that step 2 shows, by label.
     *
     * @param  array<string, mixed>  $inspection
     * @return array<string, string>
     */
    public static function hostDetails(array $inspection): array
    {
        return array_map(fn (mixed $value): string => (string) $value, [
            'Hostname' => data_get($inspection, 'hostname', 'Unknown'),
            'Operating system' => data_get($inspection, 'os', 'Unknown'),
            'Architecture' => data_get($inspection, 'arch', 'Unknown'),
            'CPU cores' => data_get($inspection, 'cpus', 'Unknown'),
            'Package manager' => data_get($inspection, 'package_manager', 'Unknown'),
            'Podman' => data_get($inspection, 'podman_installed') ? 'Installed' : 'Will be installed',
        ]);
    }

    /**
     * Step 3: the state of the installation.
     *
     * @return array{status: string, title: string, message: string, steps: list<array{title: string, description: string, status: 'success'|'error'|'running'|'pending'}>, failure: array{error: ?string, details: array<string, string>, output: string}|null}
     */
    public static function progress(Node $node): array
    {
        $onboarding = data_get($node->metadata, 'onboarding', []);
        $status = data_get($onboarding, 'status', 'queued');
        $currentStep = data_get($onboarding, 'step', 'queued');
        if ($status === 'queued' || $currentStep === 'queued') {
            $currentStep = 'preparing';
        }
        $keys = array_keys(self::STEPS);
        $currentIndex = array_search($currentStep, $keys, true);
        $steps = [];
        foreach (self::STEPS as $key => [$title, $description]) {
            $steps[] = ['title' => $title, 'description' => $description, 'status' => match (true) {
                $status === 'ready', $currentIndex !== false && array_search($key, $keys, true) < $currentIndex => 'success',
                $key !== $currentStep => 'pending',
                $status === 'failed' => 'error',
                default => 'running',
            }];
        }

        return [
            'status' => $status,
            'title' => match ($status) {
                'ready' => 'Your server is ready',
                'failed' => 'Installation needs attention',
                default => 'Installing your server',
            },
            'message' => match ($status) {
                'ready' => $node->name.' is connected to '.$node->cluster?->name.'.',
                'failed' => 'Installation stopped at the highlighted step. Review the details and retry.',
                default => 'You can leave this page. Installation continues in the background.',
            },
            'steps' => $steps,
            'failure' => $status !== 'failed' ? null : [
                'error' => data_get($onboarding, 'error'),
                'details' => [
                    'Failed step' => self::STEPS[$currentStep][0] ?? str($currentStep)->replace('_', ' ')->title()->toString(),
                    'Server' => $node->name.' ('.$node->ip.')',
                    'Operating system' => (string) data_get($node->metadata, 'os', 'Unknown'),
                    'Last update' => (string) data_get($onboarding, 'updated_at', 'Unknown'),
                ],
                'output' => (string) data_get($onboarding, 'technical_error', 'No technical error output was recorded.'),
            ],
        ];
    }

    private static function queueInstallation(Node $node, User $user): void
    {
        $node->refresh();
        $node->update(['metadata' => [
            ...($node->metadata ?? []),
            'onboarding' => ['status' => 'queued', 'step' => 'queued', 'label' => 'Waiting to start', 'error' => null, 'updated_at' => now()->toIso8601String()],
        ]]);
        Cache::forget($node->cacheKey());
        OnboardNodeJob::dispatch($node->id, $user->id);
    }
}

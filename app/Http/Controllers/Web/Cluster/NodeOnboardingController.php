<?php

namespace App\Http\Controllers\Web\Cluster;

use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Models\PrivateKey;
use App\Models\User;
use App\Support\NodeOnboarding;
use DomainException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the "Add cluster server" page (Livewire\Node\Onboarding). `?server=` holds the uuid of
 * the server that is being added, so a reload continues at its step.
 */
class NodeOnboardingController extends Controller
{
    use FindsClusterRecords;

    public function show(Request $request): Response
    {
        abort_unless(nodesEnabled(), 404);
        $nodeUuid = $request->query('server');
        $node = is_string($nodeUuid) && $nodeUuid !== '' ? $this->findNode($request, $nodeUuid) : null;
        // The poll of the installation belongs to the server, not to the session team, which can change in another tab.
        if ($node !== null && $request->hasHeader('X-Inertia-Partial-Component')) {
            $this->authorize('update', $node);
        } else {
            $this->authorize('create', Node::class);
        }
        $step = $node === null ? 1 : NodeOnboarding::step($node);
        $teamId = $node->team_id ?? currentTeam()->id;

        return Inertia::render('Node/Onboarding', [
            'title' => 'Add cluster server | Coolify',
            'step' => $step,
            'connection' => $step !== 1 ? null : fn () => [
                'form' => $node === null ? NodeOnboarding::connectionDefaults() : NodeOnboarding::connectionOf($node),
                'privateKeys' => NodeOnboarding::privateKeys()
                    ->map(fn (PrivateKey $privateKey): array => ['value' => $privateKey->id, 'label' => $privateKey->name])->values()->all(),
            ],
            'review' => $step !== 2 ? null : fn () => [
                'form' => NodeOnboarding::clusterDefaults($teamId, $node),
                'clusters' => NodeOnboarding::clusters($teamId)
                    ->map(fn (NodeCluster $cluster): array => ['value' => $cluster->uuid, 'label' => $cluster->name])->values()->all(),
                'hostDetails' => NodeOnboarding::hostDetails($node->metadata ?? []),
            ],
            'installation' => $step !== 3 ? null : fn () => $this->installation($node, $request->user()),
            'urls' => [
                'servers' => route('server.index', absolute: false),
                'privateKeys' => route('security.private-key.index', absolute: false),
                'projects' => route('project.index', absolute: false),
                'connect' => route('node.onboarding.connect', absolute: false),
                'node' => $node === null ? null : [
                    'show' => route('node.show', ['node_uuid' => $node->uuid], absolute: false),
                    'install' => route('node.onboarding.install', ['node_uuid' => $node->uuid], absolute: false),
                    'retry' => route('node.onboarding.retry', ['node_uuid' => $node->uuid], absolute: false),
                    'imageStorage' => route('node.onboarding.image-storage', ['node_uuid' => $node->uuid], absolute: false),
                ],
            ],
        ]);
    }

    /** Livewire\Node\Onboarding::connect(). */
    public function connect(Request $request): JsonResponse
    {
        abort_unless(nodesEnabled(), 404);
        $this->authorize('create', Node::class);
        try {
            $node = NodeOnboarding::connect(currentTeam(), $request->user(), $request->only(['name', 'ip', 'user', 'port', 'privateKeyId', 'coolifyUrl']));
        } catch (ValidationException $exception) {
            return $this->refused($exception->errors(), $exception->validator->errors()->first());
        }

        return response()->json(['redirect' => route('node.onboarding', ['server' => $node->uuid], absolute: false)]);
    }

    /** Livewire\Node\Onboarding::install(). */
    public function install(Request $request, string $node_uuid): JsonResponse
    {
        abort_unless(nodesEnabled(), 404);
        $node = $this->findNode($request, $node_uuid);
        try {
            NodeOnboarding::install($node, $request->user(), $request->only(['clusterMode', 'clusterUuid', 'clusterName']));
        } catch (DomainException $exception) {
            $field = $request->input('clusterMode') === 'new' ? 'clusterName' : 'clusterUuid';

            return $this->refused([$field => [$exception->getMessage()]], $exception->getMessage());
        }

        return SectionResponse::toasts([]);
    }

    /** Livewire\Node\Onboarding::retry(). */
    public function retry(Request $request, string $node_uuid): JsonResponse
    {
        abort_unless(nodesEnabled(), 404);
        NodeOnboarding::retry($this->findNode($request, $node_uuid), $request->user());

        return SectionResponse::toasts([]);
    }

    /** Livewire\Node\Onboarding::saveImageStorage(). */
    public function saveImageStorage(Request $request, string $node_uuid): JsonResponse
    {
        abort_unless(nodesEnabled(), 404);
        $node = $this->findNode($request, $node_uuid);
        $input = $request->validate([
            'imageStorage' => ['required', 'string'],
            'imageRepository' => ['nullable', 'string'],
            'imageRegistryCredentialUuid' => ['nullable', 'string'],
        ]);
        NodeOnboarding::saveImageStorage($node, $request->user(), $input['imageStorage'], $input['imageRepository'] ?? '', $input['imageRegistryCredentialUuid'] ?? '');

        return SectionResponse::success('Image storage saved.');
    }

    /** @return array<string, mixed> */
    private function installation(Node $node, User $user): array
    {
        $credentials = NodeOnboarding::imageStorageCredentials($node, $user);

        return [
            ...NodeOnboarding::progress($node),
            'imageStorage' => $credentials === null ? null : [
                'clusterName' => $node->cluster->name,
                'credentials' => $credentials,
                'laterUrl' => route('node-cluster.advanced', ['cluster_uuid' => $node->cluster->uuid], absolute: false).'#node-cluster-image-storage-section',
            ],
        ];
    }

    /**
     * The errors by field, and the toast that Livewire also shows.
     *
     * @param  array<string, list<string>>  $errors
     */
    private function refused(array $errors, string $message): JsonResponse
    {
        return SectionResponse::toasts([['error', 'Error', e($message)]], ['errors' => $errors], 422);
    }
}

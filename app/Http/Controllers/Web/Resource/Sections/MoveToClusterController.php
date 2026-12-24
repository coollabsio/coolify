<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Enums\DomainDnsStatus;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Models\ClusterMove;
use App\Models\NodeCluster;
use App\Models\User;
use App\Services\ClusterMove\ClusterMoveForward;
use App\Support\MoveToClusterForm;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Illuminate\Validation\ValidationException;
use Throwable;

/**
 * The Move to cluster card of Resource operations (Livewire Project\Shared\MoveToCluster) for applications, databases,
 * and services: components/resource/MoveToCluster.svelte. ResourceOperationsSection adds its props and its routes.
 */
class MoveToClusterController extends Controller
{
    /**
     * Null when the card does not show: Nodes are off, the resource cannot move, or the user cannot update it.
     *
     * @param  'application'|'database'|'service'  $type
     * @param  array<string, mixed>  $parameters
     * @return array<string, mixed>|null
     */
    public static function props(Model $resource, User $user, string $type, array $parameters): ?array
    {
        if (! MoveToClusterForm::isAvailable($resource) || ! Gate::forUser($user)->allows('update', $resource)) {
            return null;
        }
        $form = new MoveToClusterForm($resource, $user);
        $url = fn (string $name): string => route("project.{$type}.resource-operations.cluster.{$name}", $parameters, absolute: false);

        return [
            'move' => self::moveView($form),
            'environmentId' => (string) $resource->environment_id,
            'clusters' => $form->clusters()->map(fn (NodeCluster $cluster): array => [
                'value' => (string) $cluster->id,
                'label' => $cluster->name,
                'nodes' => $form->nodeOptions($cluster),
            ])->values()->all(),
            'environmentOptions' => $form->environmentOptions(),
            'maxKeepDays' => ClusterMove::MAX_KEEP_DAYS,
            'urls' => [
                'check' => $url('check'),
                'move' => $url('move'),
                'moveBack' => $url('move-back'),
                'stopForwarding' => $url('stop-forwarding'),
                'status' => route('resource.cluster-move.status', ['type' => $type, 'uuid' => $resource->uuid], absolute: false),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        Route::post('/resource-operations/cluster/check', [self::class, 'check'])->name("project.{$type}.resource-operations.cluster.check")->middleware('nodes.enabled');
        Route::post('/resource-operations/cluster/move', [self::class, 'move'])->name("project.{$type}.resource-operations.cluster.move")->middleware('nodes.enabled');
        Route::post('/resource-operations/cluster/move-back', [self::class, 'moveBack'])->name("project.{$type}.resource-operations.cluster.move-back")->middleware('nodes.enabled');
        Route::post('/resource-operations/cluster/stop-forwarding', [self::class, 'stopForwarding'])->name("project.{$type}.resource-operations.cluster.stop-forwarding")->middleware('nodes.enabled');
    }

    /**
     * Livewire check(): the reasons why the resource cannot move, or the DNS of its domains when it can.
     */
    public function check(Request $request): JsonResponse
    {
        $form = $this->form($request);
        $selection = $this->selection($request);

        return $this->attempt(function () use ($form, $selection): JsonResponse {
            $result = $form->check(...$selection);
            $cluster = $result['reasons'] === [] ? $form->clusters()->firstWhere('id', (int) $selection['clusterId']) : null;
            $dns = $form->domainDns($cluster);

            return SectionResponse::toasts([], ['check' => [
                ...$result,
                ...$dns,
                'domainDns' => array_map(fn (array $domain): array => [
                    'hostname' => $domain['hostname'],
                    'status' => $domain['status']->value,
                    'label' => $domain['status']->label($domain['provider']),
                    'badgeType' => $domain['status']->badgeType(),
                    'provider' => $domain['provider'],
                ], $dns['domainDns']),
                'hasAutomaticOff' => collect($dns['domainDns'])->contains(fn (array $domain): bool => $domain['status'] === DomainDnsStatus::AutomaticOff),
                'ingressAddresses' => array_map(fn (string $address): array => ['type' => dnsRecordTypeForIp($address), 'address' => $address], $dns['ingressAddresses']),
            ]]);
        });
    }

    /**
     * Livewire move(): `reasons` when a check fails now.
     */
    public function move(Request $request): JsonResponse
    {
        $form = $this->form($request);
        $selection = $this->selection($request);

        return $this->attempt(function () use ($form, $selection): JsonResponse {
            try {
                $form->move(...$selection);
            } catch (ValidationException $exception) {
                return SectionResponse::toasts([], ['reasons' => MoveToClusterForm::reasons($exception)]);
            }

            return SectionResponse::success('The move started.');
        });
    }

    /**
     * Livewire moveBack().
     */
    public function moveBack(Request $request): JsonResponse
    {
        $form = $this->form($request);

        return $this->attempt(function () use ($form): JsonResponse {
            $form->moveBack();

            return SectionResponse::success('The v4 resource starts again.');
        });
    }

    /**
     * Livewire stopForwarding().
     */
    public function stopForwarding(Request $request): JsonResponse
    {
        $form = $this->form($request);

        return $this->attempt(function () use ($form): JsonResponse {
            $form->stopForwarding();

            return SectionResponse::success('The v4 proxy no longer forwards the domains.');
        });
    }

    /**
     * The poll of a running move (wire:poll.3s). Not under project/{project_uuid}: SwitchToResourceTeam must not switch
     * the session team on a poll.
     */
    public function status(Request $request, string $type, string $uuid): JsonResponse
    {
        $resource = ConfigurationResource::fromUuid($type, $uuid, $request->user())->resource;
        $this->authorize('update', $resource);
        abort_unless(MoveToClusterForm::isAvailable($resource), 404);

        return response()->json(['move' => self::moveView(new MoveToClusterForm($resource, $request->user()))]);
    }

    /**
     * What the card shows of the latest move. A move that went back or was purged shows the form, like no move.
     *
     * @return array<string, mixed>|null
     */
    private static function moveView(MoveToClusterForm $form): ?array
    {
        $move = $form->latestMove();
        if ($move === null || ! in_array($move->status, [ClusterMove::RUNNING, ClusterMove::COMPLETED, ClusterMove::FAILED], true)) {
            return null;
        }
        $target = $move->stack ?? $move->workload;
        $parameters = ['project_uuid' => $target?->project?->uuid, 'environment_uuid' => $target?->environment?->uuid];

        return [
            'id' => $move->id,
            'status' => $move->status,
            'step' => (string) str((string) $move->step)->replace('_', ' '),
            'error' => $move->error,
            'log' => (string) $move->log,
            'lostSettings' => $move->lost_settings ?? [],
            'target' => $target === null ? null : [
                'isStack' => $move->stack !== null,
                'name' => $target->name,
                'url' => $move->stack !== null
                    ? route('project.cluster-stack.show', [...$parameters, 'stack_uuid' => $target->uuid], absolute: false)
                    : route('project.cluster-application.show', [...$parameters, 'workload_uuid' => $target->uuid], absolute: false),
            ],
            'deletesOn' => $move->deletesAt()?->toDateString(),
            'deletesIn' => $move->deletesAt()?->diffForHumans(),
            'forward' => $move->hasActiveForward() ? [
                'minimumHours' => ClusterMoveForward::MINIMUM_HOURS,
                'deletesAfterStop' => $move->purge_after?->isPast() ? 'within the next hour.' : 'on '.$move->purge_after?->toDateString().'.',
            ] : null,
            'missingDns' => collect($form->completedDns($move)['hostnames'] ?? [])
                ->filter(fn (array $hostname): bool => $hostname['missing'] !== [])
                ->map(fn (array $hostname): array => ['hostname' => $hostname['hostname'], 'missing' => array_values($hostname['missing'])])
                ->values()->all(),
            'canMoveBack' => $move->canMoveBack(),
        ];
    }

    private function form(Request $request): MoveToClusterForm
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $resource);
        abort_unless(MoveToClusterForm::isAvailable($resource), 404);

        return new MoveToClusterForm($resource, $request->user());
    }

    /**
     * The form looks the IDs up in the team of the resource.
     *
     * @return array{clusterId: ?string, environmentId: ?string, nodeId: ?string}
     */
    private function selection(Request $request): array
    {
        $values = $request->validate(['clusterId' => ['nullable', 'string'], 'environmentId' => ['nullable', 'string'], 'nodeId' => ['nullable', 'string']]);

        return ['clusterId' => $values['clusterId'] ?? null, 'environmentId' => $values['environmentId'] ?? null, 'nodeId' => $values['nodeId'] ?? null];
    }

    /**
     * handleError(): an exception, also a denied authorization inside the action, is an error toast.
     *
     * @param  callable(): JsonResponse  $operation
     */
    private function attempt(callable $operation): JsonResponse
    {
        try {
            return $operation();
        } catch (Throwable $exception) {
            return SectionResponse::error(e($exception->getMessage()));
        }
    }
}

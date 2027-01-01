<?php

namespace App\Http\Controllers\Web\Cluster;

use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Support\ClusterPageActions;
use App\Support\ClusterPageData;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;

/**
 * The actions of the Svelte cluster pages (the methods of Livewire\NodeCluster\Show). ClusterPageActions checks the
 * policies and the input. The answers are for components/resource/section.ts sectionRequest(): toasts, or 422 with the
 * errors of the form fields.
 */
class ClusterActionController extends Controller
{
    use FindsClusterRecords;

    public function saveSettings(Request $request, string $cluster_uuid): JsonResponse
    {
        return $this->answer($this->actions($request, $cluster_uuid)->saveSettings([
            ...$this->text($request, ['name', 'description', 'cidr', 'wireguardInterface']),
            'wireguardPort' => $this->number($request, 'wireguardPort'),
        ]));
    }

    public function savePressurePolicy(Request $request, string $cluster_uuid): JsonResponse
    {
        return $this->answer($this->actions($request, $cluster_uuid)->savePressurePolicy(
            collect(['cpuPressureThreshold', 'memoryPressureThreshold', 'diskPressureThreshold', 'resourceStaleAfterMinutes'])
                ->mapWithKeys(fn (string $field): array => [$field => $this->number($request, $field)])
                ->all(),
        ));
    }

    public function saveFailover(Request $request, string $cluster_uuid): JsonResponse
    {
        return $this->answer($this->actions($request, $cluster_uuid)->saveFailover([
            'failoverDelaySeconds' => $this->number($request, 'failoverDelaySeconds'),
            'isFailoverPaused' => $request->boolean('isFailoverPaused'),
        ]));
    }

    public function saveImageStorage(Request $request, string $cluster_uuid): JsonResponse
    {
        return $this->answer($this->actions($request, $cluster_uuid)->saveImageStorage(
            $this->text($request, ['imageStorage', 'imageRepository', 'imageRegistryCredentialUuid']),
        ));
    }

    public function reconcileNetwork(Request $request, string $cluster_uuid): JsonResponse
    {
        return $this->answer($this->actions($request, $cluster_uuid)->reconcileNetwork());
    }

    public function repairNetwork(Request $request, string $cluster_uuid): JsonResponse
    {
        return $this->answer($this->actions($request, $cluster_uuid)->repairNetwork());
    }

    public function upgradeSentinel(Request $request, string $cluster_uuid): JsonResponse
    {
        $toast = $this->actions($request, $cluster_uuid)->upgradeSentinel();

        return $this->answer($toast, ['queued' => $toast[0] === 'success']);
    }

    public function rotateIngressTlsKey(Request $request, string $cluster_uuid): JsonResponse
    {
        return $this->answer($this->actions($request, $cluster_uuid)->rotateIngressTlsKey());
    }

    public function assignNode(Request $request, string $cluster_uuid): JsonResponse
    {
        $toast = $this->actions($request, $cluster_uuid)->assignNode($this->text($request, ['nodeUuid'])['nodeUuid']);

        return $this->answer($toast, ['assigned' => $toast[0] === 'success']);
    }

    public function setIngress(Request $request, string $cluster_uuid, string $node_uuid): JsonResponse
    {
        return $this->answer($this->actions($request, $cluster_uuid)->setIngress($node_uuid, $this->enabled($request)));
    }

    public function setBuilder(Request $request, string $cluster_uuid, string $node_uuid): JsonResponse
    {
        return $this->answer($this->actions($request, $cluster_uuid)->setBuilder($node_uuid, $this->enabled($request)));
    }

    public function makeTlsIssuer(Request $request, string $cluster_uuid, string $node_uuid): JsonResponse
    {
        return $this->answer($this->actions($request, $cluster_uuid)->makeTlsIssuer($node_uuid));
    }

    /** The "Add application rule" form. */
    public function addFirewallRule(Request $request, string $cluster_uuid): JsonResponse
    {
        $result = $this->actions($request, $cluster_uuid)->addFirewallRule([
            ...$this->text($request, ['firewallSourceUuid', 'firewallDestinationUuid', 'firewallProtocol']),
            'firewallPort' => $this->number($request, 'firewallPort'),
        ]);

        return $this->firewallAnswer($request, $cluster_uuid, $result);
    }

    /** The connection editor of the traffic map. */
    public function createFirewallRule(Request $request, string $cluster_uuid): JsonResponse
    {
        ['sourceType' => $sourceType, 'sourceUuid' => $sourceUuid, 'destinationUuid' => $destinationUuid, 'protocol' => $protocol]
            = $this->text($request, ['sourceType', 'sourceUuid', 'destinationUuid', 'protocol']);
        $result = $this->actions($request, $cluster_uuid)
            ->createFirewallRule((string) $sourceType, (string) $sourceUuid, (string) $destinationUuid, (string) $protocol, $request->integer('port'));

        return $this->firewallAnswer($request, $cluster_uuid, $result);
    }

    public function removeFirewallRule(Request $request, string $cluster_uuid, string $rule_uuid): JsonResponse
    {
        $toast = $this->actions($request, $cluster_uuid)->removeFirewallRule($rule_uuid);

        return $this->answer($toast, ['canvasRules' => $this->canvasRules($request, $cluster_uuid)]);
    }

    /** Answers in the contract of components/ui/ModalConfirmation.svelte, like ServerDangerController::destroy(). */
    public function destroy(Request $request, string $cluster_uuid): JsonResponse
    {
        $cluster = $this->findCluster($request, $cluster_uuid);
        $this->authorize('delete', $cluster);
        ensurePasswordConfirmation($request->input('password'));
        $error = (new ClusterPageActions($cluster, $request->user()))->delete();

        return response()->json($error === null
            ? ['redirect' => route('server.index', absolute: false)]
            : ['toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($error)]]);
    }

    private function actions(Request $request, string $clusterUuid): ClusterPageActions
    {
        return new ClusterPageActions($this->findCluster($request, $clusterUuid), $request->user());
    }

    /**
     * @param  array{0: 'success'|'error'|'info', 1: string}  $toast  [type, plain text]
     * @param  array<string, mixed>  $data
     */
    private function answer(array $toast, array $data = []): JsonResponse
    {
        return SectionResponse::toasts([[$toast[0], ucfirst($toast[0]), e($toast[1])]], $data);
    }

    /**
     * The traffic map does not follow the page props (Livewire: wire:ignore), so it gets the new rules with the answer.
     *
     * @param  array{toast: array{0: 'success'|'error'|'info', 1: string}, created: bool, rule: array<string, mixed>}  $result
     */
    private function firewallAnswer(Request $request, string $clusterUuid, array $result): JsonResponse
    {
        return $this->answer($result['toast'], [
            'rule' => $result['rule'],
            'canvasRules' => $result['created'] ? $this->canvasRules($request, $clusterUuid) : null,
        ]);
    }

    /** @return list<array<string, mixed>> */
    private function canvasRules(Request $request, string $clusterUuid): array
    {
        return (new ClusterPageData($this->findCluster($request, $clusterUuid), $request->user()))->firewallCanvasRules();
    }

    /**
     * @param  list<string>  $fields
     * @return array<string, string|null>
     */
    private function text(Request $request, array $fields): array
    {
        return collect($fields)
            ->mapWithKeys(fn (string $field): array => [$field => is_scalar($request->input($field)) ? (string) $request->input($field) : null])
            ->all();
    }

    /** An integer as an integer, so that a locked network setting equals the saved one. The rules refuse any other input. */
    private function number(Request $request, string $field): int|string|null
    {
        $value = $request->input($field);

        return filter_var($value, FILTER_VALIDATE_INT, FILTER_NULL_ON_FAILURE) ?? (is_scalar($value) ? (string) $value : null);
    }

    private function enabled(Request $request): bool
    {
        return (bool) $request->validate(['enabled' => ['required', 'boolean']])['enabled'];
    }
}

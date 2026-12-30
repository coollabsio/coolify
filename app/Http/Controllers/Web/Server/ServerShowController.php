<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\Server\ChangeServerRole;
use App\Actions\Server\LinkServerCloudProvider;
use App\Actions\Server\RefreshServerProviderStatus;
use App\Actions\Server\RunServerValidationStep;
use App\Actions\Server\ServerSettingsRejected;
use App\Actions\Server\UpdateServerGeneralSettings;
use App\Enums\ServerRole;
use App\Events\ServerReachabilityChanged;
use App\Http\Controllers\Controller;
use App\Models\Server;
use App\Models\Team;
use App\Services\ServerTransfer\ServerTransferClaimer;
use App\Support\HtmlSegments;
use App\Support\ServerLayout;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Str;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the General page of a server (Livewire\Server\Show) and of its "Validate and
 * configure" dialog (Livewire\Server\ValidateAndInstall).
 *
 * The actions answer JSON: `toasts` is a list of [type, title or null, description] like the Livewire `dispatch()`
 * calls (title null = "Success"/"Error"/"Info"). The form keeps the values the user typed. Like the Livewire page,
 * which keeps the server it mounted, an action looks the server up in the teams of the user (404 for another team)
 * and checks the policy of the Livewire method.
 */
class ServerShowController extends Controller
{
    /** Livewire ValidateAndInstall::$uptime is #[Locked]: the later steps run only after a passed connection step. */
    private const VALIDATION_TTL_SECONDS = 900;

    public function show(Request $request, string $server_uuid): Response|RedirectResponse
    {
        // Livewire mount(): handleError() turns a missing server into a 404.
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $user = $request->user();
        $canUpdate = $user->can('update', $server);
        $provider = RefreshServerProviderStatus::provider($server);
        $providerStatus = match ($provider) {
            'hetzner' => $server->hetzner_server_status,
            'digitalocean' => $server->digitalocean_droplet_status,
            'vultr' => $server->vultr_instance_status,
            'hostinger' => $server->hostinger_virtual_machine_status,
            default => null,
        };
        $metadata = $server->server_metadata;
        $gpus = $metadata ? $server->detectedGpus() : null;
        $transferredAt = data_get($metadata, 'transfer.transferred_at');
        $parameters = ['server_uuid' => $server->uuid];
        $layout = ServerLayout::props($server, $request);

        return Inertia::render('Server/Show', [
            'title' => Str::limit((string) $server->name, 24).' | Server | Coolify',
            ...$layout,
            'canUpdate' => $canUpdate,
            'form' => UpdateServerGeneralSettings::values($server),
            'serverRole' => $server->settings->effectiveServerRole()->value,
            'isSwarmWorker' => (bool) $server->settings->is_swarm_worker,
            'isValidating' => (bool) ($server->is_validating ?? false),
            'dockerMinimumVersion' => (string) str(config('constants.docker.minimum_required_version'))->before('.'),
            'timezones' => collect(timezone_identifiers_list())->sort()->values()->all(),
            'server' => [
                'uuid' => $server->uuid,
                'name' => $server->name,
                'isLocalhost' => $server->isLocalhost(),
                'isFunctional' => $server->isFunctional(),
                'isTransferredAway' => $server->isTransferredAway(),
                'canRestoreIp' => $canUpdate && $server->restorablePreviousIp() !== null,
                'canBeValidated' => $server->canBeValidated(),
                'forceDisabledCloud' => $server->isForceDisabled() && isCloud(),
                'canBeReEnabled' => $server->canBeReEnabled(),
                // The channel of TransferFinishChanged (Livewire TransferFinish listens on the server team).
                'teamId' => $server->team_id,
                'hostKeyPending' => filled($server->settings->ssh_host_key_pending),
                'hasMetadata' => (bool) $metadata,
                'details' => $metadata ? [
                    ['label' => 'Operating system', 'value' => (string) ($metadata['os'] ?? 'N/A')],
                    ['label' => 'Architecture', 'value' => (string) ($metadata['arch'] ?? 'N/A')],
                    ['label' => 'Kernel', 'value' => (string) ($metadata['kernel'] ?? 'N/A')],
                    ['label' => 'CPU cores', 'value' => (string) ($metadata['cpus'] ?? 'N/A')],
                    ['label' => 'Memory', 'value' => isset($metadata['memory_bytes']) ? round($metadata['memory_bytes'] / 1073741824, 1).' GB' : 'N/A'],
                    ['label' => 'Docker version', 'value' => $server->dockerVersion() ?? 'N/A'],
                    ['label' => 'Compose version', 'value' => $server->composeVersion() ?? 'N/A'],
                    ['label' => 'Up since', 'value' => (string) ($metadata['uptime_since'] ?? 'N/A')],
                ] : null,
                // components/server/gpu-list.blade.php: null = not checked yet; the section hides when no GPU was found.
                'gpus' => $metadata && $gpus !== [] ? ['list' => $gpus === null ? null : array_values(array_map(fn (array $gpu): array => [
                    'index' => $gpu['index'] ?? null,
                    'name' => $gpu['name'] ?? '',
                    'memoryGb' => round(($gpu['memory_mb'] ?? 0) / 1024, 1),
                    'uuid' => $gpu['uuid'] ?? '',
                ], $gpus))] : null,
                'nvidiaContainerToolkit' => (bool) data_get($metadata, 'nvidia_container_toolkit'),
                // {!! $server->validation_logs !!} of the Blade view, as text segments.
                'validationLogs' => $server->validation_logs ? HtmlSegments::fromHtml($server->validation_logs) : null,
                'transfer' => $server->isTransferredAway() ? [
                    'target' => data_get($metadata, 'transfer.target_instance_url') ?: 'another Coolify instance',
                    'transferredAt' => $transferredAt ? Carbon::parse($transferredAt)->toDayDateTimeString().' UTC' : 'the transfer',
                ] : null,
                'provider' => $provider ? [
                    'name' => LinkServerCloudProvider::PROVIDERS[$provider]['label'],
                    'key' => $provider,
                    'status' => $providerStatus,
                    'hasToken' => (bool) $server->cloudProviderToken,
                    // x-init of livewire/server/show.blade.php: refresh the state when the page loads.
                    'refreshOnLoad' => (bool) $server->cloudProviderToken && ($provider === 'vultr' || ! $providerStatus),
                ] : null,
                'limaStartCommand' => isDev() ? match ($server->uuid) {
                    'lima-ubuntu-2404' => 'limactl start --yes --name=coolify-lima-ubuntu-2404 docker/lima/ubuntu-2404.yaml',
                    'lima-ubuntu-2604' => 'limactl start --yes --name=coolify-lima-ubuntu-2604 docker/lima/ubuntu-2604.yaml',
                    default => null,
                } : null,
            ],
            'transferFinish' => $server->isLocalhost() ? null : ServerTransferFinishController::data($server, $request),
            'linkableProviders' => $canUpdate && ! $server->isLocalhost() ? LinkServerCloudProvider::linkable($server) : [],
            'urls' => [
                'save' => route('server.show.save', $parameters, absolute: false),
                'role' => route('server.show.role', $parameters, absolute: false),
                'validate' => route('server.show.validate', $parameters, absolute: false),
                'validationStep' => route('server.show.validation-step', $parameters, absolute: false),
                'checkLocalhost' => route('server.show.check-localhost', $parameters, absolute: false),
                'metadata' => route('server.show.metadata', $parameters, absolute: false),
                'providerStatus' => route('server.show.provider-status', $parameters, absolute: false),
                'powerOn' => route('server.show.power-on', $parameters, absolute: false),
                'providerSearch' => route('server.show.provider-search', $parameters, absolute: false),
                'providerLink' => route('server.show.provider-link', $parameters, absolute: false),
                'enableManagement' => route('server.show.enable-management', $parameters, absolute: false),
                'security' => route('server.security', $parameters, absolute: false).'#server-host-key-section',
                'transfer' => route('server.transfer', $parameters, absolute: false),
                'transferFinishRefresh' => route('server.transfer-finish.refresh', $parameters, absolute: false),
                'activity' => $layout['serverLayout']['urls']['activity'],
            ],
        ]);
    }

    /**
     * Livewire Show::submit().
     */
    public function save(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($request, $server_uuid);
        $this->authorize('update', $server);

        return $this->saveForm($server, $request);
    }

    /**
     * Livewire Show::requestServerRoleChange() and confirmServerRoleChange(): `confirmed` is set after the
     * confirmation dialog. The role change saves the form too, like the Livewire method.
     */
    public function role(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($request, $server_uuid);
        $this->authorize('update', $server);
        $role = ServerRole::tryFrom((string) $request->input('role'));
        if (! $role) {
            return response()->json(['message' => 'The selected server role is invalid.'], 422);
        }

        try {
            $next = ChangeServerRole::make()->check($server, $role);
        } catch (\RuntimeException $e) {
            return response()->json(['toasts' => [['error', null, e($e->getMessage())]], 'saved' => false]);
        }
        if ($next === 'confirm' && ! $request->boolean('confirmed')) {
            return response()->json(['confirm' => true, 'toasts' => []]);
        }

        $toasts = ChangeServerRole::run($server, $role)
            ? [['info', null, 'Sentinel has been turned off. To keep metrics on this build server, turn on Sentinel on the Sentinel page.']]
            : [];
        $answer = $this->saveForm($server, $request)->getData(true);

        return response()->json([...$answer, 'toasts' => [...$toasts, ...$answer['toasts']]]);
    }

    /**
     * Livewire Show::validateServer(): clears the old output, then the dialog runs the validation steps.
     */
    public function startValidation(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($request, $server_uuid);
        $this->authorize('update', $server);
        if (! $server->canBeValidated()) {
            return response()->json(['start' => false, 'toasts' => [['error', 'Cannot revalidate', 'This server was transferred to another Coolify instance. Manage it from the target instance instead.']]]);
        }

        try {
            if ($request->boolean('restorePreviousIp')) {
                if (! $server->restorePreviousIp()) {
                    return response()->json(['start' => false, 'toasts' => [['error', null, 'The previous IP address cannot be restored. Set the IP address manually.']]]);
                }

                return response()->json(['start' => true, 'restoredIp' => $server->ip, 'toasts' => []]);
            }
            if ($server->vultr_instance_id) {
                $status = $server->refreshVultrState();
                $server->refresh();
                if (in_array($status, ['stopped', 'suspended', 'deleted'], true)) {
                    $message = $status === 'deleted'
                        ? 'Vultr instance is deleted or no longer accessible. Relink this server before validating.'
                        : 'Vultr instance is '.($status ?? 'not running').'. Power it on before validating.';

                    return response()->json(['start' => false, 'toasts' => [['error', null, e($message)]]]);
                }
            }
            $server->validation_logs = null;
            $server->save();
        } catch (\Throwable $e) {
            return response()->json(['start' => false, 'toasts' => [['error', null, e($e->getMessage())]]]);
        }

        return response()->json(['start' => true, 'toasts' => []]);
    }

    /**
     * One step of Livewire ValidateAndInstall (validateConnection(), validateOS(), validatePrerequisites(),
     * validateDockerEngine(), validateDockerVersion()). `next` is the following step, null at the end.
     */
    public function validationStep(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($request, $server_uuid);
        $this->authorize('update', $server);
        $validated = $request->validate([
            'step' => ['required', 'in:'.implode(',', RunServerValidationStep::STEPS)],
            'tries' => ['nullable', 'integer', 'min:0', 'max:'.RunServerValidationStep::MAX_TRIES],
        ]);
        $step = $validated['step'];
        $tries = (int) ($validated['tries'] ?? 0);
        $passedKey = 'server-validation-connected:'.$request->user()->id.':'.$server->id;

        if (! $server->canBeValidated()) {
            $error = 'This server was transferred to another Coolify instance and cannot be revalidated here.';
            $server->update(['validation_logs' => $error, 'is_validating' => false]);

            return response()->json(['error' => HtmlSegments::fromHtml($error), 'next' => null, 'toasts' => [['error', 'Cannot revalidate', $error]]]);
        }
        if ($step !== 'connection' && ! Cache::has($passedKey)) {
            return response()->json(['message' => 'Validate the connection first.'], 409);
        }

        $actions = RunServerValidationStep::make();
        try {
            $result = match ($step) {
                'connection' => $actions->connection($server),
                'os' => $actions->os($server),
                'prerequisites' => $actions->prerequisites($server, true, $tries),
                'docker' => $actions->docker($server, true, $tries),
                default => $actions->version($server),
            };
        } catch (\Throwable $e) {
            return response()->json(['error' => null, 'next' => null, 'toasts' => [['error', null, e($this->errorMessage($e))]]]);
        }

        if ($step === 'connection') {
            $result['uptime'] ? Cache::put($passedKey, true, self::VALIDATION_TTL_SECONDS) : Cache::forget($passedKey);
        }
        $activity = $result['activity'] ?? null;
        $toasts = [];
        if ($step === 'version') {
            Cache::forget($passedKey);
            if ($result['message'] ?? null) {
                $toasts[] = ['success', null, $result['message']];
            }
            if (isset($result['proxyError'])) {
                $toasts[] = ['error', null, 'Server validated, but the proxy cannot start. '.e($this->errorMessage($result['proxyError']))];
            }
        }
        $next = match (true) {
            $result['error'] !== null, $activity !== null, $step === 'version' => null,
            default => RunServerValidationStep::STEPS[array_search($step, RunServerValidationStep::STEPS, true) + 1],
        };

        return response()->json([
            'step' => $step,
            'passed' => match ($step) {
                'connection' => (bool) $result['uptime'],
                'os' => (bool) $result['supported_os_type'],
                'prerequisites' => $result['prerequisites_installed'],
                'docker' => (bool) $result['docker_installed'] && (bool) $result['docker_compose_installed'],
                default => (bool) $result['docker_version'],
            },
            'dockerInstalled' => isset($result['docker_installed']) ? (bool) $result['docker_installed'] : null,
            'composeInstalled' => isset($result['docker_compose_installed']) ? (bool) $result['docker_compose_installed'] : null,
            // The HTML error of the action ({!! $error !!} of the Blade view), as text segments.
            'error' => $result['error'] !== null ? HtmlSegments::fromHtml($result['error']) : null,
            'next' => $next,
            'tries' => $result['tries'] ?? $tries,
            'installation' => $activity ? [
                'step' => $step === 'prerequisites' ? 'Prerequisites' : 'Docker',
                'activityId' => $activity->id,
            ] : null,
            'swarm' => $step === 'version' && $server->isSwarm(),
            'toasts' => $toasts,
        ]);
    }

    /**
     * Livewire Show::checkLocalhostConnection(): saves the form, then checks the connection.
     */
    public function checkLocalhost(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($request, $server_uuid);
        $this->authorize('update', $server);
        $saved = $this->saveForm($server, $request, quiet: true)->getData(true);
        if (! $saved['saved']) {
            return response()->json($saved);
        }

        try {
            Server::throttleValidation($server->team_id, $server->ip);
            ['uptime' => $uptime, 'error' => $error] = $server->validateConnection();
        } catch (\Throwable $e) {
            return response()->json([...$saved, 'toasts' => [['error', null, e($this->errorMessage($e))]]]);
        }
        if (! $uptime) {
            return response()->json([...$saved, 'toasts' => [['error', 'Server is not reachable.', RefreshServerProviderStatus::unreachableHelp($error)]]]);
        }
        $server->settings->is_reachable = true;
        $server->settings->is_usable = true;
        $server->settings->save();
        ServerReachabilityChanged::dispatch($server);
        $server->gatherServerMetadata();

        return response()->json([...$saved, 'toasts' => [['success', null, 'Server is reachable.']]]);
    }

    /**
     * Livewire Show::refreshServerMetadata().
     */
    public function refreshMetadata(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($request, $server_uuid);
        $this->authorize('update', $server);

        try {
            $toasts = [];
            $providerRefreshed = $server->cloudProviderToken && ! $server->isTransferredAway() && RefreshServerProviderStatus::provider($server) !== null;
            if ($providerRefreshed) {
                $toasts = RefreshServerProviderStatus::run($server);
            }
            if (! $server->isFunctional()) {
                $toasts[] = $providerRefreshed
                    ? ['info', null, 'Provider status refreshed. Validate the server connection to fetch server details.']
                    : ['error', null, 'Validate the server connection before fetching details.'];

                return response()->json(['toasts' => $toasts]);
            }
            $toasts[] = $server->gatherServerMetadata()
                ? ['success', null, 'Server details refreshed.']
                : ['error', null, 'Could not collect server details. Check the application logs for the remote command output.'];
        } catch (\Throwable $e) {
            return response()->json(['toasts' => [['error', null, e($this->errorMessage($e))]]]);
        }

        return response()->json(['toasts' => $toasts]);
    }

    /**
     * The x-init provider checks of the page (`manual` false) and a manual refresh.
     */
    public function providerStatus(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($request, $server_uuid);
        $this->authorize('view', $server);

        try {
            $toasts = RefreshServerProviderStatus::run($server, $request->boolean('manual'));
        } catch (\Throwable $e) {
            $toasts = [['error', null, e($this->errorMessage($e))]];
        }

        return response()->json(['toasts' => $toasts]);
    }

    /**
     * Livewire Show::startHetznerServer() and the others ("Power On").
     */
    public function powerOn(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($request, $server_uuid);
        $this->authorize('update', $server);

        try {
            $toast = RefreshServerProviderStatus::make()->powerOn($server);
        } catch (\Throwable $e) {
            $toast = ['error', null, e($this->errorMessage($e))];
        }

        return response()->json(['toasts' => [$toast]]);
    }

    /**
     * Livewire Show::searchHetznerServer() / searchHetznerServerById() and the others. `id` empty = by the server IP.
     */
    public function providerSearch(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($request, $server_uuid);
        $validated = $request->validate([
            'provider' => ['required', 'in:'.implode(',', array_keys(LinkServerCloudProvider::PROVIDERS))],
            'token' => ['nullable', 'integer'],
            'id' => ['nullable', 'string', 'max:255'],
            'byId' => ['boolean'],
        ]);
        $provider = $validated['provider'];
        $texts = LinkServerCloudProvider::PROVIDERS[$provider];
        $byId = (bool) ($validated['byId'] ?? false);
        $id = trim((string) ($validated['id'] ?? ''));

        if (empty($validated['token'])) {
            return $this->searchAnswer('Please select a '.$texts['label'].' token'.($byId ? ' first.' : '.'));
        }
        if ($byId && $id === '') {
            return $this->searchAnswer('Please enter a '.$texts['idLabel'].'.');
        }

        try {
            $this->authorize('update', $server);
            $server->assertNotTransferredAway();
            $token = LinkServerCloudProvider::token($server, $provider, $validated['token']);
            if (! $token) {
                return $this->searchAnswer('Invalid token selected.');
            }
            $match = LinkServerCloudProvider::make()->search($server, $provider, $token, $byId ? $id : null);
        } catch (\Throwable $e) {
            return $this->searchAnswer($e->getMessage());
        }

        return response()->json(['error' => null, 'noMatch' => $match === null, 'match' => $match]);
    }

    /**
     * Livewire Show::linkToHetzner() and the others.
     */
    public function providerLink(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($request, $server_uuid);
        $validated = $request->validate([
            'provider' => ['required', 'in:'.implode(',', array_keys(LinkServerCloudProvider::PROVIDERS))],
            'token' => ['nullable', 'integer'],
            'id' => ['nullable', 'string', 'max:255'],
        ]);
        $provider = $validated['provider'];
        if (blank($validated['id'] ?? null)) {
            return response()->json(['linked' => false, 'toasts' => [['error', null, 'No '.LinkServerCloudProvider::PROVIDERS[$provider]['resource'].' selected.']]]);
        }

        try {
            $this->authorize('update', $server);
            $server->assertNotTransferredAway();
            $token = LinkServerCloudProvider::token($server, $provider, $validated['token'] ?? null);
            if (! $token) {
                return response()->json(['linked' => false, 'toasts' => [['error', null, 'Invalid token selected.']]]);
            }
            $message = LinkServerCloudProvider::run($server, $provider, $token, (string) $validated['id']);
        } catch (\Throwable $e) {
            return response()->json(['linked' => false, 'toasts' => [['error', null, e($this->errorMessage($e))]]]);
        }

        return response()->json(['linked' => true, 'toasts' => [['success', null, $message]]]);
    }

    /**
     * Livewire Show::enableManagement(): take back a server that was transferred to another instance.
     */
    public function enableManagement(Request $request, string $server_uuid, ServerTransferClaimer $claimer): JsonResponse
    {
        $server = $this->server($request, $server_uuid);
        $this->authorize('update', $server);
        if ($server->isLocalhost() || ! $server->isTransferredAway()) {
            return response()->json(['toasts' => []]);
        }
        // The archive does not use a server slot, so taking it back needs a free slot.
        if (Team::serverLimitReached($server->team)) {
            return response()->json(['toasts' => [['error', null, 'Your team is over its server limit. Upgrade your subscription or remove a server first.']]]);
        }

        try {
            // The claim connects to the host over SSH, so it uses the same Cloud limit as a validation.
            Server::throttleValidation($server->team_id, $server->ip);
            $claimer->claim($server);
        } catch (\Throwable $e) {
            return response()->json(['toasts' => [['error', null, e($this->errorMessage($e))]]]);
        }

        $claimer->restoreAfterTakeBack($server->refresh());
        $server->refresh();
        // Sentinel must report here. While it reports to the other instance, that instance does not run
        // the connection check that reads the owner marker and makes it stop managing the server.
        $server->restartSentinel();

        auditLog('ui.server.management_enabled', [
            'team_id' => $server->team_id,
            'server_uuid' => $server->uuid,
            'server_name' => $server->name,
        ]);

        return response()->json(['toasts' => [['success', null, 'This Coolify instance now manages the server.']]]);
    }

    /**
     * Validates and saves the form of the request (`form`). `saved` false keeps the dialog of the caller open.
     */
    private function saveForm(Server $server, Request $request, bool $quiet = false): JsonResponse
    {
        $form = (array) $request->input('form', []);
        $values = collect(array_keys(UpdateServerGeneralSettings::rules()))
            ->mapWithKeys(fn (string $field): array => [$field => $form[$field] ?? null])
            ->all();

        try {
            UpdateServerGeneralSettings::run($server, $values);
        } catch (ServerSettingsRejected $e) {
            return response()->json(['saved' => false, 'reset' => $e->reset, 'toasts' => [['error', null, e($e->getMessage())]]]);
        } catch (\Throwable $e) {
            return response()->json(['saved' => false, 'reset' => (object) [], 'toasts' => [['error', null, e($this->errorMessage($e))]]]);
        }

        return response()->json([
            'saved' => true,
            'form' => UpdateServerGeneralSettings::values($server->refresh()),
            'toasts' => $quiet ? [] : [['success', null, 'Server settings updated.']],
        ]);
    }

    private function searchAnswer(string $error): JsonResponse
    {
        return response()->json(['error' => $error, 'noMatch' => false, 'match' => null]);
    }

    /**
     * handleError(): the message of the exception, with the texts of its special cases.
     */
    private function errorMessage(\Throwable $e): string
    {
        try {
            return (string) handleError($e);
        } catch (\Throwable $handled) {
            return $handled->getMessage();
        }
    }

    /**
     * The server in the teams of the user (the Livewire page keeps the server it mounted after a team switch).
     */
    private function server(Request $request, string $uuid): Server
    {
        return Server::query()
            ->whereIn('team_id', $request->user()->teams->pluck('id'))
            ->where('uuid', $uuid)
            ->firstOrFail();
    }
}

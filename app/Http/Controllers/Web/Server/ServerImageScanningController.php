<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\ImageScan\SetServerImageScanning;
use App\Actions\Server\CheckUpdates;
use App\Actions\Server\Patching\StartServerPackageUpdate;
use App\Actions\Server\RemoveUnusedPackages;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\ImageScan\ScanSettingsController;
use App\Jobs\ImageRescanJob;
use App\Jobs\ScanHostPackagesJob;
use App\Models\Server;
use App\Services\ImageScan\Finding;
use App\Services\ImageScan\HostFindings;
use App\Services\ImageScan\ImageScanningRefused;
use App\Services\ImageScan\ResourceScans;
use App\Services\ImageScan\SecurityRules;
use App\Services\ImageScan\ServerScannerSettings;
use App\Support\ServerLayout;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Validator;
use Illuminate\Support\Str;
use Inertia\Inertia;
use Inertia\Response;
use Symfony\Component\HttpFoundation\StreamedResponse;

/**
 * The Svelte (Inertia) version of the server page Security > Vulnerabilities (Livewire\ImageScan\ServerImageScanning
 * with its children livewire:image-scan.scan-settings and livewire:server.security.host-vulnerabilities).
 *
 * Like the Livewire components, the server is one of the current team and every request authorizes `viewSecurity`
 * (the mount() checks; the page route also has can.update.resource); each change authorizes `update`. The JSON
 * endpoints are not under server/{server_uuid}, so SwitchToResourceTeam does not switch the team on each poll.
 * Changes answer `{toasts, ...state}` (components/server/api.ts ServerToast). Reboot and "Remove old kernels" use the
 * endpoints of the Patching page (ServerSecurityPatchesController), like the shared ManagesServerPackageUpdates trait.
 */
class ServerImageScanningController extends Controller
{
    public function show(Request $request, string $server_uuid): Response
    {
        $server = $this->server($server_uuid);

        return Inertia::render('Server/ImageScanning', [
            'title' => Str::limit($server->name, 10).' > Vulnerabilities | Coolify',
            ...ServerLayout::props($server, $request),
            'scanning' => $this->scanningState($server),
            'host' => $this->hostState($server, $request),
            'scanSettings' => ScanSettingsController::props('server', $server->uuid, true),
            'urls' => [
                'scanning' => route('server.image-scanning.state', ['uuid' => $server->uuid], absolute: false),
                'host' => route('server.image-scanning.host', ['uuid' => $server->uuid], absolute: false),
                'reboot' => route('server.security.patches.reboot', ['server_uuid' => $server->uuid], absolute: false),
                'removeUnused' => route('server.security.patches.remove-unused', ['server_uuid' => $server->uuid], absolute: false),
            ],
        ]);
    }

    public function state(string $uuid): JsonResponse
    {
        return response()->json($this->scanningState($this->server($uuid)));
    }

    /** ServerImageScanning::enable(). */
    public function enable(string $uuid): JsonResponse
    {
        $server = $this->server($uuid);
        $this->authorize('update', $server);

        try {
            SetServerImageScanning::run($server, true);
            (new ServerScannerSettings($server))->audit('image_scanning_enabled');

            return $this->answer($server, 'success', 'Image scanning turned on. Coolify is getting the scanner.');
        } catch (ImageScanningRefused $e) {
            return $this->answer($server, 'error', $e->getMessage());
        } catch (\Throwable $e) {
            return $this->answer($server, 'error', $this->errorMessage($e));
        }
    }

    /** ServerImageScanning::disable(). */
    public function disable(string $uuid): JsonResponse
    {
        $server = $this->server($uuid);
        $this->authorize('update', $server);

        try {
            SetServerImageScanning::run($server, false);
            (new ServerScannerSettings($server))->audit('image_scanning_disabled');

            return $this->answer($server, 'success', 'Image scanning turned off.');
        } catch (\Throwable $e) {
            return $this->answer($server, 'error', $this->errorMessage($e));
        }
    }

    /** ServerImageScanning::prepareScanner(). */
    public function prepare(string $uuid): JsonResponse
    {
        $server = $this->server($uuid);
        $this->authorize('update', $server);

        try {
            SetServerImageScanning::ensureManagedHere($server);
            if (! $server->settings->refresh()->is_image_scan_enabled) {
                return $this->answer($server, 'error', 'Turn on image scanning first.');
            }

            SetServerImageScanning::prepareScanner($server);

            return $this->answer($server, 'success', 'Coolify is getting the scanner.');
        } catch (\Throwable $e) {
            return $this->answer($server, 'error', $this->errorMessage($e));
        }
    }

    /** ServerImageScanning::deleteScannerData(). */
    public function deleteData(string $uuid): JsonResponse
    {
        $server = $this->server($uuid);
        $this->authorize('update', $server);

        try {
            $refusal = (new ServerScannerSettings($server))->deleteScannerData();
        } catch (\Throwable $e) {
            return $this->answer($server, 'error', $this->errorMessage($e, 'Could not delete the scanner data.'));
        }

        return $refusal === null
            ? $this->answer($server, 'success', 'Scanner data deleted.')
            : $this->answer($server, 'error', $refusal);
    }

    /** The updatedScanner*() hooks: `field` is the Livewire property, `value` the option. */
    public function limit(Request $request, string $uuid): JsonResponse
    {
        $server = $this->server($uuid);
        $settings = new ServerScannerSettings($server);
        $field = (string) $request->input('field');
        abort_unless(array_key_exists($field, $settings->limits()), 404);
        $this->authorize('update', $server);

        $validation = $settings->limitValidation($field);
        Validator::make([$field => $request->input('value')], $validation['rules'], $validation['messages'])->validate();

        try {
            return $this->answer($server, 'success', $settings->saveLimit($field, (string) $request->input('value')));
        } catch (\Throwable $e) {
            $server->settings->refresh();

            return $this->answer($server, 'error', $this->errorMessage($e));
        }
    }

    public function host(Request $request, string $uuid): JsonResponse
    {
        return response()->json($this->hostState($this->server($uuid), $request));
    }

    /** HostVulnerabilities::copyList() (`markdown`, `ids`: JSON {text}) and downloadList() (`csv`, `json`). */
    public function hostExport(Request $request, string $uuid): JsonResponse|StreamedResponse
    {
        $format = (string) $request->query('format');
        abort_unless(in_array($format, ['markdown', 'ids', 'csv', 'json'], true), 404);
        $findings = $this->hostFindings($this->server($uuid), $request);

        return in_array($format, ['markdown', 'ids'], true)
            ? response()->json(['text' => $findings->copyText($format)])
            : $findings->download($format);
    }

    /** HostVulnerabilities::scanHostPackages(). */
    public function hostScan(Request $request, string $uuid): JsonResponse
    {
        $server = $this->server($uuid);
        $this->authorize('update', $server);
        $toasts = [];
        $running = false;

        try {
            if ($server->isTransferredAway()) {
                throw new \RuntimeException('This server is managed by another Coolify instance.');
            }
            if (! ImageRescanJob::canRunOn($server)) {
                $toasts[] = ['error', null, 'Turn on image scanning for this server first.'];
            } else {
                ScanHostPackagesJob::dispatchManual($server);
                $running = true;
            }
        } catch (\Throwable $e) {
            $toasts[] = ['error', null, e($this->errorMessage($e))];
        }

        return response()->json(['toasts' => $toasts, 'host' => $this->hostState($server, $request, $running)]);
    }

    /**
     * HostVulnerabilities::updateVulnerablePackage(): starts the update of the packages that fix a finding.
     *
     * @return JsonResponse {activityId} or {toasts} (refused)
     */
    public function hostUpdatePackage(Request $request, string $uuid): JsonResponse
    {
        $server = $this->server($uuid);
        $this->authorize('update', $server);
        $package = $request->input('package');
        abort_unless(is_string($package), 422);

        try {
            $packages = (new HostFindings($server))->fixingPackages($package);
            if ($packages === []) {
                return response()->json(['toasts' => [['error', null, 'This package has no update in the last check. Run "Check for updates" on the Patching page.']]]);
            }
            $activity = StartServerPackageUpdate::run($server, false, $packages);
        } catch (\Throwable $e) {
            return response()->json(['toasts' => [['error', null, e($this->errorMessage($e))]]]);
        }

        return response()->json(['activityId' => $activity->id]);
    }

    /**
     * The server of the current team, like the mount() of the Livewire components, which authorize viewSecurity.
     */
    private function server(string $uuid): Server
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($uuid)->firstOrFail();
        $this->authorize('viewSecurity', $server);

        return $server;
    }

    /**
     * The message of handleError() for a Livewire component.
     */
    private function errorMessage(\Throwable $e, ?string $prefix = null): string
    {
        return $prefix === null ? $e->getMessage() : $prefix.' '.$e->getMessage();
    }

    private function answer(Server $server, string $type, string $message): JsonResponse
    {
        return response()->json(['toasts' => [[$type, null, e($message)]], 'scanning' => $this->scanningState($server->fresh() ?? $server)]);
    }

    /**
     * The render() data of ServerImageScanning, with the texts that the Blade view builds from it.
     *
     * @return array<string, mixed>
     */
    private function scanningState(Server $server): array
    {
        $settings = new ServerScannerSettings($server);
        $data = $settings->viewData();
        $builtAt = $data['builtAt'];

        return [
            'enabled' => $data['enabled'],
            'canUpdate' => auth()->user()->can('update', $server),
            'memoryLimit' => $data['memoryLimit'],
            'memoryOptions' => $data['memoryOptions'],
            'timeoutOptions' => $data['timeoutOptions'],
            'cpuOptions' => $data['cpuOptions'],
            'rescanOptions' => $data['rescanOptions'],
            'prepareState' => $data['prepareState'],
            'failedStep' => $data['failedStep'],
            'registries' => $data['registries'],
            'diskUsed' => $data['diskUsed'],
            'hasScannerData' => $data['hasScannerData'],
            'toolVersions' => $data['toolVersions'],
            'builtAtHuman' => $builtAt?->diffForHumans(),
            'cpuLimit' => $data['cpuLimit'],
            'limits' => $settings->limitValues(),
        ];
    }

    private function hostFindings(Server $server, Request $request): HostFindings
    {
        $sortBy = (string) $request->query('sortBy', '');

        return new HostFindings(
            $server,
            HostFindings::isValidSort($sortBy) ? $sortBy : '',
            (string) $request->query('search', ''),
            $request->boolean('showOtherKernels'),
        );
    }

    /**
     * The render() data of HostVulnerabilities with the page of findings, for the list state of the query.
     *
     * @return array<string, mixed>
     */
    private function hostState(Server $server, Request $request, bool $running = false): array
    {
        $findings = $this->hostFindings($server, $request);
        $data = $findings->viewData();
        $hostScan = $data['hostScan'];
        $result = $data['result'];
        $canUpdate = auth()->user()->can('update', $server);
        $summary = $hostScan?->summary;

        $perPage = max(1, min(100, $request->integer('perPage', 10) ?: 10));
        $shown = $data['shown'];
        $lastPage = max(1, (int) ceil(count($shown) / $perPage));
        $page = max(1, min($request->integer('page', 1), $lastPage));
        $pageItems = array_slice($shown, ($page - 1) * $perPage, $perPage);

        return [
            'state' => [
                'search' => $findings->search,
                'sortBy' => $findings->sortBy,
                'showOtherKernels' => $findings->showOtherKernels,
                'page' => $page,
                'perPage' => $perPage,
            ],
            'canUpdate' => $canUpdate,
            'hostScanRunning' => $running || Cache::has(ScanHostPackagesJob::runningCacheKey($server)),
            'hostScanAvailable' => $data['hostScanAvailable'],
            'hasHostScan' => $hostScan !== null,
            'summary' => is_array($summary) ? $summary : null,
            'scanError' => $hostScan?->error_code?->message([...($hostScan->error_context ?? []), 'server' => $server->name]),
            'scanErrorDetail' => $canUpdate ? data_get($hostScan?->error_context, 'detail') : null,
            'scannedAt' => $hostScan?->scanned_at ? ['human' => $hostScan->scanned_at->diffForHumans(), 'title' => $hostScan->scanned_at->toDateTimeString()] : null,
            'findingsTruncated' => (bool) $hostScan?->findings_truncated,
            'hasResult' => (bool) $result,
            'rebooting' => \App\Actions\Server\RebootServer::isRebooting($server),
            'rebootRequired' => data_get($result, 'reboot_required') === true,
            'fixedAfterRebootCount' => (int) ($data['kernelStatusCounts']['fixed_after_reboot'] ?? 0),
            'runningKernel' => $data['runningKernel'],
            'bootKernel' => $data['bootKernel'],
            'otherKernelCount' => $data['otherKernelCount'],
            'hasOldKernels' => $data['hasOldKernels'],
            'removeUnusedSupported' => RemoveUnusedPackages::supports(data_get($result, 'package_manager')),
            'eol' => $hostScan?->eol ? ['name' => (string) data_get($hostScan->eol, 'name'), 'version' => (string) data_get($hostScan->eol, 'version')] : null,
            'hostFindingsCount' => count($data['hostFindings']),
            'shownCount' => $data['shownCount'],
            'pagination' => [
                'from' => $pageItems === [] ? 0 : ($page - 1) * $perPage + 1,
                'to' => $pageItems === [] ? 0 : ($page - 1) * $perPage + count($pageItems),
                'total' => count($shown),
                'currentPage' => $page,
                'lastPage' => $lastPage,
            ],
            'items' => array_map(fn (Finding $finding): array => $this->hostRow($finding, $result, $data['runningKernel']), $pageItems),
        ];
    }

    /**
     * One row of the findings table, with the values that the Blade row computes.
     *
     * @return array<string, mixed>
     */
    private function hostRow(Finding $finding, mixed $result, ?string $runningKernel): array
    {
        $signal = SecurityRules::exploitSignal($finding);
        $fixingUpdates = CheckUpdates::fixingUpdates($finding->package, $result);
        $isOwnUpdate = count($fixingUpdates) === 1 && data_get($fixingUpdates[0], 'package') === $finding->package;
        $updateRiskLabels = collect($fixingUpdates)->pluck('risk')->filter()->unique()->values()
            ->map(fn ($risk) => CheckUpdates::RISK_LABELS[$risk] ?? null)->filter()->values()->all();
        $kernelStatus = CheckUpdates::kernelStatus($finding->package, $finding->version, $finding->fixedIn, $result);
        $isOtherKernel = CheckUpdates::isOtherKernelPackage($finding->package, $finding->version, $runningKernel);
        if ($isOtherKernel) {
            $fixingUpdates = [];
            $updateRiskLabels = [];
        }

        return [
            'key' => $finding->id.'-'.$finding->package.'-'.$finding->artifactId,
            'displayId' => $finding->displayId,
            'signal' => match ($signal) {
                SecurityRules::EXPLOITED => 'exploited',
                SecurityRules::LIKELY => 'likely',
                default => null,
            },
            'title' => $finding->title,
            'summary' => $finding->summary ?: $finding->title,
            'package' => $finding->package,
            'version' => $finding->version,
            'fixedIn' => $finding->fixedIn,
            'kernelStatus' => $kernelStatus,
            'isOtherKernel' => $isOtherKernel,
            'isOldKernel' => $isOtherKernel && $kernelStatus !== 'runs_after_reboot',
            'fixingUpdates' => array_map(fn ($update): array => ['package' => (string) data_get($update, 'package'), 'newVersion' => (string) data_get($update, 'new_version')], $fixingUpdates),
            'isOwnUpdate' => $isOwnUpdate,
            'updateRiskLabels' => $updateRiskLabels,
            'severity' => $finding->severity,
            'cvssScore' => $finding->cvssScore !== null ? number_format($finding->cvssScore, 1) : null,
            'kev' => (bool) $finding->kev,
            'likelihood' => ResourceScans::exploitLikelihood($finding->epss),
            'aliases' => array_values(array_filter($finding->aliases, fn (string $alias) => $alias !== $finding->displayId)),
            'advisoryUrl' => ResourceScans::advisoryUrl($finding->displayId),
        ];
    }
}

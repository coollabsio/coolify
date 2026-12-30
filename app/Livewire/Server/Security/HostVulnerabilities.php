<?php

namespace App\Livewire\Server\Security;

use App\Actions\Server\RebootServer;
use App\Jobs\ImageRescanJob;
use App\Jobs\ScanHostPackagesJob;
use App\Livewire\Concerns\ManagesServerPackageUpdates;
use App\Models\Server;
use App\Services\ImageScan\HostFindings;
use App\Traits\ListensToTeamChannel;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Pagination\LengthAwarePaginator;
use Illuminate\Support\Facades\Cache;
use Livewire\Attributes\Locked;
use Livewire\Component;
use Livewire\WithPagination;
use Symfony\Component\HttpFoundation\StreamedResponse;

/**
 * Vulnerabilities in the operating system packages of a server (ScanHostPackages).
 */
class HostVulnerabilities extends Component
{
    use AuthorizesRequests;
    use ListensToTeamChannel;
    use ManagesServerPackageUpdates;
    use WithPagination;

    public Server $server;

    #[Locked]
    public bool $hostScanRunning = false;

    #[Locked]
    public bool $rebooting = false;

    public int $perPage = 10;

    /** `<column>_<asc|desc>`, or empty for the stored order: exploited first, then fixable, then risk. */
    #[Locked]
    public string $sortBy = '';

    public string $search = '';

    /** Shows the findings in installed kernels that the server does not run; they are no risk now, so they are hidden. */
    public bool $showOtherKernels = false;

    public function sortFindings(string $sortBy): void
    {
        if (! HostFindings::isValidSort($sortBy)) {
            return;
        }
        $this->sortBy = $sortBy;
        $this->resetPage();
    }

    private function hostFindings(): HostFindings
    {
        return new HostFindings($this->server, $this->sortBy, $this->search, $this->showOtherKernels);
    }

    public function updatedShowOtherKernels(): void
    {
        $this->resetPage();
    }

    public function updatedSearch(): void
    {
        $this->resetPage();
    }

    public function updatedPerPage(): void
    {
        $this->perPage = max(1, min(100, $this->perPage));
        $this->resetPage();
    }

    public function getListeners(): array
    {
        return $this->teamChannelListeners([
            'ServerPatchCheckFinished' => 'scanFinished',
        ]);
    }

    public function mount(string $server_uuid): void
    {
        $this->server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('viewSecurity', $this->server);
        $this->loadResult();
    }

    public function loadResult(): void
    {
        $this->server->settings->refresh();
        $this->hostScanRunning = Cache::has(ScanHostPackagesJob::runningCacheKey($this->server));
        $this->rebooting = RebootServer::isRebooting($this->server);
    }

    public function scanFinished(array $event = []): void
    {
        $serverUuid = data_get($event, 'serverUuid');
        if ($serverUuid !== null && $serverUuid !== $this->server->uuid) {
            return;
        }
        $this->loadResult();
    }

    public function scanHostPackages(): mixed
    {
        try {
            $this->authorize('update', $this->server);
            if ($this->server->isTransferredAway()) {
                throw new \RuntimeException('This server is managed by another Coolify instance.');
            }
            if (! ImageRescanJob::canRunOn($this->server)) {
                $this->dispatch('error', message: 'Turn on image scanning for this server first.');

                return null;
            }
            ScanHostPackagesJob::dispatchManual($this->server);
            $this->hostScanRunning = true;

            return null;
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Updates the package of a host finding with the updates that the last patch check found for it.
     */
    public function updateVulnerablePackage(string $package): mixed
    {
        try {
            $this->authorize('update', $this->server);
            $packages = $this->hostFindings()->fixingPackages($package);
            if ($packages === []) {
                $this->dispatch('error', message: 'This package has no update in the last check. Run "Check for updates" on the Patching page.');

                return null;
            }
            $this->runUpdate(packages: $packages);

            return null;
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * The shown findings as text for the clipboard: a Markdown table or the IDs.
     */
    public function copyList(string $format): string
    {
        abort_unless(in_array($format, ['markdown', 'ids'], true), 404);
        $this->skipRender();
        $this->authorize('viewSecurity', $this->server);

        return $this->hostFindings()->copyText($format);
    }

    /**
     * Downloads the shown findings as CSV or JSON.
     */
    public function downloadList(string $format): StreamedResponse
    {
        abort_unless(in_array($format, ['csv', 'json'], true), 404);
        $this->authorize('viewSecurity', $this->server);

        return $this->hostFindings()->download($format);
    }

    public function render(): View
    {
        $data = $this->hostFindings()->viewData();
        $matchingFindings = $data['shown'];
        unset($data['shown']);

        $this->perPage = max(1, min(100, $this->perPage));
        $lastPage = max(1, (int) ceil(count($matchingFindings) / $this->perPage));
        $page = max(1, min((int) $this->getPage(), $lastPage));
        if ($page !== $this->getPage()) {
            $this->setPage($page);
        }

        return view('livewire.server.security.host-vulnerabilities', [
            ...$data,
            'shownHostFindings' => new LengthAwarePaginator(
                collect($matchingFindings)->forPage($page, $this->perPage)->values(),
                count($matchingFindings),
                $this->perPage,
                $page,
            ),
        ]);
    }
}

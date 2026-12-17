<?php

namespace App\Services\ImageScan;

use App\Actions\Server\CheckUpdates;
use App\Jobs\ImageRescanJob;
use App\Livewire\ImageScan\Vulnerabilities;
use App\Models\Server;
use App\Models\ServerHostScan;
use Illuminate\Support\Str;
use Symfony\Component\HttpFoundation\StreamedResponse;

/**
 * The vulnerabilities in the operating system packages of a server (ScanHostPackages), with the list state of the
 * page: search, sort, and the findings of installed kernels that do not run. The logic of
 * Livewire\Server\Security\HostVulnerabilities and of its Svelte version (Web\Server\ServerImageScanningController).
 * Callers authorize first.
 */
final class HostFindings
{
    public const SORT_COLUMNS = ['vulnerability', 'package', 'fixed', 'severity'];

    private const SEVERITY_ORDER = ['unknown' => 0, 'low' => 1, 'medium' => 2, 'high' => 3, 'critical' => 4];

    /**
     * @param  string  $sortBy  `<column>_<asc|desc>`, or empty for the stored order: exploited first, then fixable, then risk.
     */
    public function __construct(
        public readonly Server $server,
        public readonly string $sortBy = '',
        public readonly string $search = '',
        public readonly bool $showOtherKernels = false,
    ) {}

    public static function isValidSort(string $sortBy): bool
    {
        [$column, $direction] = array_pad(explode('_', $sortBy, 2), 2, null);

        return in_array($column, self::SORT_COLUMNS, true) && in_array($direction, ['asc', 'desc'], true);
    }

    /**
     * @param  list<Finding>  $findings
     * @return list<Finding>
     */
    private function sortedFindings(array $findings): array
    {
        if ($this->sortBy === '') {
            return $findings;
        }
        [$column, $direction] = explode('_', $this->sortBy, 2);
        $compare = match ($column) {
            'vulnerability' => fn (Finding $a, Finding $b): int => strnatcasecmp($a->displayId, $b->displayId),
            'package' => fn (Finding $a, Finding $b): int => strnatcasecmp($a->package, $b->package),
            'fixed' => fn (Finding $a, Finding $b): int => version_compare($a->fixedIn ?? '', $b->fixedIn ?? ''),
            'severity' => fn (Finding $a, Finding $b): int => (self::SEVERITY_ORDER[$a->severity] ?? 0) <=> (self::SEVERITY_ORDER[$b->severity] ?? 0),
        };
        // Findings without a fix stay last in both directions; usort keeps the stored order for equal values.
        usort($findings, function (Finding $a, Finding $b) use ($column, $compare, $direction): int {
            if ($column === 'fixed' && ($a->fixedIn === null) !== ($b->fixedIn === null)) {
                return $a->fixedIn === null ? 1 : -1;
            }

            return $direction === 'asc' ? $compare($a, $b) : $compare($b, $a);
        });

        return $findings;
    }

    /**
     * The host scan, the patch check with the kernel that ran during the scan, and the findings: in the running kernel
     * (active), in other installed kernels, and the ones that the list shows on all pages (search and sort).
     *
     * @return array{hostScan: ?ServerHostScan, patchResult: mixed, runningKernel: ?string, active: list<Finding>, otherKernels: list<Finding>, shown: list<Finding>}
     */
    public function sets(): array
    {
        $hostScan = $this->server->hostScan()->first();
        $patchResult = $this->server->settings->patch_check_result;
        // The kernel that ran during the scan; the patch check can be older, for example from before a reboot.
        $runningKernel = data_get($hostScan?->summary, 'running_kernel') ?? data_get($patchResult, 'kernels.running');
        if (is_array($patchResult) && $runningKernel !== null) {
            data_set($patchResult, 'kernels.running', $runningKernel);
        }
        [$otherKernelFindings, $activeFindings] = collect($hostScan?->findingList() ?? [])
            ->partition(fn ($finding) => CheckUpdates::isOtherKernelPackage($finding->package, $finding->version, $runningKernel))
            ->map(fn ($findings) => $findings->values()->all());
        $hostFindings = $this->showOtherKernels ? [...$activeFindings, ...$otherKernelFindings] : $activeFindings;
        $search = trim($this->search);
        $sortedFindings = $this->sortedFindings($hostFindings);
        $shown = $search === '' ? $sortedFindings : array_values(array_filter(
            $sortedFindings,
            fn ($finding) => str(implode(' ', [$finding->displayId, $finding->id, ...$finding->aliases, $finding->package, $finding->title]))
                ->contains($search, ignoreCase: true),
        ));

        return [
            'hostScan' => $hostScan,
            'patchResult' => $patchResult,
            'runningKernel' => $runningKernel,
            'active' => $activeFindings,
            'otherKernels' => $otherKernelFindings,
            'shown' => $shown,
        ];
    }

    /**
     * The render() data of the Livewire component without the pagination: `shown` are the findings of all pages.
     *
     * @return array<string, mixed>
     */
    public function viewData(): array
    {
        [
            'hostScan' => $hostScan,
            'patchResult' => $patchResult,
            'runningKernel' => $runningKernel,
            'active' => $activeFindings,
            'otherKernels' => $otherKernelFindings,
            'shown' => $matchingFindings,
        ] = $this->sets();
        $hostFindings = $this->showOtherKernels ? [...$activeFindings, ...$otherKernelFindings] : $activeFindings;
        $installedKernels = collect(data_get($patchResult, 'kernels.installed', []));
        $runningKernelVersion = data_get($installedKernels->firstWhere('release', $runningKernel), 'version');

        $kernelStatusCounts = collect($activeFindings)
            ->map(fn ($finding) => CheckUpdates::kernelStatus($finding->package, $finding->version, $finding->fixedIn, $patchResult))
            ->filter()
            ->countBy();

        return [
            'kernelStatusCounts' => $kernelStatusCounts,
            'otherKernelCount' => max(count($otherKernelFindings), (int) data_get($hostScan?->summary, 'other_kernels', 0)),
            'hasOldKernels' => $runningKernelVersion !== null && $installedKernels->contains(fn ($kernel) => version_compare($kernel['version'], $runningKernelVersion, '<')),
            'runningKernel' => $runningKernel,
            'bootKernel' => data_get(CheckUpdates::bootKernel($patchResult), 'release'),
            'hostScan' => $hostScan,
            'hostFindings' => $hostFindings,
            'shown' => $matchingFindings,
            'shownCount' => count($matchingFindings),
            'hostScanAvailable' => ImageRescanJob::canRunOn($this->server),
            'result' => $patchResult,
        ];
    }

    /**
     * The shown findings as export rows, with the ID that the page shows.
     *
     * @return list<array{finding: Finding, state: string, ignore: null, image: string, id: string}>
     */
    private function exportRows(): array
    {
        return array_map(fn (Finding $finding): array => [
            'finding' => $finding,
            'state' => filled($finding->fixedIn) ? 'fixed' : 'no_fix',
            'ignore' => null,
            'image' => '',
            'id' => $finding->displayId !== '' ? $finding->displayId : $finding->id,
        ], $this->sets()['shown']);
    }

    /**
     * The shown findings as text for the clipboard: a Markdown table ('markdown') or the IDs ('ids').
     */
    public function copyText(string $format): string
    {
        $rows = $this->exportRows();
        if ($format === 'ids') {
            return FindingsExport::ids($rows);
        }

        $count = trans_choice('{1} 1 finding|[2,*] :count findings', count($rows), ['count' => number_format(count($rows))]);

        return FindingsExport::markdown("Vulnerabilities of the server {$this->server->name} ({$count})", $rows, false, false);
    }

    /**
     * Downloads the shown findings as CSV or JSON.
     */
    public function download(string $format): StreamedResponse
    {
        $rows = $this->exportRows();
        $content = $format === 'csv'
            ? FindingsExport::csv($rows, Vulnerabilities::FIX_STATES)
            : FindingsExport::json(['type' => 'server', 'name' => (string) $this->server->name, 'uuid' => (string) $this->server->uuid], $rows, Vulnerabilities::FIX_STATES);
        $name = (Str::slug((string) $this->server->name) ?: 'server').'-host-vulnerabilities-'.now()->toDateString().'.'.$format;

        return response()->streamDownload(function () use ($content): void {
            echo $content;
        }, $name, ['Content-Type' => $format === 'csv' ? 'text/csv; charset=UTF-8' : 'application/json']);
    }

    /**
     * The packages that update the package of a host finding, from the last patch check. Empty when the package is
     * not a finding or has no update.
     *
     * @return list<string>
     */
    public function fixingPackages(string $package): array
    {
        $isFinding = collect($this->server->hostScan()->first()?->findingList() ?? [])->contains(fn ($finding) => $finding->package === $package);
        $packages = array_column(CheckUpdates::fixingUpdates($package, $this->server->settings->patch_check_result), 'package');

        return $isFinding ? $packages : [];
    }
}

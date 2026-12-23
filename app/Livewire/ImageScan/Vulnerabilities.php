<?php

namespace App\Livewire\ImageScan;

use App\Actions\ImageScan\IgnoreImageScanFinding;
use App\Actions\ImageScan\RebuildRunningCommit;
use App\Actions\ImageScan\RemoveComposeImageOverride;
use App\Actions\ImageScan\StartResourceImageScan;
use App\Actions\ImageScan\UpdateImageFromSecurityCard;
use App\Models\Server;
use App\Services\ImageScan\ImageScanPolicyResolver;
use App\Services\ImageScan\ResourceFindings;
use App\Services\ImageScan\ResourceScans;
use App\Traits\ListensToTeamChannel;
use Illuminate\Contracts\View\View;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Pagination\LengthAwarePaginator;
use Illuminate\Validation\ValidationException;
use Livewire\Attributes\Locked;
use Livewire\Component;
use Livewire\WithPagination;
use Symfony\Component\HttpFoundation\StreamedResponse;

/**
 * The Security page of a resource (spec 15.7): the main card with the status, the sentence, and the action that fixes
 * the most, then the findings of the images the resource runs (spec 6.2). The resource is reloaded and authorized on
 * every request.
 */
class Vulnerabilities extends Component
{
    use AuthorizesRequests;
    use ListensToTeamChannel;
    use WithPagination;

    /** The fix states of the findings table: a fixed version exists (or an action fixes it), or none exists yet. */
    public const FIX_STATES = ResourceFindings::FIX_STATES;

    #[Locked]
    public string $resourceType;

    #[Locked]
    public string $resourceUuid;

    public string $fixState = 'fixed';

    /** @var list<string> */
    public array $severities = [];

    /** @var list<string> Image refs, for pages with more than one image. */
    public array $images = [];

    public string $view = 'package';

    public string $search = '';

    public bool $showIgnored = false;

    public int $perPage = 10;

    private ?ResourceFindings $loadedFindings = null;

    public function getListeners(): array
    {
        return $this->teamChannelListeners([
            'ImageScanUpdated' => 'scanUpdated',
        ]);
    }

    public function mount(string $resourceType, string $resourceUuid): void
    {
        abort_unless(in_array($resourceType, ResourceScans::RESOURCE_TYPES, true), 404);
        $this->resourceType = $resourceType;
        $this->resourceUuid = $resourceUuid;
        $this->resource();
    }

    /**
     * @param  array<string, string>  $event
     */
    public function scanUpdated(array $event = []): void
    {
        if (! in_array((string) data_get($event, 'resourceUuid'), [...$this->findings()->eventUuids(), $this->resourceUuid], true)) {
            $this->skipRender();
        }
    }

    public function updated(string $property): void
    {
        if (in_array($property, ['fixState', 'search', 'view', 'perPage', 'showIgnored'], true)) {
            $this->resetPage();
        }
    }

    public function setFixState(string $state): void
    {
        $this->fixState = array_key_exists($state, self::FIX_STATES) ? $state : 'fixed';
        $this->showIgnored = false;
        $this->resetPage();
    }

    public function toggleSeverity(string $severity): void
    {
        if (! in_array($severity, ResourceFindings::SEVERITIES, true)) {
            return;
        }

        $this->severities = in_array($severity, $this->severities, true)
            ? array_values(array_diff($this->severities, [$severity]))
            : [...$this->severities, $severity];
        $this->resetPage();
    }

    public function toggleImage(string $image): void
    {
        $this->images = in_array($image, $this->images, true)
            ? array_values(array_diff($this->images, [$image]))
            : [...$this->images, $image];
        $this->resetPage();
    }

    public function resetFilters(): void
    {
        $this->severities = [];
        $this->resetPage();
    }

    /**
     * The image picker of the findings toolbar: one image, or every image for ''.
     */
    public function selectImage(string $image): void
    {
        if ($image === '') {
            $this->images = [];
            $this->resetPage();

            return;
        }

        $this->showImageFindings($image);
    }

    /**
     * The "{n} findings" link of an image row: the findings of that image only. The browser opens the section.
     */
    public function showImageFindings(string $image): void
    {
        $refs = $this->findings()->currentScans()->pluck('image_ref')->map(fn ($ref): string => (string) $ref)->unique();
        if (! $refs->contains($image)) {
            return;
        }

        $this->images = [$image];
        $this->showIgnored = false;
        $this->resetPage();
    }

    public function scanNow(): void
    {
        $this->resource();
        $this->dispatch(...StartResourceImageScan::run($this->findings(), auth()->user()));
    }

    /**
     * Stops replacing the image of a Compose service: the next deploy uses the image of the compose file again.
     */
    public function removeImageOverride(string $service): void
    {
        $toast = RemoveComposeImageOverride::run($this->resource(), $service, auth()->user());
        if ($toast !== null) {
            $this->dispatch(...$toast);
        }
    }

    /**
     * Updates the image to a candidate of an action of the main card. The confirmation modal passes the password field
     * last; it is not used.
     *
     * @param  string|null  $ownerUuid  On a service page: the application or database whose scan offers the candidate.
     */
    public function updateImage(string $candidateRef, ?string $ownerUuid = null): bool
    {
        $this->resource();
        $this->dispatch(...UpdateImageFromSecurityCard::run($this->findings(), $candidateRef, $ownerUuid, auth()->user()));

        return true;
    }

    /**
     * Runs a merged service update ("Update n8n and n8n runners to 2.10.4."): every image of the action in one change
     * and one restart. The action is looked up again from the current status by its key.
     */
    public function updateImages(string $actionKey): bool
    {
        $this->resource();
        $this->dispatch(...UpdateImageFromSecurityCard::make()->handleMerged($this->findings(), $actionKey, auth()->user()));

        return true;
    }

    /**
     * Rebuilds the running commit of the app without cache and redeploys it (spec 15.5 `rebuild`), on the server and
     * destination of the deployment that runs now.
     */
    public function rebuild(): bool
    {
        $this->dispatch(...RebuildRunningCommit::run($this->resource(), auth()->user()));

        return true;
    }

    /**
     * Ignores a vulnerability ID or all vulnerabilities of a package.
     *
     * @param  string  $kind  vulnerability|package
     * @param  string  $scope  resource|team
     * @param  string  $expires  30|90|never (days)
     * @param  string|null  $ownerUuid  On a service page: the application or database the finding belongs to.
     */
    public function ignore(string $target, string $kind, string $scope, string $expires, string $reason, ?string $ownerUuid = null): bool
    {
        $this->resource();
        try {
            IgnoreImageScanFinding::run($this->findings(), $target, $kind, $scope, $expires, $reason, $ownerUuid, auth()->user());
        } catch (ValidationException $e) {
            // The ignore modal does not render server errors, so the first error is a toast too.
            $this->dispatch('error', $e->validator->errors()->first());

            throw $e;
        }
        $this->dispatch('success', 'Ignored');

        return true;
    }

    /**
     * Loads the resource from the locked identifiers, only in the user's teams, and checks that the user may see it.
     */
    private function resource(): Model
    {
        return $this->findings()->resource;
    }

    private function findings(): ResourceFindings
    {
        return $this->loadedFindings ??= new ResourceFindings(ResourceFindings::find($this->resourceType, $this->resourceUuid, auth()->user()));
    }

    /**
     * @param  list<mixed>  $items
     */
    private function paginate(array $items): LengthAwarePaginator
    {
        $this->perPage = max(1, min(100, $this->perPage));
        $lastPage = max(1, (int) ceil(count($items) / $this->perPage));
        $page = max(1, min((int) $this->getPage(), $lastPage));
        if ($page !== (int) $this->getPage()) {
            $this->setPage($page);
        }

        return new LengthAwarePaginator(
            collect($items)->forPage($page, $this->perPage)->values(),
            count($items),
            $this->perPage,
            $page,
        );
    }

    /**
     * The findings that the list shows on all its pages: the ignored ones, or the current fix state, with the filters,
     * worst first. The By package view groups these rows.
     *
     * @return list<array<string, mixed>>
     */
    private function shownRows(): array
    {
        $this->fixState = array_key_exists($this->fixState, self::FIX_STATES) ? $this->fixState : 'fixed';

        return $this->findings()->shownRows($this->fixState, $this->showIgnored, $this->severities, $this->images, $this->search);
    }

    /**
     * The shown findings as text for the clipboard: a Markdown table or the IDs.
     */
    public function copyList(string $format): string
    {
        abort_unless(in_array($format, ['markdown', 'ids'], true), 404);
        abort_if($this->offState($this->resource(), ImageScanPolicyResolver::for($this->resource())->scanServer) !== null, 404);
        $this->skipRender();

        return $this->findings()->copyText($format, $this->shownRows(), $this->fixState, $this->showIgnored);
    }

    /**
     * Downloads the shown findings as CSV or JSON.
     */
    public function downloadList(string $format): StreamedResponse
    {
        abort_unless(in_array($format, ['csv', 'json'], true), 404);
        $resource = $this->resource();
        abort_if($this->offState($resource, ImageScanPolicyResolver::for($resource)->scanServer) !== null, 404);

        return $this->findings()->download($format, $this->shownRows(), $this->resourceType);
    }

    /**
     * The page state before results: instance off, server off, or app scan off.
     */
    private function offState(Model $resource, ?Server $server): ?string
    {
        return ImageScanPolicyResolver::offState($resource, $server);
    }

    public function render(): View
    {
        $base = $this->findings()->base(auth()->user());
        if ($base['offState'] !== null) {
            return view('livewire.image-scan.vulnerabilities', $base);
        }

        $this->view = in_array($this->view, ResourceFindings::VIEWS, true) ? $this->view : 'package';
        $this->fixState = array_key_exists($this->fixState, self::FIX_STATES) ? $this->fixState : 'fixed';
        $results = $this->findings()->results(auth()->user(), $base['canUpdate'], $this->fixState, $this->showIgnored, $this->severities, $this->images, $this->search, $this->view);
        $items = $this->paginate($results['listItems']);
        unset($results['listItems']);

        return view('livewire.image-scan.vulnerabilities', [...$base, ...$results, 'items' => $items]);
    }
}

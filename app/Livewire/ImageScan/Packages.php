<?php

namespace App\Livewire\ImageScan;

use App\Services\ImageScan\ResourcePackages;
use App\Services\ImageScan\ResourceScans;
use App\Traits\ListensToTeamChannel;
use Illuminate\Contracts\View\View;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Pagination\LengthAwarePaginator;
use Livewire\Attributes\Locked;
use Livewire\Component;
use Livewire\WithPagination;

/**
 * The packages of the images a resource runs, from the stored package lists, with the SBOM downloads.
 */
class Packages extends Component
{
    use AuthorizesRequests;
    use ListensToTeamChannel;
    use WithPagination;

    private const PAGE_NAME = 'packagesPage';

    #[Locked]
    public string $resourceType;

    #[Locked]
    public string $resourceUuid;

    public string $search = '';

    /** @var list<string> */
    public array $types = [];

    /** @var list<string> Image refs, for pages with more than one image. */
    public array $images = [];

    public int $perPage = 10;

    private ?Model $loadedResource = null;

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
        $uuids = ResourceScans::owners($this->resource())
            ->map(fn (Model $owner): string => (string) $owner->getAttribute('uuid'))
            ->push($this->resourceUuid);

        if (! $uuids->contains((string) data_get($event, 'resourceUuid'))) {
            $this->skipRender();
        }
    }

    public function updated(string $property): void
    {
        if (in_array($property, ['search', 'perPage'], true)) {
            $this->resetPage(self::PAGE_NAME);
        }
    }

    public function toggleType(string $type): void
    {
        $this->types = in_array($type, $this->types, true)
            ? array_values(array_diff($this->types, [$type]))
            : [...$this->types, $type];
        $this->resetPage(self::PAGE_NAME);
    }

    public function toggleImage(string $image): void
    {
        $this->images = in_array($image, $this->images, true)
            ? array_values(array_diff($this->images, [$image]))
            : [...$this->images, $image];
        $this->resetPage(self::PAGE_NAME);
    }

    /**
     * The packages of one image only, or of all images for an empty image.
     */
    public function showImage(string $image = ''): void
    {
        $this->images = $image === '' ? [] : [$image];
        $this->resetPage(self::PAGE_NAME);
    }

    public function resetFilters(): void
    {
        $this->types = [];
        $this->resetPage(self::PAGE_NAME);
    }

    private function resource(): Model
    {
        if ($this->loadedResource !== null) {
            return $this->loadedResource;
        }

        $user = auth()->user();
        abort_unless($user !== null, 403);

        $resource = ResourceScans::find($this->resourceType, $this->resourceUuid, $user->teams->pluck('id')->all());
        abort_unless($resource instanceof Model, 404);
        $this->authorize('view', $resource);

        return $this->loadedResource = $resource;
    }

    public function render(): View
    {
        $list = ResourcePackages::for($this->resource(), $this->resourceType, $this->search, $this->types, $this->images);
        $this->images = $list['images'];
        $filtered = $list['filtered'];

        $this->perPage = max(1, min(100, $this->perPage));
        $lastPage = max(1, (int) ceil($filtered->count() / $this->perPage));
        $page = max(1, min((int) $this->getPage(self::PAGE_NAME), $lastPage));
        if ($page !== (int) $this->getPage(self::PAGE_NAME)) {
            $this->setPage($page, self::PAGE_NAME);
        }

        return view('livewire.image-scan.packages', [
            'scans' => $list['scans'],
            'total' => $list['total'],
            'items' => new LengthAwarePaginator($filtered->forPage($page, $this->perPage)->values(), $filtered->count(), $this->perPage, $page, ['pageName' => self::PAGE_NAME]),
            'typeOptions' => $list['typeOptions'],
            'imageOptions' => $list['imageOptions'],
            'showsImage' => $list['showsImage'],
            'truncated' => $list['truncated'],
            'downloads' => $list['downloads'],
        ]);
    }
}

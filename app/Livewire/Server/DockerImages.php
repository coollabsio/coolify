<?php

namespace App\Livewire\Server;

use App\Actions\Server\DeleteDockerImage;
use App\Actions\Server\ListDockerImages;
use App\Models\Server;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Pagination\LengthAwarePaginator;
use Livewire\Attributes\Locked;
use Livewire\Component;
use Livewire\WithPagination;

class DockerImages extends Component
{
    use AuthorizesRequests;
    use WithPagination;

    public Server $server;

    public array $parameters = [];

    /**
     * Images read from the server. Deletion checks container usage against this list.
     */
    #[Locked]
    public array $images = [];

    public ?array $usage = null;

    public string $search = '';

    public bool $loaded = false;

    public int $perPage = 10;

    /**
     * Column sort such as "size_desc". Empty keeps the order of `docker image ls` (newest first).
     */
    public string $sort = '';

    public function updatedSearch(): void
    {
        $this->resetPage();
    }

    public function updatedPerPage(): void
    {
        $this->perPage = max(1, min(100, $this->perPage));
        $this->resetPage();
    }

    public function setSort(string $sort): void
    {
        if (! array_key_exists(str($sort)->beforeLast('_')->value(), $this->sortColumns())
            || ! in_array(str($sort)->afterLast('_')->value(), ['asc', 'desc'], true)) {
            return;
        }

        $this->sort = $sort;
        $this->resetPage();
    }

    /**
     * @return array<string, \Closure(array): mixed>
     */
    private function sortColumns(): array
    {
        return [
            'repository' => fn (array $image) => $image['repository'].':'.$image['tag'],
            'tag' => fn (array $image) => $image['tag'],
            'id' => fn (array $image) => $image['short_id'],
            'created' => fn (array $image) => $image['created_at'] ?? 0,
            'size' => fn (array $image) => $image['size_bytes'] ?? 0,
            'used' => fn (array $image) => implode(', ', $image['containers']),
        ];
    }

    public function mount(string $server_uuid)
    {
        try {
            $this->server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
            $this->authorize('view', $this->server);
            $this->parameters = get_route_parameters();
        } catch (\Throwable) {
            return redirect()->route('server.index');
        }
    }

    public function load(): void
    {
        $this->authorize('view', $this->server);
        try {
            if (! $this->server->isFunctional()) {
                return;
            }
            $list = ListDockerImages::run($this->server);
            $this->images = $list['images'];
            $this->usage = $list['usage'];
        } catch (\Throwable $e) {
            handleError($e, $this);
        } finally {
            $this->loaded = true;
        }
    }

    public function delete(string $reference, string $password = ''): void
    {
        try {
            $this->authorize('update', $this->server);
            DeleteDockerImage::run($this->server, $this->images, $reference);
            $this->dispatch('success', "Deleted {$reference}.");
            $this->load();
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function render()
    {
        $search = trim($this->search);
        $images = collect($this->images);
        if ($search !== '') {
            $images = $images->filter(fn (array $image) => str($image['repository'].':'.$image['tag'].' '.$image['short_id'])
                ->contains($search, ignoreCase: true));
        }

        $column = $this->sortColumns()[str($this->sort)->beforeLast('_')->value()] ?? null;
        if ($column) {
            $images = $images->sortBy(
                fn (array $image) => [$column($image), $image['reference']],
                descending: str($this->sort)->endsWith('_desc'),
            );
        }

        $this->perPage = max(1, min(100, $this->perPage));
        $lastPage = max(1, (int) ceil($images->count() / $this->perPage));
        $page = max(1, min((int) $this->getPage(), $lastPage));
        if ($page !== $this->getPage()) {
            $this->setPage($page);
        }

        return view('livewire.server.docker-images', [
            // Not "images": Livewire shares public properties with the view, so that name is
            // already taken by the unfiltered array.
            'visibleImages' => new LengthAwarePaginator(
                $images->forPage($page, $this->perPage)->values(),
                $images->count(),
                $this->perPage,
                $page,
            ),
        ]);
    }
}

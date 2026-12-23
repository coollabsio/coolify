<?php

namespace App\Livewire;

use App\Actions\Dashboard\LoadDashboard;
use App\Livewire\Dashboard\ClusterMap;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\TeamInvitation;
use App\Services\Access\AccessResolver;
use App\Support\RemembersCanvasView;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Livewire\Attributes\Locked;
use Livewire\Component;

class Dashboard extends Component
{
    use AuthorizesRequests;
    use RemembersCanvasView;

    /** The dashboard shows only the first servers of the sorted list. */
    public const ITEM_LIMIT = LoadDashboard::ITEM_LIMIT;

    public Collection $servers;

    public Collection $privateKeys;

    #[Locked]
    public string $serverSort = 'name-asc';

    /**
     * Members limited to some projects do not see team-level sections such as servers.
     */
    #[Locked]
    public bool $showsTeamSections = true;

    public function mount()
    {
        $this->showsTeamSections = app(AccessResolver::class)->coversWholeTeam(auth()->user(), currentTeam()->id);

        if ($this->showsTeamSections && $this->prefersCanvasView('dashboard')) {
            $this->redirectRoute('dashboard.canvas', navigate: true);

            return;
        }

        $this->privateKeys = $this->showsTeamSections ? PrivateKey::ownedByCurrentTeamCached() : collect();
        $this->servers = $this->showsTeamSections ? Server::ownedByCurrentTeamCached() : collect();
    }

    /**
     * Livewire restores the lists from the snapshot on every request after the page load, without a team check.
     * A page that is still open must stop working for a user who is no longer in the team of these records.
     */
    public function hydrate(): void
    {
        foreach ($this->servers as $server) {
            $this->authorize('view', $server);
        }
    }

    public function render()
    {
        $dashboardServers = $this->sortedServers()->take(self::ITEM_LIMIT);

        return view('livewire.dashboard', [
            'clusterMapAvailable' => ClusterMap::isAvailableForCurrentTeam(),
            'pendingInvitations' => $this->pendingInvitations(),
            'starredResources' => $this->starredResources(),
            'dashboardServers' => $dashboardServers,
            'serverStatuses' => $dashboardServers->mapWithKeys(fn (Server $server) => [$server->id => $this->serverStatus($server)]),
        ]);
    }

    public function setServerSort(string $sort): void
    {
        if (LoadDashboard::isValidSort($sort, LoadDashboard::SERVER_SORT_COLUMNS)) {
            $this->serverSort = $sort;
        }
    }

    public function unstar(int $starId): void
    {
        LoadDashboard::make()->unstar(auth()->user(), $starId);
    }

    /**
     * Saves the order of the starred cards after a drag and drop. Stars of other teams keep their positions.
     *
     * @param  list<int>  $starIds
     */
    public function reorderStars(array $starIds): void
    {
        LoadDashboard::make()->reorderStars(auth()->user(), $starIds);
    }

    /**
     * Resources the user starred, in the current team, that the user can still see, in the order the user chose.
     *
     * @return Collection<int, array{star_id: int, resource: Model, name: string, context: string, href: string}>
     */
    private function starredResources(): Collection
    {
        return LoadDashboard::make()->starredResources(auth()->user(), currentTeam()->id, $this->showsTeamSections);
    }

    /**
     * @return array{0: string, 1: 'success'|'warning'|'error'} label and badge type
     */
    private function serverStatus(Server $server): array
    {
        return LoadDashboard::serverStatus($server);
    }

    /**
     * @return Collection<int, Server>
     */
    private function sortedServers(): Collection
    {
        return LoadDashboard::sortServers($this->servers, $this->serverSort);
    }

    /**
     * Unexpired invitations for the user's email to teams the user has not joined yet.
     *
     * Uses hasExpired() instead of isValid() so rendering never deletes invitations or users.
     * An account that an invitation created sees none: it accepts only with the link that the invitation sent.
     *
     * @return Collection<int, TeamInvitation>
     */
    private function pendingInvitations(): Collection
    {
        return LoadDashboard::make()->pendingInvitations(auth()->user());
    }
}

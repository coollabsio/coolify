<?php

namespace App\Livewire;

use App\Actions\Dashboard\LoadDashboard;
use App\Livewire\Concerns\RemembersCanvasView;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\TeamInvitation;
use App\Services\Access\AccessResolver;
use App\Services\ImageScan\TeamVulnerabilities;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Livewire\Attributes\Locked;
use Livewire\Component;

class Dashboard extends Component
{
    use AuthorizesRequests;
    use RemembersCanvasView;

    /** The dashboard shows only the first projects and servers of the sorted lists. */
    public const ITEM_LIMIT = LoadDashboard::ITEM_LIMIT;

    public Collection $projects;

    public Collection $servers;

    public Collection $privateKeys;

    #[Locked]
    public string $projectSort = 'name-asc';

    #[Locked]
    public string $serverSort = 'name-asc';

    /**
     * Members limited to some projects do not see team-level sections such as servers.
     */
    #[Locked]
    public bool $showsTeamSections = true;

    /**
     * UUIDs of the resources the user can see that need a security update now (update_now).
     *
     * @var list<string>
     */
    #[Locked]
    public array $securityUpdateNow = [];

    public function mount()
    {
        $this->showsTeamSections = app(AccessResolver::class)->coversWholeTeam(auth()->user(), currentTeam()->id);

        if ($this->showsTeamSections && $this->prefersCanvasView('dashboard')) {
            $this->redirectRoute('dashboard.canvas', navigate: true);

            return;
        }

        $this->securityUpdateNow = TeamVulnerabilities::updateNowResources(currentTeam()->id);
        $this->privateKeys = $this->showsTeamSections ? PrivateKey::ownedByCurrentTeamCached() : collect();
        $this->servers = $this->showsTeamSections ? Server::ownedByCurrentTeamCached() : collect();
        $this->projects = LoadDashboard::make()->projects();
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

        foreach ($this->projects as $project) {
            $this->authorize('view', $project);
        }
    }

    public function render()
    {
        $dashboardProjects = $this->sortedProjects()->take(self::ITEM_LIMIT);
        $dashboardServers = $this->sortedServers()->take(self::ITEM_LIMIT);

        return view('livewire.dashboard', [
            'pendingInvitations' => $this->pendingInvitations(),
            'starredResources' => $this->starredResources(),
            'dashboardProjects' => $dashboardProjects,
            'dashboardServers' => $dashboardServers,
            'projectResourceCounts' => $dashboardProjects->mapWithKeys(fn (Project $project) => [$project->id => $this->projectResourceCount($project)]),
            'serverStatuses' => $dashboardServers->mapWithKeys(fn (Server $server) => [$server->id => $this->serverStatus($server)]),
        ]);
    }

    public function setProjectSort(string $sort): void
    {
        if (LoadDashboard::isValidSort($sort, LoadDashboard::PROJECT_SORT_COLUMNS)) {
            $this->projectSort = $sort;
        }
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

    private function projectResourceCount(Project $project): int
    {
        return LoadDashboard::projectResourceCount($project);
    }

    /**
     * @return array{0: string, 1: 'success'|'warning'|'error'} label and badge type
     */
    private function serverStatus(Server $server): array
    {
        return LoadDashboard::serverStatus($server);
    }

    /**
     * @return Collection<int, Project>
     */
    private function sortedProjects(): Collection
    {
        return LoadDashboard::sortProjects($this->projects, $this->projectSort);
    }

    /**
     * @return Collection<int, Server>
     */
    private function sortedServers(): Collection
    {
        return LoadDashboard::sortServers($this->servers, $this->serverSort);
    }

    /**
     * "1 resource needs a security update now." / "3 resources need a security update now."
     */
    public static function securityCalloutTitle(int $count): string
    {
        return $count === 1
            ? '1 resource needs a security update now.'
            : "{$count} resources need a security update now.";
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

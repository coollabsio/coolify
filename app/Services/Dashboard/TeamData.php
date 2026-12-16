<?php

namespace App\Services\Dashboard;

use App\Models\Team;
use App\Services\Backups\TeamBackups;
use App\Services\ImageScan\TeamVulnerabilities;
use App\Services\Security\TeamSecurity;
use Illuminate\Container\Attributes\Scoped;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Collection;

/**
 * The team data that the dashboard tabs and their pages share. Scoped to the request, so one page load reads each
 * loader once: the tab counts and the page body use the same result. The results are for the user of the request.
 */
#[Scoped]
final class TeamData
{
    /** @var array<int, TeamBackups> Keyed by team ID. */
    private array $backups = [];

    /** @var array<int, TeamSecurity> Keyed by team ID. */
    private array $security = [];

    /** @var array<int, Collection<int, Model>> Keyed by team ID. */
    private array $updateNowResources = [];

    public function backups(int $teamId): TeamBackups
    {
        return $this->backups[$teamId] ??= TeamBackups::load($teamId);
    }

    public function security(Team $team): TeamSecurity
    {
        return $this->security[$team->id] ??= TeamSecurity::load($team, $this->updateNowResources($team->id));
    }

    /**
     * @return Collection<int, Model>
     */
    public function updateNowResources(int $teamId): Collection
    {
        return $this->updateNowResources[$teamId] ??= TeamVulnerabilities::updateNowResourceModels($teamId);
    }
}

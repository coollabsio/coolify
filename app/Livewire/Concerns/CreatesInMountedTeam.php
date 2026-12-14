<?php

namespace App\Livewire\Concerns;

use Livewire\Attributes\Locked;
use RuntimeException;

/**
 * Keeps a create form on the team that it was opened for.
 *
 * The session team can change while the form stays open, for example after the user switches teams in another
 * tab or opens a direct link to a record of another team. A submit then refuses to create the record, so a
 * credential entered for one team never lands in another team. The create policy is checked at submit against
 * the session team, which is then the same team.
 */
trait CreatesInMountedTeam
{
    #[Locked]
    public ?int $mountedTeamId = null;

    public function mountCreatesInMountedTeam(): void
    {
        $this->mountedTeamId = currentTeam()?->id;
    }

    /**
     * @throws RuntimeException when the session team is no longer the team that the form was opened for
     */
    protected function mountedTeamId(): int
    {
        $sessionTeamId = currentTeam()?->id;
        if ($this->mountedTeamId === null || $sessionTeamId !== $this->mountedTeamId) {
            throw new RuntimeException('You switched to another team after this page was opened. Nothing was created. Reload the page and try again.');
        }

        return $this->mountedTeamId;
    }
}

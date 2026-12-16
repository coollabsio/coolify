<?php

namespace App\Livewire\Server\New\Concerns;

use App\Models\CloudProviderToken;
use Livewire\Attributes\Locked;

/**
 * Keeps a cloud provider create-server form on the team it was opened for.
 *
 * The form lists and uses the cloud provider tokens and cloud-init scripts of the session team, which only
 * team admins may see. mount() checks that once, but the form stays open while the user switches the session
 * team in another tab or loses the admin role. Every later request is rejected when the session is no longer
 * on the team locked at mount, or the user may no longer see that team's cloud provider tokens.
 */
trait AuthorizesCloudProviderAccess
{
    #[Locked]
    public ?int $teamId = null;

    public function mountAuthorizesCloudProviderAccess(): void
    {
        $this->teamId = currentTeam()?->id;
    }

    public function hydrateAuthorizesCloudProviderAccess(): void
    {
        abort_unless(
            $this->teamId !== null
                && currentTeam()?->id === $this->teamId
                && auth()->user()?->can('viewAny', CloudProviderToken::class),
            403
        );
    }
}

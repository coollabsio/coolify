<?php

namespace App\Services\Access;

use App\Models\CloudInitScript;
use App\Models\CloudProviderToken;
use App\Models\InstanceSettings;
use App\Models\IntegrationToken;
use App\Models\PersonalAccessToken;
use App\Models\PrivateKey;
use App\Models\User;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\Gate;
use Livewire\Component;
use Livewire\Drawer\Utils;

/**
 * Checks the records of an open page again on every Livewire update.
 *
 * Livewire restores the models in public properties from the snapshot by primary key, without a team condition,
 * and runs no `mount()` and no route middleware on an update. A user who was removed from the team of a record,
 * or who lost the grant on it, must not keep reading or changing it from a page that is still open. Every
 * public model property whose class has a policy must pass `view`. A component without such a record (global
 * search, profile, team switch) is not affected. Lists (collections) are not checked here: a list page drops
 * records that left the team, and the components that keep a list from the snapshot check it in `hydrate()`.
 */
final class AuthorizeLivewireRecords
{
    /** Records with a policy that are not records of a team. Their components check access themselves. */
    private const NOT_TEAM_RECORDS = [
        InstanceSettings::class,
        PersonalAccessToken::class,
    ];

    /** Records whose `view` ability needs a team admin. A member of the team can still hold them on a page. */
    private const TEAM_MEMBERSHIP_ONLY = [
        CloudInitScript::class,
        CloudProviderToken::class,
        IntegrationToken::class,
        PrivateKey::class,
    ];

    /**
     * @throws AuthorizationException when the user can no longer view a record of the component
     */
    public function __invoke(Component $component): void
    {
        $user = auth()->user();

        foreach ($this->records($component) as $record) {
            if (! $this->allows($user, $record)) {
                throw new AuthorizationException('You no longer have access to this page. Reload the page.');
            }
        }
    }

    /**
     * @return iterable<Model>
     */
    private function records(Component $component): iterable
    {
        foreach (Utils::getPublicPropertiesDefinedOnSubclass($component) as $value) {
            if ($value instanceof Model && $value->exists && $this->isTeamRecord($value)) {
                yield $value;
            }
        }
    }

    private function isTeamRecord(Model $record): bool
    {
        foreach (self::NOT_TEAM_RECORDS as $class) {
            if ($record instanceof $class) {
                return false;
            }
        }

        return Gate::getPolicyFor($record) !== null;
    }

    private function allows(?User $user, Model $record): bool
    {
        if ($user === null) {
            return false;
        }

        foreach (self::TEAM_MEMBERSHIP_ONLY as $class) {
            if ($record instanceof $class) {
                return $user->teams()->where('teams.id', (int) $record->getAttribute('team_id'))->exists();
            }
        }

        return Gate::forUser($user)->allows('view', $record);
    }
}

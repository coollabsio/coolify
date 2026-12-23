<?php

namespace App\Actions\Team;

use App\Enums\AccessLevel;
use App\Enums\AccessScope;
use App\Models\Team;
use App\Models\User;
use App\Services\Access\AccessResolver;
use App\Services\Access\Grant;
use App\Services\Access\MemberAccess;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Save of the access editor on Team > Members (Livewire\Team\Member\Access and Web\Team\TeamMemberController, which
 * authorize `manageMembers` on the team first): stores the grants of a member with the `member` role.
 */
class SaveTeamMemberAccess
{
    use AsAction;

    /**
     * @param  list<Grant>  $grants  the result of validatedGrants()
     */
    public function handle(Team $team, User $member, array $grants): void
    {
        $member->teams()->updateExistingPivot($team->id, ['access' => json_encode(Grant::listToArray($grants))]);
        app(AccessResolver::class)->flush();

        auditLog('ui.team_member.access_updated', [
            'team_id' => $team->id,
            'member_id' => $member->id,
            'member_name' => $member->name,
            'access' => Grant::listToArray($grants),
        ]);
    }

    /**
     * The grants of the editor rows. A row has targets (`team` or `<scope>:<uuid>` of the team) and levels
     * (AccessLevel name => checked); each target of a row gets the levels of the row.
     *
     * @param  array<int|string, mixed>  $rows
     * @return list<Grant>
     *
     * @throws ValidationException with `grants.<index>.targets` / `grants.<index>.levels`
     */
    public static function validatedGrants(int $teamId, array $rows): array
    {
        $validTargets = MemberAccess::validTargets($teamId);
        $grants = [];
        $errors = [];
        foreach ($rows as $index => $row) {
            $row = is_array($row) ? $row : [];
            $targets = array_values(array_unique(array_map('strval', array_filter((array) ($row['targets'] ?? []), 'is_scalar'))));
            $levels = array_values(array_filter(AccessLevel::cases(), fn (AccessLevel $level) => (bool) (((array) ($row['levels'] ?? []))[$level->name] ?? false)));

            if ($targets === [] || array_diff($targets, $validTargets) !== []) {
                $errors["grants.{$index}.targets"] = 'Choose at least one scope in this team.';
            }
            if ($levels === []) {
                $errors["grants.{$index}.levels"] = 'Choose at least one level.';
            }
            if (isset($errors["grants.{$index}.targets"]) || isset($errors["grants.{$index}.levels"])) {
                continue;
            }

            foreach ($targets as $target) {
                [$scope, $uuid] = $target === 'team' ? ['team', null] : explode(':', $target, 2);
                $grants[] = new Grant(AccessScope::from($scope), $uuid, $levels);
            }
        }
        if ($errors !== []) {
            throw ValidationException::withMessages($errors);
        }

        return $grants;
    }
}

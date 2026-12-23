<?php

namespace App\Http\Controllers\Web\Team;

use App\Actions\Team\ChangeTeamMemberRole;
use App\Actions\Team\CreateTeamInvitation;
use App\Actions\Team\RemoveTeamMember;
use App\Actions\Team\RevokeTeamInvitation;
use App\Actions\Team\SaveTeamMemberAccess;
use App\Enums\AccessLevel;
use App\Enums\Role;
use App\Http\Controllers\Controller;
use App\Models\Team;
use App\Models\TeamInvitation;
use App\Models\User;
use App\Services\Access\AccessResolver;
use App\Services\Access\Grant;
use App\Services\Access\MemberAccess;
use App\Support\TeamLayout;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Illuminate\Support\Str;
use Illuminate\Validation\Rule;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of Team > Members (Livewire\Team\Member\Index with the rows of Livewire\Team\Member,
 * the access editor Livewire\Team\Member\Access, Livewire\Team\InviteLink, and Livewire\Team\Invitations).
 *
 * Any member opens the page for the current team (route middleware access.team-wide). Only an admin or owner of the
 * team sees the 2FA column, the access summaries, the access editor (`manageMembers`), and the invite form and the
 * pending invitations (`manageInvitations`). Each mutation sends the id of the team that the page shows: a team of the
 * user, else 404. It authorizes like the Livewire method on that team and answers JSON `{toast?}`; the page then
 * reloads its props, like the reloadWindow of the Livewire rows.
 */
class TeamMemberController extends Controller
{
    public function index(Request $request): Response
    {
        $user = $request->user();
        $team = currentTeam();
        $canManageMembers = Gate::allows('manageMembers', $team);
        $canManageInvitations = Gate::allows('manageInvitations', $team);

        $members = $team->members()->get();
        $props = [
            'title' => 'Team Members | Coolify',
            'teamLayout' => TeamLayout::props($user, $team),
            'team' => ['id' => $team->id, 'name' => $team->name],
            'authId' => $user->id,
            // Auth::user()->isOwner() / isAdmin() of the rows: the role in the current team.
            'actorRole' => $user->roleInTeam($team->id),
            'canManageMembers' => $canManageMembers,
            'canManageInvitations' => $canManageInvitations,
            'members' => $members->map(fn (User $member): array => [
                'id' => $member->id,
                'name' => $member->name,
                'email' => $member->email,
                'role' => data_get($member, 'pivot.role'),
                'roleRank' => Role::tryFrom((string) data_get($member, 'pivot.role'))?->rank() ?? 0,
                'avatarUrl' => $member->avatar_path ? profile_avatar_url($member) : null,
                'initial' => Str::upper(Str::substr($member->name ?: $member->email, 0, 1)),
                'twoFactor' => $canManageMembers ? filled($member->two_factor_confirmed_at) : null,
                'accessSummary' => $canManageMembers && data_get($member, 'pivot.role') === Role::MEMBER->value
                    ? MemberAccess::summary(data_get($member, 'pivot.access')) : null,
                // Access::openFor(): the rows of the editor.
                'accessRows' => $canManageMembers && data_get($member, 'pivot.role') === Role::MEMBER->value
                    ? $this->editorRows(data_get($member, 'pivot.access') === null ? AccessResolver::defaultMemberGrants() : Grant::listFrom(data_get($member, 'pivot.access')))
                    : null,
            ])->values()->all(),
            'membersWithoutTwoFactorCount' => $canManageMembers ? $members->whereNull('two_factor_confirmed_at')->count() : null,
            'accessEditor' => $canManageMembers || $canManageInvitations ? $this->accessEditor($team) : null,
            'invite' => $canManageInvitations ? $this->inviteForm($user, $team) : null,
            'invitations' => $canManageInvitations ? $this->invitations($team) : null,
        ];

        return Inertia::render('Team/Members', $props);
    }

    /** Make owner / Make admin / Make member of a row (Livewire\Team\Member). */
    public function updateRole(Request $request): JsonResponse
    {
        $team = $this->team($request);
        $data = Validator::make($request->all(), [
            'memberId' => ['required', 'integer'],
            'role' => ['required', Rule::enum(Role::class)],
        ])->validate();
        $member = $this->member($team, (int) $data['memberId']);

        try {
            $this->authorize('manageMembers', $team);
            ChangeTeamMemberRole::run($team, $request->user(), $member, Role::from($data['role']));
        } catch (\Exception $e) {
            return $this->toast('error', $e->getMessage());
        }

        return response()->json([]);
    }

    /** Remove member of a row (Livewire\Team\Member::remove()). */
    public function destroy(Request $request): JsonResponse
    {
        $team = $this->team($request);
        $data = Validator::make($request->all(), ['memberId' => ['required', 'integer']])->validate();
        $member = $this->member($team, (int) $data['memberId']);

        try {
            $this->authorize('manageMembers', $team);
            RemoveTeamMember::run($team, $request->user(), $member);
        } catch (\Exception $e) {
            return $this->toast('error', $e->getMessage());
        }

        return response()->json([]);
    }

    /**
     * Save of the access editor for a member (Livewire\Team\Member\Access::save()). A wrong row answers 422 with
     * `grants.<index>.targets` / `grants.<index>.levels`, which the editor shows.
     */
    public function updateAccess(Request $request): JsonResponse
    {
        $team = $this->team($request);
        $data = Validator::make($request->all(), [
            'memberId' => ['required', 'integer'],
            'grants' => ['present', 'array'],
        ])->validate();
        $this->authorize('manageMembers', $team);

        $member = $team->members()->whereKey((int) $data['memberId'])->first();
        abort_if($member === null || $member->pivot->role !== Role::MEMBER->value, 404);
        $grants = SaveTeamMemberAccess::validatedGrants($team->id, $data['grants']);
        SaveTeamMemberAccess::run($team, $member, $grants);

        return $this->toast('success', 'Access saved.');
    }

    /**
     * Save of the access editor for the invite form (Access::save() with forInvitation): checks the rows and answers
     * the grants and their summary, which the form sends with the invitation. Stores nothing.
     */
    public function invitationAccess(Request $request): JsonResponse
    {
        $team = $this->team($request);
        $data = Validator::make($request->all(), ['grants' => ['present', 'array']])->validate();
        $this->authorize('manageInvitations', $team);

        $access = Grant::listToArray(Grant::listFrom(Grant::listToArray(SaveTeamMemberAccess::validatedGrants($team->id, $data['grants']))));

        return response()->json(['access' => $access, 'summary' => MemberAccess::summary($access), 'rows' => $this->editorRows(Grant::listFrom($access))]);
    }

    /** Generate link / Send email of the invite form (Livewire\Team\InviteLink). */
    public function invite(Request $request): JsonResponse
    {
        $team = $this->team($request);
        $sendEmail = $request->input('via') === 'email';
        $email = $request->input('email');
        $role = $request->input('role');
        $access = $request->input('access');

        try {
            $this->authorize('manageInvitations', $team);
            Validator::make(['email' => $email, 'role' => $role], CreateTeamInvitation::rules())->validate();
            $email = strtolower((string) $email);
            $grants = is_array($access) ? array_values(array_filter($access, 'is_array')) : [];
            $error = CreateTeamInvitation::run($team, $request->user(), $email, (string) $role, $grants, $sendEmail);
        } catch (\Throwable $e) {
            return $this->toast('error', CreateTeamInvitation::errorMessage($e));
        }
        if ($error !== null) {
            return $this->toast('error', $error);
        }

        return $this->toast('success', $sendEmail ? 'Invitation sent via email.' : 'Invitation link generated.');
    }

    /** Revoke invitation (Livewire\Team\Invitations::deleteInvitation()). */
    public function revokeInvitation(Request $request): JsonResponse
    {
        $team = $this->team($request);
        try {
            $this->authorize('manageInvitations', $team);
            RevokeTeamInvitation::run($team, $request->integer('invitationId'));
        } catch (\Exception) {
            return $this->toast('error', 'Invitation not found.');
        }

        return $this->toast('success', 'Invitation revoked.');
    }

    /**
     * The levels, presets, and scopes of the access editor (Access::render()).
     *
     * @return array<string, mixed>
     */
    private function accessEditor(Team $team): array
    {
        $scopeOptions = MemberAccess::scopeOptionsFor($team->id);

        return [
            'isRootTeam' => $team->id === 0,
            'levels' => collect(AccessLevel::cases())->map(fn (AccessLevel $level): array => [
                'name' => $level->name,
                'label' => $level->label(),
                'description' => $level->description(),
                'includes' => array_map(fn (AccessLevel $included) => $included->name, $level->includes()),
            ])->all(),
            'presets' => collect(['viewer', 'developer', 'operator', 'full'])->mapWithKeys(fn (string $preset): array => [
                $preset => $this->editorRows(MemberAccess::presetGrants($preset, '__project__'))[0],
            ])->all(),
            'scopeOptions' => $scopeOptions,
            'projectOptions' => collect($scopeOptions)->filter(fn (array $option) => str_starts_with($option['value'], 'project:'))->values()->all(),
        ];
    }

    /**
     * MemberAccess::rowsFrom() without the random keys; the editor adds its own.
     *
     * @param  list<Grant>  $grants
     * @return list<array{targets: list<string>, levels: array<string, bool>}>
     */
    private function editorRows(array $grants): array
    {
        return array_map(fn (array $row): array => ['targets' => $row['targets'], 'levels' => $row['levels']], MemberAccess::rowsFrom($grants));
    }

    /**
     * The invite form (InviteLink::mount() and its view).
     *
     * @return array<string, mixed>
     */
    private function inviteForm(User $user, Team $team): array
    {
        $grants = Grant::listToArray(AccessResolver::defaultMemberGrants());
        $emailEnabled = is_transactional_emails_enabled();

        return [
            'email' => isDev() ? 'test3@example.com' : '',
            'grants' => $grants,
            'summary' => MemberAccess::summary($grants),
            // Access::openForInvitation(): the rows of the editor.
            'rows' => $this->editorRows(Grant::listFrom($grants)),
            'roleOptions' => array_values(array_filter([
                $user->roleInTeam($team->id) === 'owner' ? ['value' => 'owner', 'label' => 'Owner'] : null,
                ['value' => 'admin', 'label' => 'Admin'],
                ['value' => 'member', 'label' => 'Member'],
            ])),
            'emailEnabled' => $emailEnabled,
            'showEmailWarning' => ! $emailEnabled && isInstanceAdmin(),
        ];
    }

    /**
     * The pending invitations in the loaded order (Livewire\Team\Invitations).
     *
     * @return list<array<string, mixed>>
     */
    private function invitations(Team $team): array
    {
        return TeamInvitation::where('team_id', $team->id)->get()->map(fn (TeamInvitation $invitation): array => [
            'id' => $invitation->id,
            'email' => $invitation->email,
            'via' => $invitation->via,
            'role' => $invitation->role,
            'roleRank' => Role::tryFrom((string) $invitation->role)?->rank() ?? 0,
            'accessSummary' => $invitation->role === 'member' ? MemberAccess::summary($invitation->access) : null,
            'link' => $invitation->link,
        ])->values()->all();
    }

    /**
     * The team that the page was opened for: a team of the user, else 404.
     */
    private function team(Request $request): Team
    {
        $teamId = $request->input('teamId');
        if (! is_numeric($teamId)) {
            throw ValidationException::withMessages(['teamId' => 'The team is missing.']);
        }

        return $request->user()->teams()->whereKey((int) $teamId)->firstOrFail();
    }

    /**
     * A member of the team, else 404.
     */
    private function member(Team $team, int $memberId): User
    {
        return $team->members()->whereKey($memberId)->firstOrFail();
    }

    private function toast(string $type, string $message): JsonResponse
    {
        return response()->json(['toast' => ['type' => $type, 'title' => $type === 'success' ? 'Success' : 'Error', 'description' => e($message)]]);
    }
}

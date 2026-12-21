<?php

namespace App\Actions\Team;

use App\Enums\AccessScope;
use App\Enums\Role;
use App\Models\Team;
use App\Models\TeamInvitation;
use App\Models\User;
use App\Services\Access\Grant;
use App\Services\Access\MemberAccess;
use Illuminate\Notifications\Messages\MailMessage;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\Hash;
use Illuminate\Support\Str;
use Illuminate\Validation\Rule;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Generate link / Send email of "Invite a member" on Team > Members. The Livewire form (Livewire\Team\InviteLink)
 * and its Svelte version (Web\Team\TeamMemberController) authorize `manageInvitations` on the team and validate
 * rules() first.
 */
class CreateTeamInvitation
{
    use AsAction;

    /**
     * @return array<string, mixed>
     */
    public static function rules(): array
    {
        return [
            'email' => 'required|email',
            'role' => ['required', Rule::enum(Role::class)],
        ];
    }

    /**
     * @param  string  $email  lowercase
     * @param  list<array{scope: string, uuid: string|null, levels: list<string>}>  $grants  the access of an invited member
     * @return string|null an error for the toast when the email is a member or has a pending invitation, else null
     *
     * @throws \Throwable for the other errors; the page shows the message as an error toast
     */
    public function handle(Team $team, User $actor, string $email, string $role, array $grants, bool $sendEmail): ?string
    {
        // Prevent privilege escalation: users cannot invite someone with higher privileges
        $userRole = Role::tryFrom((string) $actor->roleInTeam($team->id));
        if (is_null($userRole) || ($userRole === Role::MEMBER && Role::from($role)->gt(Role::MEMBER))) {
            throw new \Exception('Members cannot invite admins or owners.');
        }
        if ($userRole === Role::ADMIN && Role::from($role) === Role::OWNER) {
            throw new \Exception('Admins cannot invite owners.');
        }

        $access = null;
        if ($role === 'member') {
            $grants = Grant::listFrom($grants);
            $validTargets = MemberAccess::validTargets($team->id);
            foreach ($grants as $grant) {
                $target = $grant->scope === AccessScope::Team ? 'team' : "{$grant->scope->value}:{$grant->uuid}";
                if ($grant->levels === [] || ! in_array($target, $validTargets, true)) {
                    throw new \Exception('Choose valid member access.');
                }
            }
            $access = Grant::listToArray($grants);
        }

        $memberEmails = $team->members()->get()->pluck('email');
        if ($memberEmails->contains($email)) {
            return "$email is already a member of ".$team->name.'.';
        }
        $invitation = TeamInvitation::where('team_id', $team->id)->whereEmail($email)->first();
        if (! is_null($invitation)) {
            if ($invitation->isValid()) {
                return "Pending invitation already exists for $email.";
            }
            $invitation->delete();
        }

        // Look up the user after the expired invitation is removed, because that can delete an unused account.
        $uuid = new_public_id(32);
        $link = $this->invitationUrl('team.invitation.show', ['uuid' => $uuid]);
        $user = User::whereEmail($email)->first();

        // A user who never set a password cannot log in, so they get a magic link with a new temporary password.
        if (is_null($user) || $user->canReceiveInvitationLoginFrom($team->id)) {
            $password = Str::password();
            if (is_null($user)) {
                $user = User::forceCreate([
                    'name' => str($email)->before('@'),
                    'email' => $email,
                    'password' => Hash::make($password),
                    'force_password_reset' => true,
                    'created_by_invitation' => true,
                ]);
            } else {
                $user->forceFill(['password' => Hash::make($password)])->save();
            }
            $token = Crypt::encryptString("{$user->email}@@@{$uuid}@@@{$password}");
            $link = $this->invitationUrl('auth.link', ['token' => $token]);
        } elseif ($user->created_by_invitation) {
            // Another inviter can hold the password of this account, so it accepts only with the token of this link.
            $link = $this->invitationUrl('team.invitation.show', ['uuid' => $uuid, 'token' => Str::random(64)]);
        }

        $invitation = TeamInvitation::firstOrCreate([
            'team_id' => $team->id,
            'uuid' => $uuid,
            'email' => $email,
            'role' => $role,
            'link' => $link,
            'via' => $sendEmail ? 'email' : 'link',
        ], ['access' => $access]);
        auditLog('ui.team_invitation.created', [
            'team_id' => $team->id,
            'invitation_uuid' => $invitation->uuid,
            'invitation_email' => $invitation->email,
            'role' => $invitation->role,
            'via' => $invitation->via,
            'access' => $invitation->access,
        ]);
        if ($sendEmail) {
            $mail = new MailMessage;
            $mail->view('emails.invitation-link', [
                'team' => $team->name,
                'invitation_link' => $link,
            ]);
            $mail->subject('You have been invited to '.$team->name.' on '.config('app.name').'.');
            send_user_an_email($mail, $email);
        }

        return null;
    }

    /**
     * The toast of a failed invitation, as handleError() of the Livewire form builds it.
     */
    public static function errorMessage(\Throwable $e): string
    {
        $message = $e->getMessage();
        if ($e->getCode() === '23505') {
            $message = 'Invitation already sent.';
        }

        try {
            $result = handleError(error: $e, customErrorMessage: $message);
        } catch (\Exception $handled) {
            return $handled->getMessage();
        }

        return is_string($result) ? $result : $message;
    }

    /**
     * Build the link from the instance URL, not from the request host, which a client can set.
     *
     * @param  array<string, mixed>  $parameters
     */
    private function invitationUrl(string $routeName, array $parameters): string
    {
        return rtrim(base_url(), '/').route($routeName, $parameters, false);
    }
}

<?php

namespace App\Http\Controllers;

use App\Events\TestEvent;
use App\Exceptions\NoEmailSettingsException;
use App\Models\TeamInvitation;
use App\Models\User;
use App\Providers\RouteServiceProvider;
use App\Support\UiStack;
use Illuminate\Auth\Events\Verified;
use Illuminate\Contracts\Encryption\DecryptException;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Foundation\Validation\ValidatesRequests;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Routing\Controller as BaseController;
use Illuminate\Support\Facades\Auth;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Hash;
use Illuminate\Support\Facades\Password;
use Illuminate\Support\Facades\RateLimiter;
use Illuminate\Support\Str;
use Inertia\Inertia;
use Inertia\Response as InertiaResponse;
use Laravel\Fortify\Contracts\SuccessfulPasswordResetLinkRequestResponse;
use Laravel\Fortify\Fortify;

class Controller extends BaseController
{
    use AuthorizesRequests, ValidatesRequests;

    public function realtime_test()
    {
        if (auth()->user()?->currentTeam()->id !== 0) {
            return redirect(RouteServiceProvider::HOME);
        }
        TestEvent::dispatch(currentTeam()->id);

        return 'Look at your other tab.';
    }

    public function verify(Request $request): View|InertiaResponse
    {
        $request->attributes->set(UiStack::HAS_TWO_STACKS_ATTRIBUTE, true);
        if (UiStack::forRequest($request) !== UiStack::SVELTE) {
            return view('auth.verify-email');
        }

        return Inertia::render('Auth/VerifyEmail', ['title' => 'Coolify']);
    }

    /**
     * The "Resend verification email" button of the Svelte page (Livewire\VerifyEmail::again()):
     * one email for each user every 5 minutes.
     */
    public function resendVerificationEmail(Request $request): JsonResponse
    {
        $user = $request->user();
        // One email per 5 minutes per user and per IP (Livewire\VerifyEmail limits per component and IP).
        $keys = ['verify-email-resend:'.$user->id, 'verify-email-resend-ip:'.client_ip($request)];
        foreach ($keys as $key) {
            if (RateLimiter::tooManyAttempts($key, 1)) {
                $seconds = RateLimiter::availableIn($key);

                return response()->json(['toast' => ['type' => 'error', 'title' => "Too many requests. Please try again in {$seconds} seconds."]], 429);
            }
        }
        foreach ($keys as $key) {
            RateLimiter::hit($key, 300);
        }

        try {
            $user->sendVerificationEmail();
        } catch (NoEmailSettingsException $e) {
            return response()->json(['toast' => ['type' => 'error', 'title' => $e->getMessage()]], 422);
        } catch (\Throwable $e) {
            report($e);

            // handleError(): the message of the exception.
            return response()->json(['toast' => ['type' => 'error', 'title' => $e->getMessage()]], 500);
        }

        return response()->json(['toast' => ['type' => 'success', 'title' => 'Email verification link sent!']]);
    }

    public function email_verify(Request $request)
    {
        if (! $request->hasValidSignature()) {
            abort(403);
        }

        $user = auth()->user();
        if (! $user) {
            abort(403);
        }

        if (! hash_equals((string) $request->route('id'), (string) $user->getKey())) {
            abort(403);
        }

        if (! hash_equals((string) $request->route('hash'), hash('sha256', $user->getEmailForVerification()))) {
            abort(403);
        }

        if (! $user->hasVerifiedEmail()) {
            $user->markEmailAsVerified();
            event(new Verified($user));
        }

        return redirect(RouteServiceProvider::HOME);
    }

    public function forgot_password(Request $request)
    {
        if (is_transactional_emails_enabled()) {
            $arrayOfRequest = $request->only(Fortify::email());
            $request->merge([
                'email' => Str::lower($arrayOfRequest['email']),
            ]);
            $type = set_transanctional_email_settings();
            if (blank($type)) {
                return response()->json(['message' => 'Transactional emails are not active'], 400);
            }
            $request->validate([Fortify::email() => 'required|email']);
            $credentials = $request->only(Fortify::email());

            // Answer the same for every address, and send the link from the queue,
            // so that the status, the duration, and a mail error do not reveal which addresses have an account.
            dispatch(fn () => Password::broker(config('fortify.passwords'))->sendResetLink($credentials));

            return app(SuccessfulPasswordResetLinkRequestResponse::class, ['status' => Password::RESET_LINK_SENT]);
        }

        return response()->json(['message' => 'Transactional emails are not active'], 400);
    }

    public function link(): View|InertiaResponse|RedirectResponse
    {
        $token = request()->get('token');
        $credentials = is_string($token) ? $this->magicLinkCredentials($token) : null;
        if (! $credentials) {
            return redirect()->route('login')->with('error', 'Invitation has expired or been revoked.');
        }

        [$user, $invitation] = $credentials;

        return $this->invitationPage(
            $invitation,
            $user->teams()->where('team_id', $invitation->team_id)->exists(),
            route('auth.link.accept'),
            $token,
        );
    }

    public function acceptLink(Request $request): RedirectResponse
    {
        $token = $request->input('token');
        if (! is_string($token)) {
            return redirect()->route('login')->with('error', 'Invitation has expired or been revoked.');
        }

        $acceptedInvitation = DB::transaction(function () use ($token) {
            $credentials = $this->magicLinkCredentials($token, lockForUpdate: true);
            if (! $credentials) {
                return null;
            }

            [$user, $invitation] = $credentials;
            $team = $invitation->team;
            $alreadyMember = $user->teams()->where('team_id', $team->id)->exists();
            if (! $alreadyMember) {
                $user->teams()->attach($team->id, $invitation->membershipAttributes());
            }

            $user->forceFill([
                'password' => Hash::make(Str::random(64)),
            ]);
            // Only an emailed token proves the address. A copied link can be used by the inviting admin.
            if ($invitation->via === 'email' && ! $user->hasVerifiedEmail()) {
                $user->forceFill(['email_verified_at' => now()]);
            }
            $user->save();
            $invitation->delete();

            return [$user, $team, $invitation, $alreadyMember];
        });

        if (! $acceptedInvitation) {
            return redirect()->route('login')->with('error', 'Invitation has expired or been revoked.');
        }

        [$user, $team, $invitation, $alreadyMember] = $acceptedInvitation;

        // Start a new session: the browser can hold the session of another user.
        if (Auth::check()) {
            Auth::logout();
        }
        $request->session()->invalidate();
        $request->session()->regenerateToken();
        Auth::login($user);
        session(['currentTeam' => $team]);
        $this->auditInvitationAccepted($user, $invitation, $alreadyMember);

        return redirect()->route('dashboard');
    }

    /**
     * @return array{0: User, 1: TeamInvitation}|null
     */
    private function magicLinkCredentials(string $token, bool $lockForUpdate = false): ?array
    {
        if ($token === '') {
            return null;
        }

        try {
            $decrypted = Crypt::decryptString($token);
        } catch (DecryptException) {
            return null;
        }

        $payload = explode('@@@', $decrypted, 3);
        if (count($payload) === 3) {
            [$email, $invitationUuid, $password] = $payload;
        } elseif (count($payload) === 2) {
            [$email, $password] = $payload;
            $invitationUuid = null;
        } else {
            return null;
        }

        $email = Str::lower($email);
        $user = User::query()->where('email', $email)->first();
        $invitationQuery = TeamInvitation::query()
            ->where('email', $email)
            ->when($lockForUpdate, fn ($query) => $query->lockForUpdate());
        $invitation = $invitationUuid
            ? $invitationQuery->where('uuid', $invitationUuid)->first()
            : $invitationQuery->get()->first(
                fn (TeamInvitation $invitation) => $this->invitationLinkMatchesToken($invitation, $token)
            );

        if (! $user || ! $invitation || $invitation->hasExpired() || ! $this->invitationLinkMatchesToken($invitation, $token)) {
            return null;
        }

        return Hash::check($password, $user->password) ? [$user, $invitation] : null;
    }

    private function invitationLinkMatchesToken(TeamInvitation $invitation, string $token): bool
    {
        $query = parse_url($invitation->link, PHP_URL_QUERY);
        if (! is_string($query)) {
            return false;
        }

        parse_str($query, $parameters);
        $storedToken = $parameters['token'] ?? null;

        return is_string($storedToken) && hash_equals($storedToken, $token);
    }

    /**
     * The inviter of an account that an invitation created can open its magic link and set its password, so the
     * login does not prove who uses the account. Until a password reset through email, such an account accepts
     * an invitation only with the token of the link that the invitation sent.
     */
    private function mayAcceptInvitation(User $user, TeamInvitation $invitation): bool
    {
        if (! $user->created_by_invitation) {
            return true;
        }

        $token = request()->input('token');

        return is_string($token) && $token !== '' && $this->invitationLinkMatchesToken($invitation, $token);
    }

    public function showInvitation()
    {
        $invitationUuid = request()->route('uuid');
        $invitation = TeamInvitation::whereUuid($invitationUuid)->firstOrFail();
        $user = User::whereEmail($invitation->email)->firstOrFail();

        if (Auth::id() !== $user->id) {
            abort(400, 'You are not allowed to accept this invitation.');
        }

        // A magic link session accepts only the invitation of its own link, until the user sets a password.
        if ($user->force_password_reset) {
            abort(400, 'Set your password before you accept another invitation.');
        }

        if (! $this->mayAcceptInvitation($user, $invitation)) {
            abort(400, 'Open the invitation link that you received, or reset your password through email.');
        }

        if (! $invitation->isValid()) {
            abort(400, 'Invitation expired.');
        }

        $alreadyMember = $user->teams()->where('team_id', $invitation->team->id)->exists();

        return $this->invitationPage(
            $invitation,
            $alreadyMember,
            route('team.invitation.accept', $invitation->uuid),
            $user->created_by_invitation ? request()->query('token') : null,
        );
    }

    /**
     * The invitation page: invitation/accept.blade.php, or its Svelte version (Invitation/Accept) when the request
     * uses that stack. Both forms post natively to $formAction.
     */
    private function invitationPage(TeamInvitation $invitation, bool $alreadyMember, string $formAction, mixed $token): View|InertiaResponse
    {
        $token = is_string($token) && $token !== '' ? $token : null;
        $request = request();
        $request->attributes->set(UiStack::HAS_TWO_STACKS_ATTRIBUTE, true);
        if (UiStack::forRequest($request) !== UiStack::SVELTE) {
            return view('invitation.accept', [
                'invitation' => $invitation,
                'team' => $invitation->team,
                'alreadyMember' => $alreadyMember,
                'formAction' => $formAction,
                'token' => $token,
            ]);
        }

        return Inertia::render('Invitation/Accept', [
            'title' => 'Coolify',
            'teamName' => $invitation->team->name,
            'role' => ucfirst($invitation->role),
            'alreadyMember' => $alreadyMember,
            'formAction' => $formAction,
            'token' => $token,
        ]);
    }

    public function acceptInvitation()
    {
        $invitationUuid = request()->route('uuid');

        $invitation = TeamInvitation::whereUuid($invitationUuid)->firstOrFail();
        $user = User::whereEmail($invitation->email)->firstOrFail();

        if (Auth::id() !== $user->id) {
            abort(400, 'You are not allowed to accept this invitation.');
        }

        // A magic link session accepts only the invitation of its own link, until the user sets a password.
        if ($user->force_password_reset) {
            abort(400, 'Set your password before you accept another invitation.');
        }

        if (! $this->mayAcceptInvitation($user, $invitation)) {
            abort(400, 'Open the invitation link that you received, or reset your password through email.');
        }

        if (! $invitation->isValid()) {
            abort(400, 'Invitation expired.');
        }

        if ($user->teams()->where('team_id', $invitation->team->id)->exists()) {
            $invitation->delete();
            $this->auditInvitationAccepted($user, $invitation, alreadyMember: true);

            return redirect()->route('team.index');
        }
        $user->teams()->attach($invitation->team->id, $invitation->membershipAttributes());
        $invitation->delete();
        $this->auditInvitationAccepted($user, $invitation, alreadyMember: false);

        refreshSession($invitation->team);

        return redirect()->route('team.index');
    }

    private function auditInvitationAccepted(User $user, TeamInvitation $invitation, bool $alreadyMember): void
    {
        auditLog('ui.team_invitation.accepted', [
            'team_id' => $invitation->team_id,
            'invitation_uuid' => $invitation->uuid,
            'invitation_email' => $invitation->email,
            'role' => $invitation->role,
            'via' => $invitation->via,
            'already_member' => $alreadyMember,
            'member_id' => $user->id,
            'member_name' => $user->name,
            'actor_id' => $user->id,
            'actor_name' => $user->name,
            'actor_email' => $user->email,
        ]);
    }
}

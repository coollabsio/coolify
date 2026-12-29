<?php

use App\Auth\Oidc\OidcUser;
use App\Models\InstanceSettings;
use App\Models\OauthSetting;
use App\Models\User;
use Illuminate\Cookie\CookieValuePrefix;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Hash;
use Illuminate\Support\Facades\Password;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Once;
use Illuminate\Testing\TestResponse;
use Laravel\Socialite\Facades\Socialite;

uses(RefreshDatabase::class);

beforeEach(function () {
    config()->set('app.maintenance.store', 'array');
    config()->set('session.driver', 'database');
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->updateOrCreate(['id' => 0], ['is_registration_enabled' => true]));
    Once::flush();
    Queue::fake();

    OauthSetting::create([
        'provider' => 'oidc',
        'enabled' => true,
        'client_id' => 'client-id',
        'client_secret' => 'client-secret',
        'base_url' => 'https://idp.example.com',
        'redirect_uri' => 'https://coolify.example.com/auth/oidc/callback',
        'allow_registration' => false,
    ]);

    User::factory()->create(['id' => 0, 'email' => 'root@example.com']);
});

/**
 * Starts the next request like a new browser: no logged-in user and no session data in memory.
 */
function startNewBrowser(): void
{
    auth()->forgetGuards();
    app('session')->forgetDrivers();
    app()->forgetInstance('session.store');
    app()->forgetInstance('auth.driver');
    test()->flushSession();
}

/**
 * Logs in with a password and returns the session cookie of that browser.
 */
function sessionCookieAfterPasswordLogin(string $email, string $password): array
{
    startNewBrowser();
    $response = test()->post('/login', ['email' => $email, 'password' => $password]);
    test()->assertAuthenticated();

    return sessionCookieOf($response);
}

/**
 * The session cookie, as a browser would store it.
 *
 * @return array{name: string, value: string}
 */
function sessionCookieOf(TestResponse $response): array
{
    $cookie = collect($response->headers->getCookies())->sole(fn ($cookie) => str_starts_with($cookie->getName(), 'laravel_session'));

    return ['name' => $cookie->getName(), 'value' => $response->getCookie($cookie->getName())->getValue()];
}

/**
 * @param  array{name: string, value: string}  $sessionCookie
 */
function browserWithSessionCookieIsLoggedIn(array $sessionCookie): bool
{
    startNewBrowser();
    $encryptedValue = encrypt(CookieValuePrefix::create($sessionCookie['name'], app('encrypter')->getKey()).$sessionCookie['value'], false);
    $response = test()->call('GET', '/', cookies: [$sessionCookie['name'] => $encryptedValue]);

    return ! $response->isRedirect(route('login'));
}

it('ends the sessions of the registrant when the owner of the email address links the first sso identity', function () {
    startNewBrowser();
    test()->post('/register', [
        'name' => 'Registrant',
        'email' => 'victim@example.com',
        'password' => 'Registrant-Password-123!',
        'password_confirmation' => 'Registrant-Password-123!',
    ])->assertRedirect();
    $user = User::whereEmail('victim@example.com')->sole();
    $registrantSession = sessionCookieAfterPasswordLogin('victim@example.com', 'Registrant-Password-123!');
    expect(browserWithSessionCookieIsLoggedIn($registrantSession))->toBeTrue()
        ->and(DB::table('sessions')->where('user_id', $user->id)->exists())->toBeTrue();

    startNewBrowser();
    $oidcUser = (new OidcUser)->setIdTokenClaims($idToken = [
        'iss' => 'https://idp.example.com',
        'sub' => 'victim-subject',
        'email' => 'victim@example.com',
        'email_verified' => true,
        'name' => 'Victim',
    ])->setRaw($idToken)->map(['id' => 'victim-subject', 'name' => 'Victim', 'email' => 'victim@example.com']);
    $provider = Mockery::mock();
    $provider->shouldReceive('setConfig')->andReturnSelf();
    $provider->shouldReceive('user')->andReturn($oidcUser);
    Socialite::shouldReceive('driver')->with('oidc')->andReturn($provider);
    $ownerResponse = test()->from('/login')->get(route('auth.callback', 'oidc'))->assertRedirect('/');
    $ownerSession = sessionCookieOf($ownerResponse);

    expect(browserWithSessionCookieIsLoggedIn($registrantSession))->toBeFalse()
        ->and(browserWithSessionCookieIsLoggedIn($ownerSession))->toBeTrue()
        ->and(DB::table('sessions')->where('user_id', $user->id)->count())->toBe(1);
});

it('ends the existing sessions of an account when its password is reset', function (bool $createdByInvitation) {
    $user = User::factory()->create([
        'email' => 'victim@example.com',
        'password' => Hash::make('Earlier-Password-123!'),
        'created_by_invitation' => $createdByInvitation,
    ]);
    $earlierSession = sessionCookieAfterPasswordLogin('victim@example.com', 'Earlier-Password-123!');
    expect(browserWithSessionCookieIsLoggedIn($earlierSession))->toBeTrue();

    startNewBrowser();
    $token = Password::broker(config('fortify.passwords'))->createToken($user);
    test()->post('/reset-password', [
        'token' => $token,
        'email' => 'victim@example.com',
        'password' => 'Owner-Password-123!',
        'password_confirmation' => 'Owner-Password-123!',
    ])->assertSessionHasNoErrors()->assertRedirect(route('login'));

    expect(Hash::check('Owner-Password-123!', $user->refresh()->password))->toBeTrue()
        ->and(DB::table('sessions')->where('user_id', $user->id)->exists())->toBeFalse()
        ->and(browserWithSessionCookieIsLoggedIn($earlierSession))->toBeFalse();
})->with(['invitation account' => true, 'registered account' => false]);

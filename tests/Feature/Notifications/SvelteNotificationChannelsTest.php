<?php

use App\Http\Middleware\HandleInertiaRequests;
use App\Models\InstanceSettings;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;

uses(RefreshDatabase::class);

/*
 * The Svelte versions of the notification channel pages (Web\Notifications\ChannelController): the same saved
 * settings as the Livewire pages for the fields that next added (Ntfy, Gotify, the Discord mention text, and the
 * Authorization header of webhooks).
 */

beforeEach(function () {
    InstanceSettings::query()->forceCreate(['id' => 0]);
    $this->team = Team::factory()->create();
    $this->admin = User::factory()->create();
    $this->admin->teams()->attach($this->team, ['role' => 'admin']);
    $this->actingAs($this->admin);
    session(['currentTeam' => $this->team]);
});

/**
 * The form as the Svelte page sends it: the `form` prop of the page with the changed fields.
 *
 * @return array<string, mixed>
 */
function svelteChannelForm(object $test, string $channel, array $overrides = []): array
{
    return [...svelteChannelProps($test, $channel)['form'], ...$overrides];
}

/**
 * @return array<string, mixed>
 */
function svelteNtfyForm(object $test, array $overrides = []): array
{
    return svelteChannelForm($test, 'ntfy', [
        'ntfyEnabled' => false,
        'ntfyUrl' => 'https://ntfy.sh',
        'ntfyTopic' => 'coolify-alerts-x1',
        'ntfyAuthMethod' => 'basic',
        'ntfyToken' => null,
        'ntfyUsername' => 'alice',
        'ntfyPassword' => 'secret',
        'ntfyPrioritySuccessEvents' => 2,
        'ntfyPriorityInfoEvents' => 3,
        'ntfyPriorityWarningEvents' => 4,
        'ntfyPriorityErrorEvents' => 5,
        ...$overrides,
    ]);
}

function svelteChannelProps(object $test, string $channel): array
{
    return $test->withHeaders(['X-Inertia' => 'true', 'X-Inertia-Version' => (string) app(HandleInertiaRequests::class)->version(request())])
        ->get("/notifications/{$channel}?ui=svelte")
        ->assertOk()
        ->json('props');
}

test('the ntfy page saves the credentials of the selected authentication method only', function () {
    $this->team->ntfyNotificationSettings->update(['ntfy_username' => 'old', 'ntfy_password' => 'old-password']);

    $this->post('/notifications/ntfy', svelteNtfyForm($this, [
        'ntfyAuthMethod' => 'token',
        'ntfyToken' => 'tk_abc',
        'ntfyPriorityErrorEvents' => 4,
    ]))->assertOk();

    $settings = $this->team->ntfyNotificationSettings->fresh();
    expect($settings->ntfy_auth_method)->toBe('token')
        ->and($settings->ntfy_token)->toBe('tk_abc')
        ->and($settings->ntfy_username)->toBeNull()
        ->and($settings->ntfy_password)->toBeNull()
        ->and($settings->ntfy_topic)->toBe('coolify-alerts-x1')
        ->and((int) $settings->ntfy_priority_error_events)->toBe(4);
});

test('the ntfy page does not enable the channel with a topic that has other characters', function () {
    $this->post('/notifications/ntfy/enabled', svelteNtfyForm($this, ['ntfyEnabled' => true, 'ntfyTopic' => 'bad topic/x']))->assertOk();

    expect((bool) $this->team->ntfyNotificationSettings->fresh()->ntfy_enabled)->toBeFalse();
});

test('the gotify page enables the channel only with a server URL and an application token', function () {
    $form = svelteChannelForm($this, 'gotify', ['gotifyEnabled' => true, 'gotifyUrl' => 'https://gotify.example.com', 'gotifyToken' => null]);

    $this->post('/notifications/gotify/enabled', $form)->assertOk();
    expect((bool) $this->team->gotifyNotificationSettings->fresh()->gotify_enabled)->toBeFalse();

    $this->post('/notifications/gotify/enabled', [...$form, 'gotifyToken' => 'app-token'])->assertOk();
    $settings = $this->team->gotifyNotificationSettings->fresh();
    expect((bool) $settings->gotify_enabled)->toBeTrue()
        ->and($settings->gotify_token)->toBe('app-token');
});

test('the gotify page saves an event of the event list', function () {
    $this->post('/notifications/gotify/event', svelteChannelForm($this, 'gotify', [
        'property' => 'serverAutoUpdateGotifyNotifications',
        'serverAutoUpdateGotifyNotifications' => true,
    ]))->assertOk();

    expect((bool) $this->team->gotifyNotificationSettings->fresh()->server_auto_update_gotify_notifications)->toBeFalse();
});

test('the discord page saves the mention text', function () {
    $this->post('/notifications/discord', svelteChannelForm($this, 'discord', [
        'discordPingEnabled' => true,
        'discordPingText' => '<@&123> deploy failed',
    ]))->assertOk();

    expect($this->team->discordNotificationSettings->fresh()->discord_ping_text)->toBe('<@&123> deploy failed');
});

test('the webhook page saves the Authorization header and shows it only to admins', function () {
    $this->post('/notifications/webhook', svelteChannelForm($this, 'webhook', ['webhookAuthorizationHeader' => 'Bearer abc']))->assertOk();
    expect($this->team->webhookNotificationSettings->fresh()->webhook_authorization_header)->toBe('Bearer abc');
    expect(svelteChannelProps($this, 'webhook')['form']['webhookAuthorizationHeader'])->toBe('Bearer abc');

    $member = User::factory()->create();
    $member->teams()->attach($this->team, ['role' => 'member']);
    $this->actingAs($member);
    session(['currentTeam' => $this->team]);

    expect(svelteChannelProps($this, 'webhook')['form']['webhookAuthorizationHeader'])->toBeNull();
});

test('the webhook page refuses an Authorization header with a line break', function () {
    $this->post('/notifications/webhook', svelteChannelForm($this, 'webhook', ['webhookAuthorizationHeader' => "Bearer abc\r\nX-Injected: 1"]))->assertOk();

    expect($this->team->webhookNotificationSettings->fresh()->webhook_authorization_header)->toBeNull();
});

test('a member cannot change the ntfy settings', function () {
    $member = User::factory()->create();
    $member->teams()->attach($this->team, ['role' => 'member']);
    $this->actingAs($member);
    session(['currentTeam' => $this->team]);

    $this->post('/notifications/ntfy', svelteNtfyForm($this))->assertForbidden();

    expect($this->team->ntfyNotificationSettings->fresh()->ntfy_topic)->toBeNull();
});

<?php

use App\Jobs\SendMessageToGotifyJob;
use App\Models\InstanceSettings;
use App\Models\Team;
use App\Notifications\Channels\GotifyChannel;
use App\Notifications\Dto\GotifyMessage;
use App\Notifications\Test;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Http\Client\Request;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Queue;
use Illuminate\Support\Facades\Schema;
use Symfony\Component\Finder\Finder;
use Tests\TestCase;

uses(TestCase::class, RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->updateOrCreate(['id' => 0], [
        'fqdn' => 'https://coolify.example.com',
    ]));
    Queue::fake();

    $this->team = Team::create([
        'name' => 'Gotify Channel Team',
        'personal_team' => false,
        'show_boarding' => false,
    ]);
    $settings = $this->team->gotifyNotificationSettings;
    $settings->gotify_enabled = true;
    $settings->gotify_url = 'https://gotify.example.com';
    $settings->gotify_token = 'app-token';
    $settings->save();
    $this->team->refresh();
});

it('has a gotify message for every notification that has a pushover message', function () {
    $missing = collect(Finder::create()->files()->in(app_path('Notifications'))->name('*.php'))
        ->map(fn ($file) => 'App\\Notifications\\'.str_replace(['/', '.php'], ['\\', ''], $file->getRelativePathname()))
        ->filter(fn (string $class) => class_exists($class) && method_exists($class, 'toPushover'))
        ->reject(fn (string $class) => method_exists($class, 'toGotify'))
        ->values()
        ->all();

    expect($missing)->toBe([]);
});

it('has a gotify setting for every per-event pushover setting', function () {
    $eventColumns = fn (string $channel) => collect(Schema::getColumnListing("{$channel}_notification_settings"))
        ->filter(fn (string $column) => str_ends_with($column, "_{$channel}_notifications"))
        ->map(fn (string $column) => str_replace("_{$channel}_notifications", '', $column))
        ->values()
        ->all();

    expect(array_diff($eventColumns('pushover'), $eventColumns('gotify')))->toBe([]);
});

it('queues the message with the stored server and token', function () {
    (new GotifyChannel)->send($this->team, new Test);

    Queue::assertPushed(SendMessageToGotifyJob::class, fn (SendMessageToGotifyJob $job) => $job->url === 'https://gotify.example.com'
        && $job->token === 'app-token'
        && $job->message->title === 'Test Gotify Notification');
});

it('does not send when gotify is disabled', function () {
    $this->team->gotifyNotificationSettings->update(['gotify_enabled' => false]);

    (new GotifyChannel)->send($this->team->refresh(), new Test);

    Queue::assertNotPushed(SendMessageToGotifyJob::class);
});

it('posts plain text with the application token header to the message endpoint', function () {
    Http::fake();

    (new SendMessageToGotifyJob(new GotifyMessage('Title', 'Body', level: 'error'), 'https://1.1.1.1/', 'app-token'))->handle();

    Http::assertSent(fn (Request $request) => $request->url() === 'https://1.1.1.1/message'
        && $request->header('X-Gotify-Key') === ['app-token']
        && $request['title'] === '❌ Title'
        && $request['message'] === 'Body'
        && $request['priority'] === 8
        && ! isset($request['extras']['client::display']));
});

it('blocks queued gotify notifications to unsafe server URLs', function (string $url) {
    Http::fake();

    (new SendMessageToGotifyJob(new GotifyMessage('Title', 'Body'), $url, 'app-token'))->handle();

    Http::assertNothingSent();
})->with([
    'link-local metadata' => ['http://169.254.169.254/'],
    'loopback' => ['http://127.0.0.1:8080/'],
]);

it('adds buttons as text lines and opens the first one on click', function () {
    config(['app.url' => 'https://coolify.example.com']);

    $payload = (new GotifyMessage('Title', 'Body', buttons: [
        ['text' => 'Open', 'url' => 'http://localhost/project/1'],
        ['text' => 'No url'],
        ['text' => 'Docs', 'url' => 'https://coolify.io/docs'],
    ], level: 'warning'))->toPayload();

    expect($payload['priority'])->toBe(6)
        ->and($payload['message'])->toBe("Body\n\nOpen: https://coolify.example.com/project/1\n\nDocs: https://coolify.io/docs")
        ->and($payload['extras']['client::notification']['click']['url'])->toBe('https://coolify.example.com/project/1');
});

it('omits extras when there is no button', function () {
    expect((new GotifyMessage('Title', 'Body', level: 'unknown'))->toPayload())
        ->toBe(['title' => 'ℹ️ Title', 'message' => 'Body', 'priority' => 4]);
});

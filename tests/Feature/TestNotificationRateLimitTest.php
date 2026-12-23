<?php

use App\Livewire\Notifications\Discord;
use App\Livewire\Notifications\Gotify;
use App\Livewire\Notifications\Ntfy;
use App\Livewire\Notifications\Pushover;
use App\Livewire\Notifications\Slack;
use App\Livewire\Notifications\Telegram;
use App\Livewire\Notifications\Webhook;
use App\Models\InstanceSettings;
use App\Models\Team;
use App\Models\User;
use App\Notifications\Test;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Notification;
use Illuminate\Support\Facades\Queue;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::unguarded(fn () => InstanceSettings::updateOrCreate(['id' => 0], ['id' => 0]));
    Queue::fake();
    Notification::fake();

    $this->team = Team::factory()->create();
    $admin = User::factory()->create();
    $admin->teams()->attach($this->team, ['role' => 'admin']);
    $this->actingAs($admin);
    session(['currentTeam' => $this->team]);
});

test('repeated test notifications of a channel send one notification in the rate limit window', function (string $component) {
    $page = Livewire::test($component);
    foreach (range(1, 5) as $press) {
        $page->call('sendTestNotification');
    }

    Notification::assertSentToTimes($this->team, Test::class, 1);
    $page->assertDispatched('error');
})->with([
    'webhook' => Webhook::class,
    'slack' => Slack::class,
    'discord' => Discord::class,
    'pushover' => Pushover::class,
    'ntfy' => Ntfy::class,
    'gotify' => Gotify::class,
]);

test('repeated Telegram test notifications call Telegram once in the rate limit window', function () {
    $this->team->telegramNotificationSettings->update(['telegram_enabled' => true, 'telegram_token' => 'bot-token', 'telegram_chat_id' => '123456']);
    Http::fake(['api.telegram.org/*' => Http::response(['ok' => true, 'result' => []])]);

    $page = Livewire::test(Telegram::class);
    foreach (range(1, 5) as $press) {
        $page->call('sendTestNotification');
    }

    Http::assertSentCount(1);
});

test('the rate limit of test notifications is per team', function () {
    Livewire::test(Webhook::class)->call('sendTestNotification');

    $otherTeam = Team::factory()->create();
    $otherAdmin = User::factory()->create();
    $otherAdmin->teams()->attach($otherTeam, ['role' => 'admin']);
    $this->actingAs($otherAdmin);
    session(['currentTeam' => $otherTeam]);
    Livewire::test(Webhook::class)->call('sendTestNotification');

    Notification::assertSentToTimes($this->team, Test::class, 1);
    Notification::assertSentToTimes($otherTeam, Test::class, 1);
});

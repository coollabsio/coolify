<?php

use App\Actions\Server\DeleteServer;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use App\Notifications\Server\HetznerDeletionFailed;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Notification;
use Tests\TestCase;

uses(TestCase::class, RefreshDatabase::class);

it('notifies the team when no Hetzner token is left to delete the cloud server', function () {
    Http::preventStrayRequests();
    Notification::fake();

    $team = Team::factory()->create();
    $team->discordNotificationSettings()->update(['discord_enabled' => true]);
    $server = Server::factory()->create([
        'team_id' => $team->id,
        'private_key_id' => PrivateKey::factory()->create(['team_id' => $team->id])->id,
        'hetzner_server_id' => 12345,
    ]);
    $server->delete();

    DeleteServer::run(
        serverId: $server->id,
        deleteFromHetzner: true,
        hetznerServerId: 12345,
        teamId: $team->id,
    );

    Notification::assertSentTo($team, HetznerDeletionFailed::class, fn ($notification) => $notification->hetznerServerId === 12345);
});

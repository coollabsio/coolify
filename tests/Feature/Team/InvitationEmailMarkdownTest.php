<?php

use App\Livewire\Team\InviteLink;
use App\Models\InstanceSettings;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Mail\Events\MessageSending;
use Illuminate\Support\Facades\Event;
use Illuminate\Support\Once;
use Livewire\Livewire;

uses(RefreshDatabase::class);

function invitationEmailSentence(string $html): string
{
    preg_match('/<p>You have been invited to.*?<\/p>/s', $html, $matches);

    return html_entity_decode($matches[0] ?? '', ENT_QUOTES | ENT_HTML5, 'UTF-8');
}

test('shows Markdown in a team name as text in the invitation email', function (string $teamName, string $shown) {
    InstanceSettings::unguarded(fn () => InstanceSettings::query()->updateOrCreate(['id' => 0], [
        'smtp_enabled' => true,
        'smtp_host' => 'coolify-mail',
        'smtp_port' => 1025,
        'smtp_from_address' => 'noreply@example.com',
    ]));
    Once::flush();
    // A personal team takes its name from the user name, which registration does not restrict.
    $team = Team::factory()->create(['name' => $teamName]);
    $owner = User::factory()->create();
    $team->members()->attach($owner, ['role' => 'owner']);
    $this->actingAs($owner);
    session(['currentTeam' => $team]);

    $bodies = [];
    Event::listen(MessageSending::class, function (MessageSending $sending) use (&$bodies) {
        $bodies[] = $sending->message->getHtmlBody();

        return false;
    });

    Livewire::test(InviteLink::class)
        ->set('email', 'stranger@example.com')
        ->call('viaEmail')
        ->assertDispatched('success');

    expect($bodies)->toHaveCount(1)
        ->and(invitationEmailSentence($bodies[0]))->toBe('<p>You have been invited to "'.$shown.'" on "'.config('app.name').'".</p>');
})->with([
    'link' => ['[Security alert](https://evil.test/login) Ops', '[Security alert](https://evil.test/login) Ops'],
    'image' => ['![Coolify](https://evil.test/pixel.png)', '![Coolify](https://evil.test/pixel.png)'],
    'heading on a new line' => ["Ops\n\n# Account suspended", 'Ops # Account suspended'],
    'emphasis and code' => ['**Ops** `team`', '**Ops** `team`'],
    'ordinary name' => ["Zoë O'Brien-Smith Jr. (Ops) #1", "Zoë O'Brien-Smith Jr. (Ops) #1"],
]);

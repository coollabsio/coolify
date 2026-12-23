<?php

use App\Livewire\Storage\Create;
use App\Models\InstanceSettings;
use App\Models\S3Storage;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Livewire\Livewire;

uses(RefreshDatabase::class);

it('shows the internal target settings as a clickable link when a new storage has a private endpoint', function () {
    InstanceSettings::forceCreate(['id' => 0]);
    $team = Team::factory()->create();
    $owner = User::factory()->create();
    $team->members()->attach($owner, ['role' => 'owner']);
    $this->actingAs($owner);
    session(['currentTeam' => $team]);
    $settingsUrl = route('settings.advanced').'#endpoint-section';

    Livewire::test(Create::class)
        ->set('name', 'Backups')
        ->set('key', 'access-key')
        ->set('secret', 'secret-key')
        ->set('bucket', 'backups')
        ->set('endpoint', 'http://10.0.0.5:9000')
        ->call('submit')
        ->assertDispatched('error', fn (string $event, array $params): bool => $params[0] === 'Failed to create storage.'
            && str_contains($params[1], '<a class="font-medium underline" href="'.e($settingsUrl).'">Set them here.</a>')
            && ! str_contains($params[1], 'targets: '.e($settingsUrl)));

    expect(S3Storage::query()->count())->toBe(0);
});

it('turns path-style URLs off when the endpoint belongs to a provider that rejects them', function () {
    Livewire::test(Create::class)
        ->set('endpointParts.host', 's3.oss-ap-southeast-1.aliyuncs.com')
        ->assertSet('usePathStyleEndpoint', false)
        ->set('endpointParts.host', 'minio.internal')
        ->assertSet('usePathStyleEndpoint', true);
});

it('keeps the URL style that the user selected when the endpoint changes', function () {
    Livewire::test(Create::class)
        ->set('usePathStyleEndpoint', true)
        ->set('endpointParts.host', 's3.oss-ap-southeast-1.aliyuncs.com')
        ->assertSet('usePathStyleEndpoint', true);
});

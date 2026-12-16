<?php

use App\Livewire\Storage\Create;
use App\Livewire\Storage\Form;
use App\Models\InstanceSettings;
use App\Models\S3Storage;
use App\Models\Team;
use App\Models\User;
use App\Rules\ValidS3BucketName;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Livewire\Livewire;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);

    $this->team = Team::factory()->create();
    $owner = User::factory()->create();
    $this->team->members()->attach($owner, ['role' => 'owner']);

    $this->actingAs($owner);
    session(['currentTeam' => $this->team]);
});

function storageRulesFor(object $component): array
{
    $method = new ReflectionMethod($component, 'rules');

    return $method->invoke($component);
}

it('rejects a missing or invalid bucket name in the storage create form', function (string $bucket, string $error) {
    Livewire::test(Create::class)
        ->set('name', 'Backups')
        ->set('key', 'access-key')
        ->set('secret', 'secret-key')
        ->set('bucket', $bucket)
        ->set('endpoint', 'https://s3.example.com')
        ->call('submit')
        ->assertDispatched('error', fn (string $event, array $params): bool => str_contains($params[1], $error));

    expect(S3Storage::query()->count())->toBe(0);
})->with([
    'missing bucket' => ['', 'The Bucket field is required.'],
    'invalid bucket' => ['Invalid_Bucket!', 'The Bucket must be a valid S3 bucket name'],
]);

it('uses the shared S3 bucket rule in the storage edit form', function () {
    $component = new Form;
    $component->storage = S3Storage::query()->create([
        'team_id' => $this->team->id,
        'name' => 'Backup storage',
        'region' => 'us-east-1',
        'key' => 'access-key',
        'secret' => 'secret-key',
        'bucket' => 'backups',
        'endpoint' => 'https://1.1.1.1',
    ]);

    $bucketRules = storageRulesFor($component)['bucket'];

    expect($bucketRules)->toContain('required')
        ->and(collect($bucketRules)->contains(fn ($rule) => $rule instanceof ValidS3BucketName))->toBeTrue();
});

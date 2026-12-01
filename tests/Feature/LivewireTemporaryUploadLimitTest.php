<?php

use App\Http\Middleware\LimitLivewireUploads;
use App\Jobs\CleanupLivewireTemporaryUploads;
use App\Models\InstanceSettings;
use App\Models\Team;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Http\UploadedFile;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Storage;
use Illuminate\Support\Facades\URL;
use Livewire\Features\SupportFileUploads\FileUploadConfiguration;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::unguarded(fn () => InstanceSettings::create(['id' => 0]));
    Storage::fake(FileUploadConfiguration::disk());
    $this->user = User::factory()->create();
    Team::query()->update(['show_boarding' => false]);
});

function defaultUploadUrl(): string
{
    return URL::temporarySignedRoute('livewire.upload-file', now()->addMinutes(5), [], false);
}

function uploadedTemporaryFiles(): array
{
    return FileUploadConfiguration::storage()->allFiles('livewire-tmp');
}

it('rejects temporary uploads above the default 12 MB limit', function () {
    $this->actingAs($this->user)
        ->postJson(defaultUploadUrl(), ['files' => [UploadedFile::fake()->create('big.bin', 13000)]])
        ->assertUnprocessable();

    expect(uploadedTemporaryFiles())->toBe([]);
});

it('stores temporary uploads within the default limit', function () {
    $this->actingAs($this->user)
        ->postJson(defaultUploadUrl(), ['files' => [UploadedFile::fake()->create('small.bin', 100)]])
        ->assertOk();

    expect(uploadedTemporaryFiles())->toHaveCount(1);
});

it('accepts a larger file only with a URL that signs a larger limit', function () {
    $this->actingAs($this->user)
        ->postJson(LimitLivewireUploads::signedUploadUrl(256000), ['files' => [UploadedFile::fake()->create('big.bin', 13000)]])
        ->assertOk();

    expect(uploadedTemporaryFiles())->toHaveCount(1);
});

it('ignores a limit that was added to the URL after signing', function () {
    $this->actingAs($this->user)
        ->postJson(defaultUploadUrl().'&max_kb=256000', ['files' => [UploadedFile::fake()->create('big.bin', 13000)]])
        ->assertUnauthorized();

    expect(uploadedTemporaryFiles())->toBe([]);
});

it('rejects temporary uploads from guests', function () {
    $this->postJson(defaultUploadUrl(), ['files' => [UploadedFile::fake()->create('small.bin', 100)]])
        ->assertUnauthorized();

    expect(uploadedTemporaryFiles())->toBe([]);
});

it('rejects uploads above the hourly budget of a user and counts stored uploads', function () {
    $key = 'livewire-uploads:user:'.$this->user->id;

    $this->actingAs($this->user)
        ->postJson(defaultUploadUrl(), ['files' => [UploadedFile::fake()->create('small.bin', 100)]])
        ->assertOk();
    expect(Cache::get($key))->toBe(100 * 1024);

    Cache::put($key, LimitLivewireUploads::USER_BYTES_PER_HOUR, now()->addHour());

    $this->postJson(defaultUploadUrl(), ['files' => [UploadedFile::fake()->create('small.bin', 100)]])
        ->assertTooManyRequests();

    expect(uploadedTemporaryFiles())->toHaveCount(1);
});

it('rejects uploads when the temporary uploads use the whole directory budget', function () {
    // A sparse file reports the full size without using disk space.
    FileUploadConfiguration::storage()->put('livewire-tmp/existing.bin', '');
    $handle = fopen(FileUploadConfiguration::storage()->path('livewire-tmp/existing.bin'), 'r+');
    ftruncate($handle, LimitLivewireUploads::MAX_DIRECTORY_BYTES);
    fclose($handle);

    $this->actingAs($this->user)
        ->postJson(defaultUploadUrl(), ['files' => [UploadedFile::fake()->create('small.bin', 100)]])
        ->assertStatus(507);

    expect(uploadedTemporaryFiles())->toBe(['livewire-tmp/existing.bin']);
});

it('counts uploads in progress against the directory budget', function () {
    Cache::put('livewire-uploads:reserved', LimitLivewireUploads::MAX_DIRECTORY_BYTES, now()->addMinutes(5));

    $this->actingAs($this->user)
        ->postJson(defaultUploadUrl(), ['files' => [UploadedFile::fake()->create('small.bin', 100)]])
        ->assertStatus(507);

    expect(uploadedTemporaryFiles())->toBe([]);
});

it('releases the reservation after an upload and refunds the budget of a failed upload', function () {
    $key = 'livewire-uploads:user:'.$this->user->id;

    $this->actingAs($this->user)
        ->postJson(defaultUploadUrl(), ['files' => [UploadedFile::fake()->create('big.bin', 13000)]])
        ->assertUnprocessable();
    expect((int) Cache::get($key))->toBe(0)
        ->and((int) Cache::get('livewire-uploads:reserved'))->toBe(0);

    $this->postJson(defaultUploadUrl(), ['files' => [UploadedFile::fake()->create('small.bin', 100)]])
        ->assertOk();
    expect((int) Cache::get($key))->toBe(100 * 1024)
        ->and((int) Cache::get('livewire-uploads:reserved'))->toBe(0);
});

it('deletes temporary uploads older than an hour', function () {
    $disk = FileUploadConfiguration::storage();
    $disk->put('livewire-tmp/old.bin', 'old');
    $disk->put('livewire-tmp/new.bin', 'new');
    touch($disk->path('livewire-tmp/old.bin'), now()->subMinutes(CleanupLivewireTemporaryUploads::MAX_AGE_MINUTES + 1)->getTimestamp());

    app(CleanupLivewireTemporaryUploads::class)->handle();

    expect(uploadedTemporaryFiles())->toBe(['livewire-tmp/new.bin']);
});

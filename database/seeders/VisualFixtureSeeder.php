<?php

namespace Database\Seeders;

use App\Enums\BackupStorageType;
use App\Models\S3Storage;
use App\Models\Team;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Seeder;
use RuntimeException;

/**
 * Fixed data for the Livewire/Svelte parity screenshots in e2e/visual/ (scripts/ui-parity).
 *
 * Run it in the dev instance of the branch (as www-data, see .ai/lessons.md):
 *   ./scripts/dev exec php artisan db:seed --class=VisualFixtureSeeder
 *
 * Every record has a fixed UUID, fixed values, and fixed timestamps, so the pages look the same on each run.
 * Running it again resets the records to these values. It writes without model events: no audit rows, no
 * created hooks, no jobs, and no SSH. It is not part of DatabaseSeeder.
 *
 * The UUIDs are mirrored in e2e/visual/routes.ts (`fixture`). Change both together.
 */
class VisualFixtureSeeder extends Seeder
{
    private const TEAM_ID = 0;

    private const CREATED_AT = '2026-01-02 09:30:00';

    private const UPDATED_AT = '2026-01-03 14:45:00';

    /** Clearly fake credentials. No provider accepts them. */
    private const FAKE_KEY = 'VISUALFIXTUREFAKEKEY';

    private const FAKE_SECRET = 'visual-fixture-fake-secret-not-a-real-credential';

    public function run(): void
    {
        if (! Team::query()->whereKey(self::TEAM_ID)->exists()) {
            throw new RuntimeException('The root team (id 0) is missing. Seed the dev instance first.');
        }

        $this->seedStorages();
        $this->seedProjects();
        $this->seedServers();
    }

    /**
     * The /storages page: one usable storage per common provider and one unusable storage.
     */
    private function seedStorages(): void
    {
        $storages = [
            'visual-fixture-s3-aws' => [
                'name' => 'Visual AWS Primary',
                'description' => 'Backups of the visual fixture',
                'region' => 'us-east-1',
                'bucket' => 'visual-fixture-aws',
                'endpoint' => 'https://s3.us-east-1.amazonaws.com',
                'is_usable' => true,
            ],
            'visual-fixture-s3-r2' => [
                'name' => 'Visual Cloudflare R2',
                'description' => null,
                'region' => 'auto',
                'bucket' => 'visual-fixture-r2',
                'endpoint' => 'https://visual-fixture.r2.cloudflarestorage.invalid',
                'is_usable' => true,
            ],
            'visual-fixture-s3-unusable' => [
                'name' => 'Visual MinIO Unreachable',
                'description' => 'Fails the connection check',
                'region' => 'us-east-1',
                'bucket' => 'visual-fixture-minio',
                'endpoint' => 'https://minio.visual-fixture.invalid',
                'is_usable' => false,
            ],
        ];

        foreach ($storages as $uuid => $attributes) {
            $this->upsertQuietly(S3Storage::class, $uuid, [
                ...$attributes,
                'team_id' => self::TEAM_ID,
                'type' => BackupStorageType::S3,
                'key' => self::FAKE_KEY,
                'secret' => self::FAKE_SECRET,
                'use_path_style_endpoint' => true,
                'skip_tls_verification' => false,
                'unusable_email_sent' => false,
                'private_key_id' => null,
            ]);
        }
    }

    /**
     * Extension point for the project pages (/projects, /project/{uuid}, environments).
     *
     * Create Project and Environment with upsertQuietly() and fixed UUIDs. The created hook of Project adds its
     * ProjectSetting and a default environment; saveQuietly() skips it, so create those records yourself.
     */
    private function seedProjects(): void {}

    /**
     * Extension point for the server pages (/servers, /server/{uuid}).
     *
     * Use a fixed IP from 192.0.2.0/24 (TEST-NET-1) and upsertQuietly() for Server and its ServerSetting:
     * the saved/created hooks of Server and the settings hooks start Sentinel, proxy, or validation work over SSH. Keep
     * `is_reachable`/`is_usable` fixed, and never use id 0 (the localhost server).
     */
    private function seedServers(): void {}

    /**
     * Creates or resets the record with this UUID, with fixed timestamps and without model events.
     *
     * @template TModel of Model
     *
     * @param  class-string<TModel>  $model
     * @param  array<string, mixed>  $attributes
     * @return TModel
     */
    private function upsertQuietly(string $model, string $uuid, array $attributes): Model
    {
        $record = $model::query()->firstOrNew(['uuid' => $uuid]);
        $record->forceFill([
            ...$attributes,
            'uuid' => $uuid,
            'created_at' => self::CREATED_AT,
            'updated_at' => self::UPDATED_AT,
        ]);
        $record->timestamps = false;
        $record->saveQuietly();

        return $record;
    }
}

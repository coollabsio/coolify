<?php

namespace Database\Seeders;

use App\Enums\BackupStorageType;
use App\Enums\ImageScanStatus;
use App\Jobs\ApplicationDeploymentJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;
use App\Models\ApplicationSetting;
use App\Models\CloudInitScript;
use App\Models\CloudProviderToken;
use App\Models\ClusterMove;
use App\Models\DockerCleanupExecution;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GithubRunnerConfig;
use App\Models\GithubRunnerExecution;
use App\Models\GitlabApp;
use App\Models\ImageSbom;
use App\Models\ImageScan;
use App\Models\IntegrationToken;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\NodeWorkload;
use App\Models\Project;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\ScheduledTask;
use App\Models\ScheduledTaskExecution;
use App\Models\ScheduledVolumeBackup;
use App\Models\ScheduledVolumeBackupExecution;
use App\Models\Server;
use App\Models\ServerSetting;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\SharedEnvironmentVariable;
use App\Models\SslCertificate;
use App\Models\StandaloneClickhouse;
use App\Models\StandaloneDocker;
use App\Models\StandaloneDragonfly;
use App\Models\StandaloneInfluxdb;
use App\Models\StandaloneKeydb;
use App\Models\StandaloneMariadb;
use App\Models\StandaloneMongodb;
use App\Models\StandaloneMysql;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Models\StandaloneSqlite;
use App\Models\SwarmDocker;
use App\Models\Tag;
use App\Models\Team;
use App\Models\TrustedPublisher;
use App\Models\User;
use App\Models\UserChangelogRead;
use App\Services\ImageScan\Finding;
use App\Services\ImageScan\IgnoreMatcher;
use App\Services\ImageScan\ResourceScans;
use App\Services\ImageScan\SecurityStatus;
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
        $this->seedServerMaintenance();
        $this->seedSecurity();
        $this->seedResources();
        $this->seedDatabases();
        $this->seedImageScan();
        $this->seedDeployments();
        $this->seedTasksAndPreviews();
        $this->seedDestinations();
        $this->seedTags();
        $this->seedSources();
        $this->seedVolumeBackups();
        $this->seedPersistentStorage();
        $this->seedDatabaseBackups();
        $this->seedServiceDatabaseBackups();
        $this->seedSharedVariables();
        $this->seedApplicationBuildPacks();
        $this->seedEnvironmentVariables();
        $this->seedApplicationSourceVariants();
        $this->seedRoleUsers();
        $this->seedAuthUsers();
        $this->call(ClusterVisualFixtureSeeder::class);
        $this->seedIngressAndMoveVariants();
    }

    /**
     * The non-owner actors of the role parity runs (VISUAL_ACTOR=member|admin scripts/ui-parity): a member without
     * access grants (team-wide read) and an admin of the root team (an instance admin). Password `password`. Only in
     * the root team, so the login lands there without a team selection or boarding.
     */
    private function seedRoleUsers(): void
    {
        foreach (['member' => 'Visual Member', 'admin' => 'Visual Admin'] as $role => $name) {
            $user = User::withoutEvents(fn () => User::query()->updateOrCreate(
                ['email' => "{$role}@example.com"],
                ['name' => $name, 'password' => bcrypt('password'), 'force_password_reset' => false, 'current_team_id' => self::TEAM_ID],
            ));
            $user->forceFill(['email_verified_at' => self::CREATED_AT])->saveQuietly();
            $user->teams()->syncWithoutDetaching([self::TEAM_ID => ['role' => $role]]);
            $user->teams()->updateExistingPivot(self::TEAM_ID, ['role' => $role]);
        }
        // The "What's new" dialog of a new version covers the page in every screenshot until the user closes it.
        if ($announcement = UserChangelogRead::currentAnnouncement()) {
            User::query()->pluck('id')->each(fn (int $id) => UserChangelogRead::markAsRead($id, $announcement['identifier']));
        }
    }

    /**
     * The users of the auth parity routes (`session` in e2e/visual/routes.ts), members of the root team with password
     * `password`: `twofactor@example.com` has confirmed two-factor authentication (a fixed fake secret), so its login
     * stops at the two-factor challenge, and `unverified@example.com` has no verified email, so its login lands on
     * /verify (dev runs in cloud mode).
     */
    private function seedAuthUsers(): void
    {
        $users = [
            'twofactor' => ['Visual Two-Factor', [
                'email_verified_at' => self::CREATED_AT,
                'two_factor_secret' => encrypt('VISUALFIXTURETOTPSECRETFAKE2345'),
                'two_factor_recovery_codes' => encrypt(json_encode(['visual-fixture-recovery-1', 'visual-fixture-recovery-2'])),
                'two_factor_confirmed_at' => self::CREATED_AT,
            ]],
            'unverified' => ['Visual Unverified', [
                'email_verified_at' => null,
                'two_factor_secret' => null,
                'two_factor_recovery_codes' => null,
                'two_factor_confirmed_at' => null,
            ]],
        ];
        foreach ($users as $key => [$name, $state]) {
            $user = User::withoutEvents(fn () => User::query()->updateOrCreate(
                ['email' => "{$key}@example.com"],
                ['name' => $name, 'password' => bcrypt('password'), 'force_password_reset' => false, 'current_team_id' => self::TEAM_ID],
            ));
            $user->forceFill($state)->saveQuietly();
            $user->teams()->syncWithoutDetaching([self::TEAM_ID => ['role' => 'member']]);
            $user->teams()->updateExistingPivot(self::TEAM_ID, ['role' => 'member']);
        }
    }

    /**
     * The Swarm and Source sections of applications (w4b-app-advanced): an application with a deploy key and an SSH
     * repository URL (deploy key list, SSH host keys), and an application on an unreachable Swarm server (192.0.2.42,
     * TEST-NET) with a custom Git host over HTTPS (Swarm section, HTTPS credentials).
     */
    private function seedApplicationSourceVariants(): void
    {
        $environment = Environment::query()->where('uuid', 'visual-fixture-production')->first();
        if (! $environment) {
            return;
        }
        $privateKeyId = Server::query()->whereKey(0)->value('private_key_id');
        $server = $this->upsertQuietly(Server::class, 'visual-fixture-server-swarm', [
            'name' => 'Visual Swarm',
            'description' => 'Swarm manager of the visual fixture',
            'ip' => '192.0.2.42',
            'user' => 'root',
            'port' => 22,
            'team_id' => self::TEAM_ID,
            'private_key_id' => $privateKeyId,
        ]);
        $serverSettings = ServerSetting::query()->firstOrNew(['server_id' => $server->id]);
        $serverSettings->timestamps = false;
        $serverSettings->forceFill([
            'is_reachable' => false,
            'is_usable' => false,
            'is_swarm_manager' => true,
            'is_swarm_worker' => false,
            'created_at' => self::CREATED_AT,
            'updated_at' => self::UPDATED_AT,
        ])->saveQuietly();
        $swarmDestination = $this->upsertQuietly(SwarmDocker::class, 'visual-fixture-destination-swarm-server', [
            'name' => 'Visual Swarm Server Network',
            'network' => 'visual-fixture-swarm-server',
            'server_id' => $server->id,
        ]);

        $variants = [
            'visual-fixture-app-deploykey' => [
                'name' => 'Visual Fixture Deploy Key',
                'description' => 'Deploy key application of the visual fixture',
                'fqdn' => null,
                'git_repository' => 'git@github.com:coollabsio/coolify-examples.git',
                'destination_type' => StandaloneDocker::class,
                'destination_id' => 0,
                'private_key_id' => $privateKeyId,
                'source_type' => null,
                'source_id' => null,
            ],
            'visual-fixture-app-swarm' => [
                'name' => 'Visual Fixture Swarm',
                'description' => 'Swarm application of the visual fixture',
                'fqdn' => null,
                'git_repository' => 'https://git.example.com/visual/swarm.git',
                'git_https_username' => 'visual-fixture',
                'git_https_password' => self::FAKE_SECRET,
                'destination_type' => SwarmDocker::class,
                'destination_id' => $swarmDestination->id,
                'private_key_id' => null,
                'source_type' => null,
                'source_id' => null,
                'swarm_replicas' => 2,
                'swarm_placement_constraints' => base64_encode("placement:\n  constraints:\n    - 'node.role == worker'"),
            ],
        ];
        foreach ($variants as $uuid => $attributes) {
            $application = $this->upsertQuietly(Application::class, $uuid, [
                ...$attributes,
                'git_branch' => 'main',
                'git_commit_sha' => 'HEAD',
                'build_pack' => 'dockerfile',
                'base_directory' => '/',
                'dockerfile_location' => '/Dockerfile',
                'ports_exposes' => '80',
                'status' => 'exited',
                'environment_id' => $environment->id,
            ]);
            $settings = ApplicationSetting::query()->firstOrNew(['application_id' => $application->id]);
            $settings->timestamps = false;
            $settings->forceFill(['created_at' => self::CREATED_AT, 'updated_at' => self::UPDATED_AT])->saveQuietly();
        }
    }

    /**
     * The General page of an application with the Compose and the Docker image build packs (w4b-app-general):
     * two more applications next to visual-fixture-app, with a saved Compose file, so no page loads it from git.
     */
    private function seedApplicationBuildPacks(): void
    {
        $environment = Environment::query()->where('uuid', 'visual-fixture-production')->first();
        if (! $environment) {
            return;
        }
        $destination = ['destination_type' => StandaloneDocker::class, 'destination_id' => 0];
        $compose = "services:\n  web:\n    image: 'traefik/whoami:latest'\n";
        $variants = [
            'visual-fixture-app-compose' => [
                'name' => 'Visual Fixture Compose',
                'description' => 'Compose application of the visual fixture',
                'fqdn' => null,
                'git_repository' => 'coollabsio/coolify-examples',
                'git_branch' => 'main',
                'git_commit_sha' => 'HEAD',
                'build_pack' => 'dockercompose',
                'base_directory' => '/',
                'docker_compose_location' => '/docker-compose.yaml',
                'compose_parsing_version' => '3',
                'docker_compose_raw' => $compose,
                'docker_compose' => $compose,
                'docker_compose_domains' => json_encode(['web' => ['domain' => 'https://visual-fixture-compose.example.com']]),
                'ports_exposes' => '80',
                'source_type' => GithubApp::class,
                'source_id' => 0,
            ],
            'visual-fixture-app-image' => [
                'name' => 'Visual Fixture Image',
                'description' => 'Docker image application of the visual fixture',
                'fqdn' => 'https://visual-fixture-image.example.com',
                'git_repository' => 'coollabsio/coolify',
                'git_branch' => 'main',
                'build_pack' => 'dockerimage',
                'base_directory' => '/',
                'docker_registry_image_name' => 'nginx',
                'docker_registry_image_tag' => 'alpine',
                'ports_exposes' => '80',
            ],
        ];
        foreach ($variants as $uuid => $attributes) {
            $application = $this->upsertQuietly(Application::class, $uuid, [
                ...$destination,
                ...$attributes,
                'status' => 'exited',
                'environment_id' => $environment->id,
            ]);
            $settings = ApplicationSetting::query()->firstOrNew(['application_id' => $application->id]);
            $settings->timestamps = false;
            $settings->forceFill(['created_at' => self::CREATED_AT, 'updated_at' => self::UPDATED_AT])->saveQuietly();
        }
    }

    /**
     * The shared variables pages (w4b-shared-vars): a few variables of each scope (team, project `project`, environment
     * visual-fixture-production, server localhost), one locked and one multiline. Fake values only.
     */
    private function seedSharedVariables(): void
    {
        $project = Project::query()->where('uuid', 'project')->first();
        $environment = Environment::query()->where('uuid', 'visual-fixture-production')->first();
        $rows = [
            ['team', [], 'VISUAL_TEAM_API_URL', 'https://api.example.com', 'Base URL of the API', false, false],
            ['team', [], 'VISUAL_TEAM_LOCKED_TOKEN', 'visual-fixture-locked', null, true, false],
            ['team', [], 'VISUAL_TEAM_CERT', "line one\nline two", 'Multiline example', false, true],
            ['project', ['project_id' => $project?->id], 'VISUAL_PROJECT_REGION', 'eu-central', null, false, false],
            ['environment', ['environment_id' => $environment?->id], 'VISUAL_ENV_LOG_LEVEL', 'debug', 'Log level', false, false],
            ['server', ['server_id' => 0], 'VISUAL_SERVER_ZONE', 'fsn1', null, false, false],
        ];
        foreach ($rows as [$type, $owner, $key, $value, $comment, $locked, $multiline]) {
            if (in_array(null, $owner, true)) {
                continue;
            }
            SharedEnvironmentVariable::query()->updateOrCreate(
                ['type' => $type, 'team_id' => self::TEAM_ID, 'key' => $key, ...$owner],
                ['value' => $value, 'comment' => $comment, 'is_shown_once' => $locked, 'is_multiline' => $multiline, 'is_literal' => false],
            );
        }
    }

    /**
     * The source pages (/source/github|gitlab|gitea/{uuid}): a GitHub App before its registration and one before its
     * installation, and a GitLab and a Gitea source before and after the OAuth connection. Fake tokens only.
     */
    private function seedSources(): void
    {
        $github = ['team_id' => self::TEAM_ID, 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'custom_user' => 'git', 'custom_port' => 22,
            'is_system_wide' => false, 'is_public' => false, 'private_key_id' => null, 'client_id' => null, 'client_secret' => null, 'webhook_secret' => null];
        $this->upsertQuietly(GithubApp::class, 'visual-fixture-github-unregistered', [...$github,
            'name' => 'visual-fixture-unregistered', 'organization' => 'visual-fixture-org', 'app_id' => null, 'installation_id' => null]);
        $this->upsertQuietly(GithubApp::class, 'visual-fixture-github-uninstalled', [...$github,
            'name' => 'visual-fixture-uninstalled', 'organization' => null, 'app_id' => 1000001, 'installation_id' => null]);

        $oauth = ['team_id' => self::TEAM_ID, 'custom_user' => 'git', 'custom_port' => 22, 'is_system_wide' => false, 'is_public' => false,
            'private_key_id' => null, 'redirect_uri' => null, 'expires_at' => null];
        foreach ([GitlabApp::class => ['gitlab', 'https://gitlab.com', '/api/v4'], GiteaApp::class => ['gitea', 'https://gitea.visual-fixture.invalid', '/api/v1']] as $model => [$kind, $url, $apiPath]) {
            foreach (['new' => false, 'connected' => true] as $state => $connected) {
                $this->upsertQuietly($model, "visual-fixture-{$kind}-{$state}", [...$oauth,
                    'name' => "Visual {$kind} {$state}", 'html_url' => $url, 'api_url' => $url.$apiPath,
                    'client_id' => $connected ? 'visual-fixture-client-id' : null,
                    'client_secret' => $connected ? self::FAKE_SECRET : null,
                    'access_token' => $connected ? self::FAKE_SECRET : null,
                    'refresh_token' => $connected ? self::FAKE_SECRET : null,
                ]);
            }
        }
    }

    /**
     * The tag pages (/tags, /tags/visual-fixture-tag): one tag of the root team on the fixture application and service.
     */
    private function seedTags(): void
    {
        $tag = Tag::query()->firstOrCreate(['team_id' => self::TEAM_ID, 'name' => 'visual-fixture-tag']);
        Application::query()->where('uuid', 'visual-fixture-app')->first()?->tags()->syncWithoutDetaching([$tag->id]);
        Service::query()->where('uuid', 'visual-fixture-service')->first()?->tags()->syncWithoutDetaching([$tag->id]);
    }

    /**
     * The destination pages (/destination/{uuid}): the localhost "coolify" network gets the fixed UUID
     * `visual-fixture-destination-coolify` (it holds the resources of seedResources()), and a deprecated Swarm network
     * on localhost shows the Swarm state and a deletable destination. A disabled database backup schedule writes to
     * the AWS storage, for its "Resources" page (disabled, so the scheduler never runs it).
     */
    private function seedDestinations(): void
    {
        StandaloneDocker::query()->whereKey(0)->where('uuid', '!=', 'visual-fixture-destination-coolify')
            ->update(['uuid' => 'visual-fixture-destination-coolify']);
        $this->upsertQuietly(SwarmDocker::class, 'visual-fixture-destination-swarm', [
            'name' => 'Visual Swarm Network',
            'network' => 'visual-fixture-swarm',
            'server_id' => 0,
        ]);

        $postgres = StandalonePostgresql::query()->where('uuid', 'visual-fixture-postgres')->first();
        $storage = S3Storage::query()->where('uuid', 'visual-fixture-s3-aws')->first();
        if ($postgres && $storage) {
            $backup = $this->upsertQuietly(ScheduledDatabaseBackup::class, 'visual-fixture-backup-s3', [
                'team_id' => self::TEAM_ID,
                'enabled' => false,
                'save_s3' => true,
                'frequency' => '0 3 * * *',
                'database_type' => StandalonePostgresql::class,
                'database_id' => $postgres->id,
                's3_storage_id' => $storage->id,
            ]);
            $backup->s3Storages()->sync([$storage->id]);
        }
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
     * The resource configuration pages (application, database, service): one of each on localhost, in the production
     * environment of the dev project "project". That environment gets the fixed UUID `visual-fixture-production`, so
     * the page URLs are fixed. Statuses are fixed ("exited"), so no status job or SSH runs for them.
     */
    private function seedResources(): void
    {
        $environment = Environment::query()
            ->whereHas('project', fn ($query) => $query->where('uuid', 'project'))
            ->where('name', 'production')
            ->first();
        if (! $environment) {
            throw new RuntimeException('The production environment of the project "project" is missing. Seed the dev instance first.');
        }
        if ($environment->uuid !== 'visual-fixture-production') {
            $environment->forceFill(['uuid' => 'visual-fixture-production'])->saveQuietly();
        }
        $destination = ['destination_type' => StandaloneDocker::class, 'destination_id' => 0];

        $application = $this->upsertQuietly(Application::class, 'visual-fixture-app', [
            ...$destination,
            'name' => 'Visual Fixture App',
            'description' => 'Dockerfile application of the visual fixture',
            'fqdn' => 'https://visual-fixture-app.example.com',
            'git_repository' => 'coollabsio/coolify-examples',
            'git_branch' => 'main',
            'git_commit_sha' => 'HEAD',
            'build_pack' => 'dockerfile',
            'base_directory' => '/',
            'dockerfile_location' => '/Dockerfile',
            'ports_exposes' => '80',
            'status' => 'exited',
            'environment_id' => $environment->id,
            'source_type' => GithubApp::class,
            'source_id' => 0,
            'manual_webhook_secret_github' => 'visual-fixture-webhook-secret-github',
            'manual_webhook_secret_gitlab' => 'visual-fixture-webhook-secret-gitlab',
            'manual_webhook_secret_bitbucket' => 'visual-fixture-webhook-secret-bitbucket',
            'manual_webhook_secret_gitea' => 'visual-fixture-webhook-secret-gitea',
        ]);
        $settings = ApplicationSetting::query()->firstOrNew(['application_id' => $application->id]);
        $settings->timestamps = false;
        $settings->forceFill(['created_at' => self::CREATED_AT, 'updated_at' => self::UPDATED_AT])->saveQuietly();

        $this->upsertQuietly(StandalonePostgresql::class, 'visual-fixture-postgres', [
            ...$destination,
            'name' => 'visual-fixture-postgres',
            'description' => 'PostgreSQL of the visual fixture',
            'image' => 'postgres:17-alpine',
            'postgres_user' => 'postgres',
            'postgres_password' => self::FAKE_SECRET,
            'postgres_db' => 'postgres',
            'status' => 'exited',
            'environment_id' => $environment->id,
        ]);

        $compose = "services:\n  whoami:\n    image: 'traefik/whoami:latest'\n";
        $service = $this->upsertQuietly(Service::class, 'visual-fixture-service', [
            ...$destination,
            'name' => 'visual-fixture-service',
            'description' => 'Small service of the visual fixture',
            'environment_id' => $environment->id,
            'server_id' => 0,
            'docker_compose_raw' => $compose,
            'docker_compose' => $compose,
        ]);
        $this->upsertQuietly(ServiceApplication::class, 'visual-fixture-service-whoami', [
            'name' => 'whoami',
            'image' => 'traefik/whoami:latest',
            'status' => 'exited',
            'service_id' => $service->id,
            // The Domains section (w4c-domains).
            'fqdn' => 'https://whoami.visual-fixture.example.com',
        ]);
    }

    /**
     * The Scheduled tasks and Preview deployments sections (w4b-tasks): two tasks with executions on the fixture
     * application, one task on the fixture service, and two previews of the fixture application. Fixed statuses and
     * timestamps; no job runs for them.
     */
    private function seedTasksAndPreviews(): void
    {
        $application = Application::query()->where('uuid', 'visual-fixture-app')->firstOrFail();
        $service = Service::query()->where('uuid', 'visual-fixture-service')->firstOrFail();

        $cleanup = $this->upsertQuietly(ScheduledTask::class, 'visual-fixture-task-cleanup', [
            'name' => 'Database cleanup', 'command' => 'php artisan cleanup', 'frequency' => '0 3 * * *', 'container' => null,
            'timeout' => 300, 'use_shell' => true, 'enabled' => true, 'disabled_reason' => null,
            'team_id' => self::TEAM_ID, 'application_id' => $application->id, 'service_id' => null,
        ]);
        $report = $this->upsertQuietly(ScheduledTask::class, 'visual-fixture-task-report', [
            'name' => 'Nightly report', 'command' => 'php artisan report:send', 'frequency' => 'daily', 'container' => 'app',
            'timeout' => 600, 'use_shell' => false, 'enabled' => false,
            'disabled_reason' => 'It failed 10 times in a row since 2026-01-01 03:00 UTC.',
            'team_id' => self::TEAM_ID, 'application_id' => $application->id, 'service_id' => null,
        ]);
        $this->upsertQuietly(ScheduledTask::class, 'visual-fixture-task-service', [
            'name' => 'Ping', 'command' => 'wget -qO- localhost', 'frequency' => 'hourly', 'container' => 'whoami',
            'timeout' => 300, 'use_shell' => true, 'enabled' => true, 'disabled_reason' => null,
            'team_id' => self::TEAM_ID, 'application_id' => null, 'service_id' => $service->id,
        ]);
        foreach ([
            'visual-fixture-task-cleanup-run-1' => [$cleanup, 'success', "Deleted 12 rows.\nDone.", '2026-01-02 03:00:00', '2026-01-02 03:00:42'],
            'visual-fixture-task-cleanup-run-2' => [$cleanup, 'failed', 'SQLSTATE[08006] could not connect to server', '2026-01-03 03:00:00', '2026-01-03 03:01:05'],
            'visual-fixture-task-report-run-1' => [$report, 'failed', null, '2026-01-03 04:00:00', '2026-01-03 04:00:03'],
        ] as $uuid => [$task, $status, $message, $startedAt, $finishedAt]) {
            $execution = ScheduledTaskExecution::query()->firstOrNew(['uuid' => $uuid]);
            $execution->forceFill([
                'uuid' => $uuid, 'scheduled_task_id' => $task->id, 'status' => $status, 'message' => $message,
                'started_at' => $startedAt, 'finished_at' => $finishedAt, 'created_at' => $startedAt, 'updated_at' => $finishedAt,
            ]);
            $execution->timestamps = false;
            $execution->saveQuietly();
        }

        foreach ([
            'visual-fixture-preview-12' => [12, 'exited', 'https://12.visual-fixture-app.example.com', ['status' => 'ok', 'message' => 'DNS points to this server.']],
            'visual-fixture-preview-34' => [34, 'running:healthy', 'https://34.visual-fixture-app.example.com,https://pr-34.example.org', null],
        ] as $uuid => [$pullRequestId, $status, $fqdn, $dnsStatus]) {
            $statuses = $dnsStatus ? [hash('sha256', explode(',', $fqdn)[0].'|') => [...$dnsStatus, 'check_id' => null]] : null;
            // withTrashed(): a preview deleted in a manual test is restored.
            $preview = ApplicationPreview::withTrashed()->firstOrNew(['uuid' => $uuid]);
            $preview->forceFill([
                'uuid' => $uuid, 'application_id' => $application->id, 'pull_request_id' => $pullRequestId, 'status' => $status,
                'fqdn' => $fqdn, 'pull_request_html_url' => "https://github.com/coollabsio/coolify-examples/pull/{$pullRequestId}",
                'domain_dns_statuses' => $statuses, 'domain_port_overrides' => null, 'deleted_at' => null,
                'created_at' => self::CREATED_AT, 'updated_at' => self::UPDATED_AT,
            ]);
            $preview->timestamps = false;
            $preview->saveQuietly();
        }
    }

    /**
     * The deployment pages of the fixture application (w4b-deployments): a finished manual deployment, a finished pull
     * request deployment, a failed webhook deployment (with the SSH host key hint), and a running one. The logs are
     * static; a line holds markup to show that the pages escape log output. No job runs for them.
     *
     * The running deployment belongs to its own application, visual-fixture-app-deploying: its page polls every
     * second, and the menu dot and the heading of a deploying application poll too. The pages of visual-fixture-app
     * then have no running deployment. The deployments indicator of the top bar shows it on every other page.
     */
    private function seedDeployments(): void
    {
        $application = Application::query()->where('uuid', 'visual-fixture-app')->firstOrFail();
        $deploying = $this->upsertQuietly(Application::class, 'visual-fixture-app-deploying', [
            'destination_type' => StandaloneDocker::class,
            'destination_id' => 0,
            'name' => 'Visual Fixture Deploying',
            'description' => 'Application of the visual fixture with a running deployment',
            'fqdn' => null,
            'git_repository' => 'coollabsio/coolify-examples',
            'git_branch' => 'main',
            'git_commit_sha' => 'HEAD',
            'build_pack' => 'dockerfile',
            'base_directory' => '/',
            'dockerfile_location' => '/Dockerfile',
            'ports_exposes' => '80',
            'status' => 'exited',
            'environment_id' => $application->environment_id,
            'source_type' => GithubApp::class,
            'source_id' => 0,
        ]);
        $settings = ApplicationSetting::query()->firstOrNew(['application_id' => $deploying->id]);
        $settings->timestamps = false;
        $settings->forceFill(['created_at' => self::CREATED_AT, 'updated_at' => self::UPDATED_AT])->saveQuietly();
        $base = '/project/project/environment/visual-fixture-production/application/';
        $entry = fn (int $order, string $time, string $output, ?string $command = null, string $type = 'stdout', bool $hidden = false, int $batch = 1): array => [
            'command' => $command,
            'output' => $output,
            'type' => $type,
            'timestamp' => $time.'.000000Z',
            'hidden' => $hidden,
            'batch' => $batch,
            'order' => $order,
        ];
        $start = fn (string $day, string $time): array => [
            $entry(1, "{$day}T{$time}", 'Starting deployment of coollabsio/coolify-examples:main to localhost.'),
            $entry(2, "{$day}T{$time}", 'Preparing container with helper image: ghcr.io/coollabsio/coolify-helper:1.0.12.'),
            $entry(3, "{$day}T{$time}", "a1b2c3d4e5f60718293a4b5c6d7e8f9012345678\trefs/heads/main", 'git ls-remote https://github.com/coollabsio/coolify-examples refs/heads/main', hidden: true),
        ];

        $deployments = [
            'visual-fixture-deployment-finished' => [
                'status' => 'finished',
                'commit' => 'a1b2c3d4e5f60718293a4b5c6d7e8f9012345678',
                'commit_message' => "Add a health check endpoint\n\nThe endpoint answers 200 when the app is ready.",
                'created_at' => '2026-01-02 10:00:00',
                'finished_at' => '2026-01-02 10:02:15',
                'logs' => [
                    ...$start('2026-01-02', '10:00:01'),
                    $entry(4, '2026-01-02T10:00:05', "#1 [internal] load build definition from Dockerfile\n#1 transferring dockerfile: 213B done\n#1 DONE 0.1s", 'docker build --network host -f /artifacts/Dockerfile .'),
                    $entry(5, '2026-01-02T10:01:40', 'Built image <b>visual-fixture-app</b> & tagged it "a1b2c3d" <script>alert(1)</script>'),
                    $entry(6, '2026-01-02T10:02:10', 'Rolling update started.'),
                    $entry(7, '2026-01-02T10:02:15', 'New container started.'),
                ],
            ],
            'visual-fixture-deployment-pr' => [
                'status' => 'finished',
                'pull_request_id' => 7,
                'commit' => 'b2c3d4e5f60718293a4b5c6d7e8f901234567890',
                'commit_message' => 'Preview the new pricing page',
                'created_at' => '2026-01-02 16:00:00',
                'finished_at' => '2026-01-02 16:01:05',
                'logs' => [
                    ...$start('2026-01-02', '16:00:01'),
                    $entry(4, '2026-01-02T16:01:05', 'Preview deployment of pull request #7 finished.'),
                ],
            ],
            'visual-fixture-deployment-failed' => [
                'status' => 'failed',
                'is_webhook' => true,
                'commit' => 'c3d4e5f60718293a4b5c6d7e8f9012345678901a',
                'commit_message' => 'Upgrade the build tools',
                'created_at' => '2026-01-03 11:00:00',
                'finished_at' => '2026-01-03 11:00:42',
                'logs' => [
                    ...$start('2026-01-03', '11:00:01'),
                    $entry(4, '2026-01-03T11:00:20', "npm ERR! code ERESOLVE\nnpm ERR! ERESOLVE unable to resolve dependency tree", 'npm ci', 'stderr'),
                    $entry(5, '2026-01-03T11:00:41', ApplicationDeploymentJob::GIT_HOST_KEY_CHANGED_HINT, type: 'stderr'),
                    $entry(6, '2026-01-03T11:00:42', 'Deployment failed. Removing the new version of your application.', type: 'stderr'),
                ],
            ],
            'visual-fixture-deployment-running' => [
                'application' => $deploying,
                'status' => 'in_progress',
                'commit' => 'd4e5f60718293a4b5c6d7e8f9012345678901a2b',
                'commit_message' => 'Cache the dependencies between builds',
                'created_at' => '2026-01-03 14:40:00',
                'finished_at' => null,
                'logs' => [
                    ...$start('2026-01-03', '14:40:01'),
                    $entry(4, '2026-01-03T14:40:05', 'Building docker image started.'),
                ],
            ],
        ];

        foreach ($deployments as $uuid => $attributes) {
            $owner = $attributes['application'] ?? $application;
            unset($attributes['application']);
            $deployment = ApplicationDeploymentQueue::query()->firstOrNew(['deployment_uuid' => $uuid]);
            $deployment->forceFill([
                'pull_request_id' => 0,
                'is_webhook' => false,
                ...$attributes,
                'application_id' => (string) $owner->id,
                'application_name' => $owner->name,
                'deployment_uuid' => $uuid,
                'deployment_url' => "{$base}{$owner->uuid}/deployment/{$uuid}",
                'server_id' => 0,
                'server_name' => 'localhost',
                'destination_id' => '0',
                'force_rebuild' => false,
                'logs' => json_encode($attributes['logs'], JSON_THROW_ON_ERROR),
                'updated_at' => $attributes['finished_at'] ?? $attributes['created_at'],
            ]);
            $deployment->timestamps = false;
            $deployment->saveQuietly();
        }
    }

    /**
     * The database General pages (`project.database.configuration` of each type): one database of each other type
     * next to `visual-fixture-postgres`, with fake credentials, and for PostgreSQL an initialization script and an
     * SSL certificate (fake PEM, valid until 2030), so the init script list and "Regenerate SSL" show.
     */
    private function seedDatabases(): void
    {
        $postgres = StandalonePostgresql::query()->where('uuid', 'visual-fixture-postgres')->firstOrFail();
        $environmentId = $postgres->environment_id;
        $base = ['destination_type' => StandaloneDocker::class, 'destination_id' => 0, 'status' => 'exited', 'environment_id' => $environmentId];

        $postgres->forceFill([
            'init_scripts' => [['index' => 0, 'filename' => 'create_visual_fixture.sql', 'content' => "CREATE DATABASE visual_fixture;\n"]],
            'enable_ssl' => true,
            'ssl_mode' => 'verify-full',
            'is_public' => false,
            'public_port' => null,
            'is_log_drain_enabled' => false,
        ]);
        $postgres->timestamps = false;
        $postgres->saveQuietly();
        $certificate = SslCertificate::query()->firstOrNew(['resource_type' => $postgres->getMorphClass(), 'resource_id' => $postgres->id, 'is_ca_certificate' => false]);
        $certificate->forceFill([
            'ssl_certificate' => "-----BEGIN CERTIFICATE-----\nVISUALFIXTUREFAKECERTIFICATE\n-----END CERTIFICATE-----",
            'ssl_private_key' => "-----BEGIN PRIVATE KEY-----\nVISUALFIXTUREFAKEKEY\n-----END PRIVATE KEY-----",
            'configuration_dir' => '/data/coolify/databases/visual-fixture-postgres/ssl',
            'mount_path' => '/var/lib/postgresql/certs',
            'server_id' => 0,
            'common_name' => 'visual-fixture-postgres',
            'subject_alternative_names' => ['visual-fixture-postgres'],
            'valid_until' => '2030-01-01 00:00:00',
            'created_at' => self::CREATED_AT,
            'updated_at' => self::UPDATED_AT,
        ]);
        $certificate->timestamps = false;
        $certificate->saveQuietly();

        $this->upsertQuietly(StandaloneMysql::class, 'visual-fixture-mysql', [...$base,
            'name' => 'visual-fixture-mysql', 'description' => 'MySQL of the visual fixture', 'image' => 'mysql:8',
            'mysql_root_password' => self::FAKE_SECRET, 'mysql_user' => 'mysql', 'mysql_password' => self::FAKE_SECRET, 'mysql_database' => 'default',
        ]);
        $this->upsertQuietly(StandaloneMariadb::class, 'visual-fixture-mariadb', [...$base,
            'name' => 'visual-fixture-mariadb', 'description' => 'MariaDB of the visual fixture', 'image' => 'mariadb:11',
            'mariadb_root_password' => self::FAKE_SECRET, 'mariadb_user' => 'mariadb', 'mariadb_password' => self::FAKE_SECRET, 'mariadb_database' => 'default',
        ]);
        $this->upsertQuietly(StandaloneMongodb::class, 'visual-fixture-mongodb', [...$base,
            'name' => 'visual-fixture-mongodb', 'description' => 'MongoDB of the visual fixture', 'image' => 'mongo:7',
            'mongo_initdb_root_username' => 'root', 'mongo_initdb_root_password' => self::FAKE_SECRET, 'mongo_initdb_database' => 'default',
        ]);
        $redis = $this->upsertQuietly(StandaloneRedis::class, 'visual-fixture-redis', [...$base,
            'name' => 'visual-fixture-redis', 'description' => 'Redis of the visual fixture', 'image' => 'redis:7.2',
        ]);
        foreach (['REDIS_USERNAME' => 'default', 'REDIS_PASSWORD' => self::FAKE_SECRET] as $key => $value) {
            $variable = EnvironmentVariable::query()->firstOrNew(['resourceable_type' => $redis->getMorphClass(), 'resourceable_id' => $redis->id, 'key' => $key]);
            $variable->forceFill(['uuid' => $variable->uuid ?? 'visual-fixture-redis-'.strtolower($key), 'value' => $value, 'is_preview' => false, 'created_at' => self::CREATED_AT, 'updated_at' => self::UPDATED_AT]);
            $variable->timestamps = false;
            $variable->saveQuietly();
        }
        $this->upsertQuietly(StandaloneKeydb::class, 'visual-fixture-keydb', [...$base,
            'name' => 'visual-fixture-keydb', 'description' => 'KeyDB of the visual fixture', 'image' => 'eqalpha/keydb:latest',
            'keydb_password' => self::FAKE_SECRET,
        ]);
        $this->upsertQuietly(StandaloneDragonfly::class, 'visual-fixture-dragonfly', [...$base,
            'name' => 'visual-fixture-dragonfly', 'description' => 'Dragonfly of the visual fixture', 'image' => 'docker.dragonflydb.io/dragonflydb/dragonfly',
            'dragonfly_password' => self::FAKE_SECRET,
        ]);
        $this->upsertQuietly(StandaloneClickhouse::class, 'visual-fixture-clickhouse', [...$base,
            'name' => 'visual-fixture-clickhouse', 'description' => 'ClickHouse of the visual fixture', 'image' => 'clickhouse/clickhouse-server:25.11',
            'clickhouse_admin_user' => 'default', 'clickhouse_admin_password' => self::FAKE_SECRET,
        ]);
        $this->upsertQuietly(StandaloneInfluxdb::class, 'visual-fixture-influxdb', [...$base,
            'name' => 'visual-fixture-influxdb', 'description' => 'InfluxDB of the visual fixture', 'image' => 'influxdb:2.10-alpine',
            'influxdb_admin_user' => 'influx', 'influxdb_admin_password' => self::FAKE_SECRET, 'influxdb_admin_token' => self::FAKE_SECRET,
            'influxdb_org' => 'coolify', 'influxdb_bucket' => 'coolify',
        ]);
        $this->upsertQuietly(StandaloneSqlite::class, 'visual-fixture-sqlite', [...$base,
            'name' => 'visual-fixture-sqlite', 'description' => 'SQLite of the visual fixture', 'image' => 'peakimages/sqlite:latest',
            'sqlite_databases' => 'database.sqlite',
        ]);
    }

    /**
     * The Keys & Tokens pages (/security/cloud-tokens, /security/integration-tokens, /security/cloud-init-scripts):
     * credentials with fake secrets that no provider accepts, and two scripts.
     */
    private function seedSecurity(): void
    {
        foreach ([
            'visual-fixture-cloud-hetzner' => ['provider' => 'hetzner', 'name' => 'Visual Hetzner', 'description' => 'Provisioning of the visual fixture'],
            'visual-fixture-cloud-digitalocean' => ['provider' => 'digitalocean', 'name' => 'Visual DigitalOcean', 'description' => null],
        ] as $uuid => $attributes) {
            $this->upsertQuietly(CloudProviderToken::class, $uuid, [...$attributes, 'team_id' => self::TEAM_ID, 'token' => self::FAKE_SECRET]);
        }

        foreach ([
            'visual-fixture-cloud-init-docker' => ['name' => 'Visual Install Docker', 'script' => "#cloud-config\npackages:\n  - docker.io\n"],
            'visual-fixture-cloud-init-shell' => ['name' => 'Visual Shell Script', 'script' => "#!/bin/bash\necho visual-fixture\n"],
        ] as $uuid => $attributes) {
            $this->upsertQuietly(CloudInitScript::class, $uuid, [...$attributes, 'team_id' => self::TEAM_ID]);
        }

        foreach ([
            'visual-fixture-integration-cloudflare' => ['provider' => 'cloudflare', 'name' => 'Visual Cloudflare DNS', 'capabilities' => ['dns'], 'metadata' => []],
            'visual-fixture-integration-doppler' => ['provider' => 'doppler', 'name' => 'Visual Doppler', 'capabilities' => ['secrets'], 'metadata' => []],
        ] as $uuid => $attributes) {
            $this->upsertQuietly(IntegrationToken::class, $uuid, [...$attributes, 'team_id' => self::TEAM_ID, 'token' => self::FAKE_SECRET]);
        }

        // A trusted publisher of the root user on the API token page.
        $this->upsertQuietly(TrustedPublisher::class, 'visual-fixture-trusted-publisher', [
            'user_id' => 0, 'team_id' => self::TEAM_ID, 'name' => 'Visual GitHub deploy', 'issuer' => TrustedPublisher::GITHUB_ISSUER,
            'audience' => 'https://coolify.example.com', 'subject' => 'repo:visual/app:ref:refs/heads/main', 'claims' => ['repository_id' => '123456'],
            'abilities' => ['deploy', 'read'], 'scopes' => null, 'token_ttl_minutes' => 15,
        ]);
    }

    /**
     * The maintenance pages of a server (docker-cleanup, github-runners, security, security/patches): a remote server
     * at a TEST-NET-1 address that Coolify marks functional, with two cleanup executions, the result of a patch check,
     * an organization GitHub App that misses a runner requirement, an enabled runner configuration, and three runners.
     * The scheduled server checks cannot reach the address and mark it unreachable later; run the seeder again.
     */
    private function seedServerMaintenance(): void
    {
        $server = $this->upsertQuietly(Server::class, 'visual-fixture-server-maint', [
            'name' => 'Visual Maintenance',
            'description' => 'Maintenance pages of the visual fixture',
            'ip' => '192.0.2.41',
            'user' => 'root',
            'port' => 22,
            'team_id' => self::TEAM_ID,
            'private_key_id' => Server::query()->whereKey(0)->value('private_key_id'),
        ]);
        $updates = collect(range(1, 11))->map(fn (int $index): array => [
            'package' => sprintf('visual-package-%02d', $index), 'current_version' => "1.{$index}.0-1", 'new_version' => "1.{$index}.1-1",
            'architecture' => 'amd64', 'repository' => 'noble-updates', 'security' => false,
        ])->all();
        $settings = ServerSetting::query()->firstOrNew(['server_id' => $server->id]);
        $settings->timestamps = false;
        $settings->forceFill([
            'is_reachable' => true,
            'is_usable' => true,
            'force_disabled' => false,
            'server_role' => 'both',
            'docker_cleanup_frequency' => '0 0 * * *',
            'docker_cleanup_threshold' => 80,
            'force_docker_cleanup' => false,
            'delete_unused_volumes' => false,
            'delete_unused_networks' => false,
            'disable_application_image_retention' => false,
            'is_terminal_enabled' => true,
            'ssh_host_key' => null,
            'ssh_host_key_pending' => null,
            'patch_check_frequency' => null,
            'is_auto_security_updates_enabled' => false,
            'auto_security_updates_time' => '03:00',
            'patch_checked_at' => self::UPDATED_AT,
            'patch_check_error' => null,
            'patch_check_result' => [
                'total_updates' => 13,
                'security_updates' => 2,
                'reboot_required' => true,
                'osId' => 'ubuntu',
                'package_manager' => 'apt',
                'updates' => [
                    ['package' => 'openssh-server', 'current_version' => '1:9.6p1-3', 'new_version' => '1:9.6p1-4', 'architecture' => 'amd64', 'repository' => 'noble-security', 'security' => true, 'risk' => 'system'],
                    ['package' => 'openssl', 'current_version' => '3.0.13-1', 'new_version' => '3.0.13-2', 'architecture' => 'amd64', 'repository' => 'noble-security', 'security' => true],
                    ...$updates,
                ],
                'held_updates' => [
                    ['package' => 'linux-generic', 'current_version' => '6.8.0.40', 'new_version' => '6.8.0.41', 'architecture' => 'amd64', 'held_reason' => 'phased'],
                ],
            ],
            'created_at' => self::CREATED_AT,
            'updated_at' => self::UPDATED_AT,
        ])->saveQuietly();

        // The failed scheduled cleanups of the unreachable address are removed again.
        DockerCleanupExecution::query()->where('server_id', $server->id)
            ->whereNotIn('uuid', ['visual-fixture-cleanup-success', 'visual-fixture-cleanup-failed'])->delete();
        $this->upsertQuietly(DockerCleanupExecution::class, 'visual-fixture-cleanup-success', [
            'server_id' => $server->id, 'status' => 'success', 'message' => "Cleanup started\nRemoved 3 images\nDone",
            'cleanup_log' => json_encode([['command' => 'docker image prune -af', 'output' => 'Total reclaimed space: 1.2GB']]),
            'finished_at' => '2026-01-02 09:31:05',
        ]);
        $this->upsertQuietly(DockerCleanupExecution::class, 'visual-fixture-cleanup-failed', [
            'server_id' => $server->id, 'status' => 'failed', 'message' => 'Server is not reachable.', 'cleanup_log' => null,
            'finished_at' => '2026-01-02 09:30:12',
        ]);

        $app = $this->upsertQuietly(GithubApp::class, 'visual-fixture-github-runner-app', [
            'name' => 'Visual Runner App',
            'api_url' => 'https://api.github.com',
            'html_url' => 'https://github.com',
            'team_id' => self::TEAM_ID,
            'app_id' => 987654,
            'installation_id' => 456789,
            'organization' => 'visual-fixture-org',
            'organization_self_hosted_runners' => 'write',
            'actions' => 'read',
            'webhook_events' => ['push', 'pull_request'],
            'is_system_wide' => false,
        ]);
        $config = $this->upsertQuietly(GithubRunnerConfig::class, 'visual-fixture-runner-config', [
            'server_id' => $server->id,
            'github_app_id' => $app->id,
            'labels' => ['coolify', 'visual'],
            'is_enabled' => true,
            'max_runners' => 3,
            'docker_mode' => 'dind',
            'is_dedicated' => false,
            'allow_pull_requests' => false,
            'capacity_wait_timeout' => 60,
            'idle_timeout' => 10,
            'job_timeout' => 360,
        ]);
        foreach ([
            'visual-fixture-runner-completed' => ['status' => 'completed', 'conclusion' => 'success', 'workflow_name' => 'CI', 'job_name' => 'test', 'started_at' => '2026-01-02 09:30:00', 'completed_at' => '2026-01-02 09:34:00', 'trigger_workflow_job_id' => 9001],
            'visual-fixture-runner-failed' => ['status' => 'failed', 'conclusion' => null, 'workflow_name' => 'Release', 'job_name' => 'build', 'error_message' => 'The runner did not start.', 'trigger_workflow_job_id' => 9002],
            'visual-fixture-runner-queued' => ['status' => 'queued', 'conclusion' => null, 'workflow_name' => 'CI', 'job_name' => 'lint', 'trigger_workflow_job_id' => 9003],
        ] as $uuid => $attributes) {
            $this->upsertQuietly(GithubRunnerExecution::class, $uuid, [
                'github_app_id' => $app->id,
                'github_runner_config_id' => $config->id,
                'server_id' => $server->id,
                'repository_full_name' => 'visual-fixture-org/visual-repo',
                'labels' => ['self-hosted', 'coolify'],
                ...$attributes,
            ]);
        }
    }

    /**
     * The storage backup pages (application backups, service storage backups, w4b-volume-backups): one volume on the
     * fixture application and one on the fixture service, each with a disabled schedule (the scheduler skips it, so
     * no backup runs) and two finished executions with fixed times. No archive exists on a server.
     */
    private function seedVolumeBackups(): void
    {
        $application = Application::query()->where('uuid', 'visual-fixture-app')->firstOrFail();
        $whoami = ServiceApplication::query()->where('uuid', 'visual-fixture-service-whoami')->firstOrFail();
        $targets = [
            'visual-fixture-app-volume' => [$application, 'visual-fixture-app-data', '/data'],
            'visual-fixture-service-volume' => [$whoami, 'visual-fixture-service_whoami-data', '/srv/data'],
        ];
        foreach ($targets as $uuid => [$resource, $name, $mountPath]) {
            $volume = $this->upsertQuietly(LocalPersistentVolume::class, $uuid, [
                'name' => $name,
                'mount_path' => $mountPath,
                'resource_type' => $resource->getMorphClass(),
                'resource_id' => $resource->id,
            ]);
            $backup = $this->upsertQuietly(ScheduledVolumeBackup::class, "{$uuid}-backup", [
                'backupable_type' => $volume->getMorphClass(),
                'backupable_id' => $volume->id,
                'team_id' => self::TEAM_ID,
                'frequency' => 'daily',
                'enabled' => false,
                'save_s3' => false,
                'disable_local_backup' => false,
                'stop_during_backup' => false,
                'timeout' => 3600,
                'missing_backup_notification_days' => 0,
            ]);
            foreach ([
                'success' => ['status' => 'success', 'size' => 5242880, 'filename' => "/data/coolify/backups/volumes/{$name}-20260102-093000.tar.gz", 'message' => null,
                    'created_at' => '2026-01-02 09:30:00', 'finished_at' => '2026-01-02 09:31:05'],
                'failed' => ['status' => 'failed', 'size' => 0, 'filename' => null, 'message' => 'The volume archive failed: no space left on device.',
                    'created_at' => '2026-01-01 09:30:00', 'finished_at' => '2026-01-01 09:30:12'],
            ] as $state => $execution) {
                $record = ScheduledVolumeBackupExecution::query()->firstOrNew(['uuid' => "{$uuid}-execution-{$state}"]);
                $record->forceFill([...$execution, 'uuid' => "{$uuid}-execution-{$state}", 'scheduled_volume_backup_id' => $backup->id,
                    'local_storage_deleted' => false, 'updated_at' => $execution['finished_at']]);
                $record->timestamps = false;
                $record->saveQuietly();
            }
        }
    }

    /**
     * The persistent storage pages (w4b-storage): a file mount and a directory mount on the fixture application (its
     * volume comes from seedVolumeBackups()), and a volume on the fixture postgres. Saved quietly: the created hook of
     * LocalFileVolume would write the file on the server.
     */
    private function seedPersistentStorage(): void
    {
        $application = Application::query()->where('uuid', 'visual-fixture-app')->firstOrFail();
        $postgres = StandalonePostgresql::query()->where('uuid', 'visual-fixture-postgres')->firstOrFail();
        $resource = ['resource_type' => $application->getMorphClass(), 'resource_id' => $application->id];
        $directory = application_configuration_dir().'/visual-fixture-app';

        $this->upsertQuietly(LocalFileVolume::class, 'visual-fixture-app-file', [
            ...$resource,
            'fs_path' => "{$directory}/nginx.conf",
            'mount_path' => '/etc/nginx/nginx.conf',
            'content' => "worker_processes 1;\nevents { worker_connections 1024; }\n",
            'is_directory' => false,
            'is_based_on_git' => false,
            'is_host_file' => false,
        ]);
        $this->upsertQuietly(LocalFileVolume::class, 'visual-fixture-app-directory', [
            ...$resource,
            'fs_path' => "{$directory}/uploads",
            'mount_path' => '/var/www/uploads',
            'content' => null,
            'is_directory' => true,
            'is_based_on_git' => false,
            'is_host_file' => false,
        ]);
        $this->upsertQuietly(LocalPersistentVolume::class, 'visual-fixture-postgres-volume', [
            'name' => 'postgres-data-visual-fixture-postgres',
            'mount_path' => '/var/lib/postgresql/data',
            'resource_type' => $postgres->getMorphClass(),
            'resource_id' => $postgres->id,
        ]);
    }

    /**
     * The backups page of the fixture postgres (w4b-db-backups): a local daily schedule (disabled, so no backup runs)
     * with a finished and a failed execution at fixed times, besides the S3 schedule of seedDestinations(). No archive
     * exists on a server.
     */
    private function seedDatabaseBackups(): void
    {
        $postgres = StandalonePostgresql::query()->where('uuid', 'visual-fixture-postgres')->firstOrFail();
        $backup = $this->upsertQuietly(ScheduledDatabaseBackup::class, 'visual-fixture-postgres-backup', [
            'team_id' => self::TEAM_ID,
            'enabled' => false,
            'save_s3' => false,
            'frequency' => 'daily',
            'database_type' => StandalonePostgresql::class,
            'database_id' => $postgres->id,
            's3_storage_id' => null,
            'databases_to_backup' => 'postgres',
            'dump_all' => false,
            'timeout' => 3600,
        ]);
        // A saved form links the first S3 storage (BackupEdit preselects it); the fixture has none.
        $backup->s3Storages()->sync([]);
        foreach ([
            'success' => ['status' => 'success', 'size' => '1048576', 'database_name' => 'postgres', 'message' => null,
                'filename' => '/data/coolify/backups/databases/root-team-0/visual-fixture-postgres/pg-dump-postgres-1767346200.dmp',
                'created_at' => '2026-01-02 09:30:00', 'finished_at' => '2026-01-02 09:30:42'],
            'failed' => ['status' => 'failed', 'size' => null, 'database_name' => 'postgres', 'filename' => null,
                'message' => 'pg_dump: error: connection to server failed: the database is not running.',
                'created_at' => '2026-01-01 09:30:00', 'finished_at' => '2026-01-01 09:30:05'],
        ] as $state => $execution) {
            $record = ScheduledDatabaseBackupExecution::query()->firstOrNew(['uuid' => "visual-fixture-postgres-execution-{$state}"]);
            $record->forceFill([...$execution, 'uuid' => "visual-fixture-postgres-execution-{$state}", 'scheduled_database_backup_id' => $backup->id,
                'local_storage_deleted' => false, 'updated_at' => $execution['finished_at']]);
            $record->timestamps = false;
            $record->saveQuietly();
        }
    }

    /**
     * The database rows of the backups page of a service (w5-service-db-schedules): a service with a PostgreSQL
     * database (exited, never deployed) and a disabled daily schedule on it with a finished and a failed execution at
     * fixed times. No archive exists on a server.
     */
    private function seedServiceDatabaseBackups(): void
    {
        $environment = Environment::query()->where('uuid', 'visual-fixture-production')->firstOrFail();
        $compose = "services:\n  postgres:\n    image: 'postgres:17-alpine'\n";
        $service = $this->upsertQuietly(Service::class, 'visual-fixture-service-db', [
            'destination_type' => StandaloneDocker::class,
            'destination_id' => 0,
            'name' => 'visual-fixture-service-db',
            'description' => 'Service with a database of the visual fixture',
            'environment_id' => $environment->id,
            'server_id' => 0,
            'docker_compose_raw' => $compose,
            'docker_compose' => $compose,
        ]);
        $database = $this->upsertQuietly(ServiceDatabase::class, 'visual-fixture-service-db-postgres', [
            'name' => 'postgres',
            'image' => 'postgres:17-alpine',
            'status' => 'exited',
            'service_id' => $service->id,
        ]);
        $backup = $this->upsertQuietly(ScheduledDatabaseBackup::class, 'visual-fixture-service-db-backup', [
            'team_id' => self::TEAM_ID,
            'enabled' => false,
            'save_s3' => false,
            'frequency' => 'daily',
            'database_type' => $database->getMorphClass(),
            'database_id' => $database->id,
            's3_storage_id' => null,
            'databases_to_backup' => 'postgres',
            'dump_all' => false,
            'timeout' => 3600,
        ]);
        $backup->s3Storages()->sync([]);
        foreach ([
            'success' => ['status' => 'success', 'size' => '2097152', 'database_name' => 'postgres', 'message' => null,
                'filename' => '/data/coolify/backups/databases/root-team-0/visual-fixture-service-db/pg-dump-postgres-1767346200.dmp',
                'created_at' => '2026-01-02 09:30:00', 'finished_at' => '2026-01-02 09:30:42'],
            'failed' => ['status' => 'failed', 'size' => null, 'database_name' => 'postgres', 'filename' => null,
                'message' => 'pg_dump: error: connection to server failed: the database is not running.',
                'created_at' => '2026-01-01 09:30:00', 'finished_at' => '2026-01-01 09:30:05'],
        ] as $state => $execution) {
            $record = ScheduledDatabaseBackupExecution::query()->firstOrNew(['uuid' => "visual-fixture-service-db-execution-{$state}"]);
            $record->forceFill([...$execution, 'uuid' => "visual-fixture-service-db-execution-{$state}", 'scheduled_database_backup_id' => $backup->id,
                'local_storage_deleted' => false, 'updated_at' => $execution['finished_at']]);
            $record->timestamps = false;
            $record->saveQuietly();
        }
    }

    /**
     * Creates or resets the record with this UUID, with fixed timestamps and without model events.
     *
     * @template TModel of Model
     *
     * @param  class-string<TModel>  $model
     * @param  array<string, mixed>  $attributes
     * @return TModel
     */
    /**
     * The Environment variables section (w4b-envvars): production and preview variables of the fixture application
     * (a comment, a multiline value, a locked value, a literal, a required empty value), one on the PostgreSQL
     * database, and one on the service. No deployment reads them.
     */
    private function seedEnvironmentVariables(): void
    {
        $resources = [
            'app' => Application::query()->where('uuid', 'visual-fixture-app')->firstOrFail(),
            'postgres' => StandalonePostgresql::query()->where('uuid', 'visual-fixture-postgres')->firstOrFail(),
            'service' => Service::query()->where('uuid', 'visual-fixture-service')->firstOrFail(),
        ];
        $variables = [
            ['app', 'NODE_ENV', 'production', false, ['comment' => null]],
            ['app', 'API_URL', 'https://api.example.com', false, ['comment' => 'Public API endpoint']],
            ['app', 'SECRET_KEY', self::FAKE_SECRET, false, ['is_shown_once' => true]],
            ['app', 'CERTIFICATE', "-----BEGIN FAKE-----\nvisual-fixture\n-----END FAKE-----", false, ['is_multiline' => true]],
            ['app', 'PRICE_TAG', '$5 per month', false, ['is_literal' => true, 'is_buildtime' => false]],
            ['app', 'REQUIRED_TOKEN', '', false, ['is_required' => true]],
            ['app', 'PREVIEW_MODE', 'enabled', true, ['comment' => null]],
            ['postgres', 'POSTGRES_INITDB_ARGS', '--data-checksums', false, ['comment' => null]],
            ['service', 'WHOAMI_NAME', 'visual-fixture', false, ['comment' => null]],
        ];
        foreach ($variables as $order => [$resource, $key, $value, $isPreview, $flags]) {
            $model = $resources[$resource];
            $variable = EnvironmentVariable::query()->firstOrNew([
                'resourceable_type' => $model->getMorphClass(), 'resourceable_id' => $model->id, 'key' => $key, 'is_preview' => $isPreview,
            ]);
            $variable->forceFill([
                'uuid' => $variable->uuid ?? 'visual-fixture-env-'.$resource.'-'.strtolower($key).($isPreview ? '-preview' : ''),
                'value' => $value,
                'order' => $order + 1,
                'is_multiline' => false, 'is_literal' => false, 'is_shown_once' => false, 'is_required' => false,
                'is_buildtime' => true, 'is_runtime' => true, 'comment' => null,
                ...$flags,
                'created_at' => self::CREATED_AT,
                'updated_at' => self::UPDATED_AT,
            ]);
            $variable->timestamps = false;
            $variable->saveQuietly();
        }
    }

    /**
     * The Security (vulnerabilities) section of a resource with scan results (w4b-insights): a PostgreSQL database on
     * its own server at a TEST-NET-1 address with image scanning on, a completed scan with three findings, and the
     * SBOM of the image. No scan runs; the scheduled scans cannot reach the address.
     */
    private function seedImageScan(): void
    {
        $server = $this->upsertQuietly(Server::class, 'visual-fixture-server-scan', [
            'name' => 'Visual Scanning',
            'description' => 'Image scanning of the visual fixture',
            'ip' => '192.0.2.42',
            'user' => 'root',
            'port' => 22,
            'team_id' => self::TEAM_ID,
            'private_key_id' => Server::query()->whereKey(0)->value('private_key_id'),
        ]);
        $settings = ServerSetting::query()->firstOrNew(['server_id' => $server->id]);
        $settings->timestamps = false;
        $settings->forceFill(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false, 'is_image_scan_enabled' => true, 'created_at' => self::CREATED_AT, 'updated_at' => self::UPDATED_AT])->saveQuietly();
        $destination = $this->upsertQuietly(StandaloneDocker::class, 'visual-fixture-destination-scan', [
            'name' => 'Visual Scanning Network',
            'network' => 'visual-fixture-scan',
            'server_id' => $server->id,
        ]);
        $environmentId = Environment::query()->where('uuid', 'visual-fixture-production')->value('id');
        $database = $this->upsertQuietly(StandalonePostgresql::class, 'visual-fixture-postgres-scan', [
            'destination_type' => StandaloneDocker::class,
            'destination_id' => $destination->id,
            'name' => 'visual-fixture-postgres-scan',
            'description' => 'Scanned PostgreSQL of the visual fixture',
            'image' => 'postgres:16-alpine',
            'postgres_user' => 'postgres',
            'postgres_password' => self::FAKE_SECRET,
            'postgres_db' => 'postgres',
            'status' => 'exited',
            'environment_id' => $environmentId,
        ]);

        $imageId = 'sha256:'.str_repeat('a1', 32);
        $sbom = ImageSbom::query()->firstOrNew(['server_id' => $server->id, 'image_id' => $imageId]);
        $sbom->forceFill([
            'platform' => 'linux/amd64',
            'packages' => [
                ['name' => 'openssl', 'version' => '3.1.4-r0', 'type' => 'apk', 'licenses' => ['Apache-2.0'], 'purl' => 'pkg:apk/alpine/openssl@3.1.4-r0'],
                ['name' => 'busybox', 'version' => '1.36.1-r15', 'type' => 'apk', 'licenses' => ['GPL-2.0-only'], 'purl' => 'pkg:apk/alpine/busybox@1.36.1-r15'],
                ['name' => 'libxml2', 'version' => '2.11.6-r0', 'type' => 'apk', 'licenses' => ['MIT'], 'purl' => 'pkg:apk/alpine/libxml2@2.11.6-r0'],
                ['name' => 'golang.org/x/net', 'version' => 'v0.17.0', 'type' => 'go-module', 'licenses' => ['BSD-3-Clause'], 'purl' => 'pkg:golang/golang.org/x/net@v0.17.0'],
            ],
            'packages_truncated' => false,
            'last_used_at' => self::UPDATED_AT,
        ])->save();

        $findings = array_map(fn (array $finding): Finding => Finding::fromArray([
            'aliases' => [], 'artifactId' => $finding['package'], 'layer' => 'app', ...$finding,
        ]), [
            ['id' => 'CVE-2024-0727', 'severity' => 'critical', 'package' => 'openssl', 'version' => '3.1.4-r0', 'type' => 'apk', 'fixedIn' => '3.1.4-r5', 'fixState' => 'fixed', 'kev' => true, 'epss' => 0.42, 'risk' => 9.1, 'summary' => 'Processing a maliciously formatted PKCS12 file may crash OpenSSL.'],
            ['id' => 'CVE-2023-45288', 'severity' => 'high', 'package' => 'golang.org/x/net', 'version' => 'v0.17.0', 'type' => 'go-module', 'fixedIn' => '0.23.0', 'fixState' => 'fixed', 'kev' => false, 'epss' => 0.05, 'risk' => 6.4, 'summary' => 'An attacker may cause an HTTP/2 endpoint to read arbitrary amounts of header data.'],
            ['id' => 'CVE-2024-25062', 'severity' => 'medium', 'package' => 'libxml2', 'version' => '2.11.6-r0', 'type' => 'apk', 'fixedIn' => null, 'fixState' => 'not-fixed', 'kev' => false, 'epss' => 0.01, 'risk' => 2.2, 'summary' => 'A use-after-free in the xmlValidatePopElement function of libxml2.'],
        ]);
        $scan = ImageScan::query()->firstOrNew(['uuid' => 'visual-fixture-scan-postgres']);
        $scan->forceFill([
            'server_id' => $server->id,
            'image_sbom_id' => $sbom->id,
            'image_id' => $imageId,
            'resource_type' => $database->getMorphClass(),
            'resource_id' => $database->id,
            'image_ref' => 'postgres:16-alpine',
            'status' => ImageScanStatus::Completed,
            'error_code' => null,
            'error_context' => null,
            'summary' => ResourceScans::summaryFor($findings, IgnoreMatcher::forResource($database), null, false),
            'findings' => array_map(fn (Finding $finding): array => $finding->toArray(), $findings),
            'builds_image' => false,
            'is_baseline' => false,
            'grype_db_built_at' => self::UPDATED_AT,
            'scanned_at' => self::UPDATED_AT,
            'created_at' => self::CREATED_AT,
            'updated_at' => self::UPDATED_AT,
        ]);
        $scan->timestamps = false;
        $scan->setRelation('resource', $database);
        SecurityStatus::store($scan);
        $scan->saveQuietly();
    }

    /**
     * Applications for the Ingress options card (basic auth, allowlist, custom resolver, sticky sessions; and one with
     * manual labels), and one for each state of the Move to cluster card. After ClusterVisualFixtureSeeder: the completed
     * move points to one of its applications.
     */
    private function seedIngressAndMoveVariants(): void
    {
        $environment = Environment::query()->where('uuid', 'visual-fixture-production')->first();
        if (! $environment) {
            return;
        }
        $variants = [
            'visual-fixture-app-ingress' => [
                'name' => 'Visual Fixture Ingress',
                'fqdn' => 'https://visual-fixture-ingress.example.com',
                'is_http_basic_auth_enabled' => true,
                'http_basic_auth_username' => 'visual',
                'http_basic_auth_password' => 'visual-fixture-password',
                'http_basic_auth_hash_algorithm' => 'bcrypt',
                'http_basic_auth_bcrypt_cost' => 10,
                'ip_allowlist' => '203.0.113.0/24,2001:db8::/32',
                'replicas' => 2,
                'is_sticky_session_enabled' => true,
                'sticky_session_cookie_name' => 'visual_fixture',
                'sticky_session_max_age' => 3600,
            ],
            'visual-fixture-app-labels' => [
                'name' => 'Visual Fixture Labels',
                'fqdn' => 'https://visual-fixture-labels.example.com',
                'custom_labels' => base64_encode('traefik.enable=true'),
            ],
            'visual-fixture-app-move-running' => ['name' => 'Visual Fixture Move Running'],
            'visual-fixture-app-move-completed' => ['name' => 'Visual Fixture Move Completed'],
            'visual-fixture-app-move-forward' => ['name' => 'Visual Fixture Move Forward'],
            'visual-fixture-app-move-failed' => ['name' => 'Visual Fixture Move Failed'],
        ];
        $applicationSettings = [
            'visual-fixture-app-ingress' => ['is_gzip_enabled' => false, 'is_stripprefix_enabled' => true, 'is_container_label_readonly_enabled' => true, 'traefik_certificate_resolver' => 'cloudflare'],
            'visual-fixture-app-labels' => ['is_container_label_readonly_enabled' => false],
        ];
        foreach ($variants as $uuid => $attributes) {
            $application = $this->upsertQuietly(Application::class, $uuid, [
                'fqdn' => null,
                'description' => null,
                ...$attributes,
                'git_repository' => 'coollabsio/coolify',
                'git_branch' => 'main',
                'build_pack' => 'dockerimage',
                'base_directory' => '/',
                'docker_registry_image_name' => 'nginx',
                'docker_registry_image_tag' => 'alpine',
                'ports_exposes' => '80',
                'status' => 'exited',
                'environment_id' => $environment->id,
                'destination_type' => StandaloneDocker::class,
                'destination_id' => 0,
            ]);
            $settings = ApplicationSetting::query()->firstOrNew(['application_id' => $application->id]);
            $settings->timestamps = false;
            $settings->forceFill([...$applicationSettings[$uuid] ?? [], 'created_at' => self::CREATED_AT, 'updated_at' => self::UPDATED_AT])->saveQuietly();
        }

        // The dates are far in the future, so PurgeMovedV4ResourcesJob deletes nothing, and CheckClusterMoveForwardsJob
        // neither starts nor ends a forward (it would use SSH). No cluster: an active forward changes its firewall.
        $completed = ['status' => ClusterMove::COMPLETED, 'step' => null, 'completed_at' => '2099-01-01 09:30:00', 'purge_after' => '2099-01-08 09:30:00', 'forward_started_at' => '2099-01-01 09:30:00'];
        $moves = [
            'running' => ['status' => ClusterMove::RUNNING, 'step' => 'copying_again'],
            'completed' => [
                ...$completed,
                'forward_ended_at' => '2099-01-01 09:30:00',
                'node_workload_id' => NodeWorkload::query()->where('uuid', 'visualfixturecappimage')->value('id'),
                'lost_settings' => ['Pre-deployment command', 'Resource limits'],
            ],
            'forward' => $completed,
            'failed' => ['status' => ClusterMove::FAILED, 'step' => null, 'error' => 'The copy of the volume data failed.'],
        ];
        foreach ($moves as $state => $attributes) {
            $source = Application::query()->where('uuid', "visual-fixture-app-move-{$state}")->firstOrFail();
            $this->upsertQuietly(ClusterMove::class, "visual-fixture-move-{$state}", [
                'node_workload_id' => null,
                'lost_settings' => [],
                'error' => null,
                'forward_ended_at' => null,
                ...$attributes,
                'team_id' => self::TEAM_ID,
                'source_type' => $source->getMorphClass(),
                'source_id' => $source->id,
                'source_uuid' => $source->uuid,
                'source_name' => $source->name,
                'log' => "09:30:00 Created the cluster resource {$source->name}.\n09:30:05 Copied the data.",
            ]);
        }
    }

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

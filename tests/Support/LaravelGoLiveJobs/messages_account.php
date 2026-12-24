<?php

use App\Jobs\ApiTokenExpirationWarningJob;
use App\Jobs\NotifyResourceStoppedJob;
use App\Jobs\SendVerificationEmailJob;
use App\Models\Application;
use App\Models\InstanceSettings;
use App\Models\Team;
use App\Models\User;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

/* The job about a stopped resource uses the resources of servers_containers.php. */

$stopped = fn (string $model, int $id, string $table, array $case = []): array => [
    ...$case,
    'job' => NotifyResourceStoppedJob::class,
    'args' => ['resource' => ['model' => $model, 'id' => $id]],
    'delay' => 120,
    'outcome' => 'done',
    'before' => function () use ($table, $id, $case) {
        Cache::flush();
        DB::table($table)->where('id', $id)->update(['status' => $case['status'] ?? 'exited:unhealthy']);
        ($case['before'] ?? fn () => null)();
    },
    'check' => fn (array $result) => expect($result['queued'])->toHaveCount($case['sent'] ?? 1),
];
$deployment = fn (int $pullRequest, string $status): Closure => fn () => DB::table('application_deployment_queues')->insert(
    ['application_id' => '1', 'deployment_uuid' => 'deployment-1', 'pull_request_id' => $pullRequest, 'status' => $status, 'created_at' => now(), 'updated_at' => now()]);
$set = fn (string $table, int $id, array $values): Closure => fn () => DB::table($table)->where('id', $id)->update($values);

$tokens = fn (array $tokens, array $warned): array => [
    'job' => ApiTokenExpirationWarningJob::class,
    'outcome' => 'done',
    'before' => function () use ($tokens) {
        foreach ($tokens as $id => $values) {
            DB::table('personal_access_tokens')->insert($values + ['id' => $id, 'tokenable_type' => User::class, 'tokenable_id' => 900, 'name' => "token $id", 'token' => "hash-$id", 'abilities' => '["read"]', 'team_id' => 30,
                'created_at' => '2026-01-01 00:00:00', 'updated_at' => '2026-01-01 00:00:00', 'expires_at' => '2026-03-10 00:00:00']);
        }
    },
    'check' => fn (array $result) => expect(array_keys($result['rows']['personal_access_tokens']['changed'] ?? []))->toBe($warned)->and($result['queued'])->toHaveCount(count($warned)),
];

$verify = fn (array $case): array => [
    'job' => SendVerificationEmailJob::class,
    'args' => ['user' => ['model' => 'User', 'id' => 900]],
    'env' => ['RESEND_BASE_URL' => 'http://api.resend.com'],
    'http' => [['match' => 'POST ', 'body' => ['id' => 'one']]],
    'outcome' => 'done',
    ...$case,
    'before' => function () use ($case) {
        putenv('RESEND_BASE_URL=http://api.resend.com');
        InstanceSettings::find(0)->update(['resend_enabled' => true, 'resend_api_key' => 're_key', 'smtp_from_address' => 'coolify@instance.net', 'smtp_from_name' => 'Coolify', ...$case['settings'] ?? []]);
    },
];

return [
    // These jobs must change nothing.
    'idle' => [
        'stopped: runs again',
        'stopped: still runs on another server',
        'stopped: reached the restart limit',
        'stopped: a preview at the restart limit',
        'stopped: Coolify stopped it',
        'stopped: a deployment waits',
        'stopped: a deployment of a preview runs',
        'stopped: the application is deleted',
        'stopped: the project has no team any more',
        'tokens: warns one time and not after the end',
        'tokens: only for members of the team',
        'tokens: not for the root team',
    ],
    'seed' => function () {
        (require __DIR__.'/servers_containers.php')['seed']();
        $team = Team::factory()->create(['id' => 30]);
        foreach ([900 => 'user@team.net', 901 => 'other@team.net'] as $id => $email) {
            User::factory()->create(['id' => $id, 'email' => $email]);
        }
        $team->members()->attach(900, ['role' => 'member']);
        Team::find(0)->members()->attach(900, ['role' => 'admin']);
        $team->webhookNotificationSettings->update(['webhook_enabled' => true, 'webhook_url' => 'https://hooks.example.com/team']);
    },

    'cases' => [
        'stopped: an application' => $stopped('Application', 1, 'applications'),
        'stopped: a preview' => $stopped('ApplicationPreview', 7, 'application_previews'),
        'stopped: an application of a service' => $stopped('ServiceApplication', 1, 'service_applications'),
        'stopped: a database of a service' => $stopped('ServiceDatabase', 1, 'service_databases'),
        'stopped: a database of a Compose application' => $stopped('ServiceDatabase', 2, 'service_databases'),
        'stopped: a database' => $stopped('StandaloneRedis', 1, 'standalone_redis'),
        'stopped: runs again' => $stopped('Application', 1, 'applications', ['status' => 'running:healthy', 'sent' => 0]),
        'stopped: still runs on another server' => $stopped('Application', 3, 'applications', ['sent' => 0]),
        'stopped: also on the other server' => $stopped('Application', 3, 'applications', ['before' => fn () => DB::table('additional_destinations')->update(['status' => 'exited:unhealthy'])]),
        'stopped: reached the restart limit' => $stopped('Application', 1, 'applications', ['before' => $set('applications', 1, ['restart_limit_reached' => true]), 'sent' => 0]),
        'stopped: a preview at the restart limit' => $stopped('ApplicationPreview', 7, 'application_previews', ['before' => $set('application_previews', 7, ['restart_limit_reached' => true]), 'sent' => 0]),
        'stopped: Coolify stopped it' => $stopped('Application', 1, 'applications', ['before' => fn () => NotifyResourceStoppedJob::expectStop(Application::find(1)), 'sent' => 0]),
        'stopped: a deployment waits' => $stopped('Application', 1, 'applications', ['before' => $deployment(0, 'queued'), 'sent' => 0]),
        'stopped: a deployment is over' => $stopped('Application', 1, 'applications', ['before' => $deployment(0, 'finished')]),
        'stopped: a deployment of a preview runs' => $stopped('ApplicationPreview', 7, 'application_previews', ['before' => $deployment(7, 'in_progress'), 'sent' => 0]),
        'stopped: the preview is deployed, not the application' => $stopped('Application', 1, 'applications', ['before' => $deployment(7, 'in_progress')]),
        'stopped: the application is deleted' => $stopped('Application', 1, 'applications', ['before' => $set('applications', 1, ['deleted_at' => '2026-03-01 00:00:00']), 'sent' => 0]),
        'stopped: the project has no team any more' => $stopped('Application', 1, 'applications', ['before' => $set('projects', 1, ['team_id' => 99]), 'sent' => 0]),

        'tokens: warns seven days before the end' => $tokens([1 => [], 2 => ['expires_at' => '2026-03-11 05:06:07'], 3 => ['expires_at' => '2026-03-11 05:06:08']], [1, 2]),
        'tokens: warns about a short token on its last day' => $tokens([
            1 => ['created_at' => '2026-03-03 00:00:00'],
            2 => ['created_at' => '2026-03-03 00:00:00', 'expires_at' => '2026-03-05 05:06:07'],
            3 => ['created_at' => '2026-03-03 00:00:00', 'expires_at' => '2026-03-10 00:00:00'],
            4 => ['created_at' => '2026-03-02 23:59:59', 'expires_at' => '2026-03-10 00:00:00'],
        ], [2, 4]),
        'tokens: warns one time and not after the end' => $tokens([1 => ['api_token_expiration_warning_sent_at' => '2026-03-03 00:00:00'], 2 => ['expires_at' => '2026-03-04 05:06:07'], 3 => ['expires_at' => null]], []),
        'tokens: only for members of the team' => $tokens([1 => ['tokenable_id' => 901], 2 => ['team_id' => 99], 3 => ['tokenable_type' => 'App\Models\Team']], []),
        // PHP reads the id of the root team as no team.
        'tokens: not for the root team' => $tokens([1 => ['team_id' => 0]], []),

        'verification: sends a signed link' => $verify(['check' => fn (array $result) => expect(json_encode($result['outside']['http']))->toContain('user@team.net', 'expires=', 'signature=')]),
        'verification: uses the domain of the instance' => $verify(['settings' => ['fqdn' => 'https://coolify.customer.net/']]),
        'verification: tries again after an error of Resend' => $verify(['http' => [['match' => 'POST ', 'status' => 500, 'body' => ['statusCode' => 500, 'name' => 'x', 'message' => 'y']]], 'outcome' => 'retried']),
        'verification: tries again without a provider' => $verify(['settings' => ['resend_enabled' => false], 'outcome' => 'retried']),
    ],
];

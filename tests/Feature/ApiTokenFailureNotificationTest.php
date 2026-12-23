<?php

use App\Models\AuditEvent;
use App\Models\InstanceSettings;
use App\Models\Team;
use App\Models\User;
use App\Notifications\ApiTokenFailingNotification;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Artisan;
use Illuminate\Support\Facades\Notification;
use Monolog\Formatter\JsonFormatter;
use Monolog\Handler\StreamHandler;
use Symfony\Component\Console\Tester\CommandTester;

uses(RefreshDatabase::class);

beforeEach(function () {
    config(['api.failed_request_rate_limit' => 1, 'app.maintenance.store' => 'array']);
    Notification::fake();
    InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);
    $this->team = Team::factory()->create();
    $this->team->webhookNotificationSettings->update(['webhook_enabled' => true]);
    $user = User::factory()->create();
    $user->teams()->attach($this->team, ['role' => 'owner']);
    $this->token = $user->createToken('deploy only', ['deploy'], teamId: $this->team->id);
    $this->failure = [
        'token_id' => $this->token->accessToken->id,
        'digest' => $this->token->accessToken->token,
        'path' => '/api/v1/projects/project-1',
        'status' => 403,
    ];
});

function runPilotCommand(array $failure, string $name = 'api:notify-token-failure'): int
{
    $command = new CommandTester(Artisan::all()[$name]);
    $command->setInputs([json_encode($failure, JSON_THROW_ON_ERROR)]);

    return $command->execute([], ['interactive' => false]);
}

it('delivers one daily alert for the same token across the pilot and PHP', function () {
    expect(runPilotCommand($this->failure))->toBe(0);
    $this->withToken($this->token->plainTextToken)->getJson('/api/v1/version')->assertForbidden();

    $payload = Notification::sent($this->team, ApiTokenFailingNotification::class)->sole()->toWebhook();
    expect($payload['last_request'])->toBe('GET /api/v1/projects/project-1 → 403')
        ->and($payload['token_name'])->toBe('deploy only')
        ->and($payload['failed_requests'])->toBe(1);
});

it('rejects invalid failure reports without notifying a team', function () {
    expect(runPilotCommand(['path' => '/api/v1/other'] + $this->failure))->toBe(2)
        ->and(runPilotCommand(['status' => 200] + $this->failure))->toBe(2)
        ->and(runPilotCommand(['token_id' => -1] + $this->failure))->toBe(2)
        ->and(runPilotCommand(['token_id' => $this->failure['token_id'] + 1] + $this->failure))->toBe(0)
        ->and(runPilotCommand(['digest' => str_repeat('0', 64)] + $this->failure))->toBe(0);
    Notification::assertNothingSent();

    unset($this->failure['token_id']);
    expect(runPilotCommand($this->failure))->toBe(0)
        ->and(Notification::sent($this->team, ApiTokenFailingNotification::class)->sole()->toWebhook()['token_name'])->toBe('deploy only');
});

it('rejects a test report when the private schema is missing', function () {
    $previous = getenv('LARAVEL_GO_TEST_SCHEMA');
    putenv('LARAVEL_GO_TEST_SCHEMA=laravel_go_0000000000000000');
    try {
        expect(runPilotCommand($this->failure))->toBe(2);
        Notification::assertNothingSent();
    } finally {
        putenv($previous === false ? 'LARAVEL_GO_TEST_SCHEMA' : 'LARAVEL_GO_TEST_SCHEMA='.$previous);
    }
});

it('logs only a stored pilot auth failure and redacts its metadata without adding a database event', function () {
    $stream = fopen('php://memory', 'w+b');
    config([
        'logging.channels.audit.tap' => [],
        'logging.channels.audit.driver' => 'monolog',
        'logging.channels.audit.handler' => StreamHandler::class,
        'logging.channels.audit.with.stream' => $stream,
        'logging.channels.audit.formatter' => JsonFormatter::class,
        'logging.channels.audit.level' => 'info',
    ]);
    $event = AuditEvent::create([
        'event' => 'api.auth.unauthenticated', 'source' => 'api', 'action' => 'unauthenticated',
        'level' => 'warning', 'actor_type' => 'system', 'resource_type' => 'auth',
        'description' => 'Auth Unauthenticated', 'metadata' => ['reason' => 'Unauthenticated.', 'secret' => 'must be removed'],
        'ip_address' => '192.0.2.1', 'user_agent' => 'client',
    ]);
    $report = ['audit_id' => $event->id, 'path' => '/api/v1/version'];
    $count = AuditEvent::count();
    expect(runPilotCommand($report, 'api:log-auth-failure'))->toBe(0)
        ->and(AuditEvent::count())->toBe($count);

    $event->update(['event' => 'api.auth.other', 'action' => 'other']);
    expect(runPilotCommand($report, 'api:log-auth-failure'))->toBe(2);

    rewind($stream);
    $record = json_decode(stream_get_contents($stream), true, flags: JSON_THROW_ON_ERROR);
    expect($record['message'])->toBe('api.auth.unauthenticated')
        ->and($record['level_name'])->toBe('WARNING')
        ->and($record['context'])->toBe([
            'event' => 'api.auth.unauthenticated', 'ip' => '192.0.2.1', 'ua' => 'client',
            'user_id' => null, 'user_email' => null, 'team_id' => null,
            'token_id' => null, 'token_name' => null, 'method' => 'GET', 'path' => 'api/v1/version',
            'reason' => 'Unauthenticated.', 'secret' => '[REDACTED]',
        ]);
});

<?php

use App\Models\AuditEvent;
use Illuminate\Support\Facades\Artisan;
use Symfony\Component\Console\Tester\CommandTester;

it('returns redacted project audit changes that PHP can decrypt', function () {
    $command = new CommandTester(Artisan::all()['api:encode-project-changes']);
    $name = 'https://reader@example.invalid';
    $report = [
        'method' => 'PATCH',
        'path' => '/api/v1/projects/project-1',
        'project_name' => $name,
        'changes' => [
            'name' => ['old' => 'Original', 'new' => $name],
            'description' => ['old' => str_repeat('界', 255), 'new' => null],
        ],
    ];
    $command->setInputs([json_encode($report, JSON_THROW_ON_ERROR)]);
    expect($command->execute([], ['interactive' => false]))->toBe(0);
    $payload = json_decode($command->getDisplay(), true, flags: JSON_THROW_ON_ERROR);
    $event = (new AuditEvent)->setRawAttributes(['changes' => $payload['changes']]);

    expect($payload['project_name'])->toBe('https://example.invalid')
        ->and($payload['changes'])->not->toContain('Original')
        ->and($event->changes)->toEqual([
            'name' => ['old' => 'Original', 'new' => 'https://example.invalid'],
            'description' => ['old' => str_repeat('界', 255), 'new' => null],
        ]);
});

it('rejects invalid project audit fields without emitting data', function (array $changes) {
    $command = new CommandTester(Artisan::all()['api:encode-project-changes']);
    $command->setInputs([json_encode([
        'method' => 'PATCH',
        'path' => '/api/v1/projects/project-1',
        'project_name' => 'Test',
        'changes' => $changes,
    ], JSON_THROW_ON_ERROR)]);

    expect($command->execute([], ['interactive' => false]))->toBe(2)
        ->and($command->getDisplay())->toBe('');
})->with([
    'no changes' => [[]],
    'wrong field' => [['uuid' => ['old' => 'first', 'new' => 'second']]],
    'missing new value' => [['name' => ['old' => 'Original']]],
    'non-string value' => [['description' => ['old' => false, 'new' => 'Test']]],
]);

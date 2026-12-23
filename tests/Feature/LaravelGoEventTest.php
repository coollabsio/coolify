<?php

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Environment;
use App\Models\Project;
use App\Models\Team;
use GuzzleHttp\Handler\MockHandler;
use GuzzleHttp\HandlerStack;
use GuzzleHttp\Middleware;
use GuzzleHttp\Psr7\Response;
use Illuminate\Support\Facades\Process;

it('publishes the same private deployment hints in order even when Reverb rejects the first request', function () {
    $history = [];
    $handler = HandlerStack::create(new MockHandler([
        new Response(503),
        new Response(200, [], '{}'),
        new Response(200, [], '{}'),
        new Response(200, [], '{}'),
        new Response(200, [], '{}'),
    ]));
    $handler->push(Middleware::history($history));
    config([
        'broadcasting.default' => 'capture',
        'broadcasting.connections.capture' => [
            'driver' => 'reverb',
            'app_id' => 'pilot',
            'key' => '',
            'secret' => '',
            'options' => ['host' => 'reverb.invalid'],
            'client_options' => ['handler' => $handler],
        ],
    ]);

    $fixtures = [[0, 'root-deploy'], [7, 'team-deploy'], [null, 'orphan-deploy']];
    foreach ($fixtures as [$teamId, $uuid]) {
        $deployment = new ApplicationDeploymentQueue;
        $deployment->deployment_uuid = $uuid;
        $application = null;
        if ($teamId !== null) {
            $team = new Team;
            $team->id = $teamId;
            $project = (new Project)->setRelation('team', $team);
            $environment = (new Environment)->setRelation('project', $project);
            $application = (new Application)->setRelation('environment', $environment);
        }
        $deployment->setRelation('application', $application)->broadcastStatusChanged();
    }

    $events = [];
    foreach ($history as $entry) {
        $request = $entry['request'];
        expect($request->getMethod())->toBe('POST')
            ->and($request->getUri()->getPath())->toBe('/apps/pilot/events');
        $events[] = json_decode((string) $request->getBody(), true, flags: JSON_THROW_ON_ERROR);
    }
    expect(array_column($events, 'channel'))->toBe([
        'private-team.0', 'private-deployment.root-deploy',
        'private-team.7', 'private-deployment.team-deploy',
        'private-deployment.orphan-deploy',
    ]);
    foreach ($events as $event) {
        expect($event['data'])->toBe('[]');
    }

    $result = Process::path(base_path('backend'))->timeout(120)
        ->env(['LARAVEL_GO_BROADCASTS' => json_encode($events, JSON_THROW_ON_ERROR)])
        ->run(['go', 'test', '-count=1', '-run', '^TestPHPDeploymentEvents$', './internal/events']);
    $this->assertTrue($result->successful(), $result->output().$result->errorOutput());
})->skip(! getenv('LARAVEL_GO_BINARY'), 'Requires scripts/test-laravel-go.');

<?php

use App\Jobs\ApplicationDeploymentJob;
use Symfony\Component\Yaml\Yaml;
use Tests\Golden\Support\GoldenHarness;
use Tests\Support\LaravelGoDeployments;

/*
 * Every application fixture of the golden tests, deployed from the database. The golden tests compare the PHP job with
 * the expected files, and this file compares the Go job with the PHP job.
 *
 * The test requires this file in its own scope, so nothing here can set a variable of the test.
 */
return (function (): array {
    $cases = [];
    foreach (GoldenHarness::cases('applications') as $name => [$path, $variant]) {
        $fixture = GoldenHarness::load($path, $variant);
        $error = Yaml::parseFile(GoldenHarness::fixtureDirectory('applications')."/expected/$name.yaml")['error'];
        $cases[$name] = [
            'job' => ApplicationDeploymentJob::class,
            'args' => ['application_deployment_queue_id' => 1],
            'seed' => fn () => GoldenHarness::seedDeployment($fixture),
            'before' => function () use ($fixture) {
                // PHP counts the batches of its process, and Go the batches of a deployment.
                ApplicationDeploymentJob::$batch_counter = 0;
                config(['constants.coolify.version' => $fixture['versions']['coolify']]);
            },
            'ssh' => array_map(fn (array $reply): array => is_array($reply['stdout'] ?? null)
                ? ['match' => $reply['match'], 'sequence' => array_map(fn (string $text): array => ['stdout' => $text] + $reply, $reply['stdout'])]
                : $reply, $fixture['server_replies'] ?? []),
            'http' => $fixture['http_replies'] ?? [],
            'outcome' => str_starts_with((string) $error, 'failed') ? 'failed' : 'done',
            'normalize' => LaravelGoDeployments::normalize(...),
        ];
    }

    return ['seed' => fn () => null, 'cases' => $cases];
})();

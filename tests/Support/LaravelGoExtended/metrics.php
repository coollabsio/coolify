<?php

use App\Models\ServerSetting;

return static function (object $f, Closure $get): void {
    ServerSetting::withoutEvents(fn () => $f->server->settings->forceFill([
        'is_metrics_enabled' => false,
        'is_traffic_analytics_enabled' => false,
        'sentinel_metrics_history_days' => 7,
    ])->save());

    $server = "/api/v1/servers/{$f->server->uuid}/metrics";
    $application = "/api/v1/applications/{$f->application->uuid}";
    $service = "/api/v1/services/{$f->service->uuid}";
    $database = "/api/v1/databases/{$f->database->uuid}/metrics";
    foreach ([$server, "$application/metrics", $database] as $path) {
        $get($path, 200)->assertExactJson(['cpu' => null, 'memory' => null]);
        $get($path, 401, 'anonymous');
        $get($path, 403, 'write');
        $get($path, 404, 'foreign');
        $get("$path?minutes=10080", 200);
        $get("$path?minutes=10081", 422)->assertJsonValidationErrorFor('minutes');
        $get("$path?from=2000-01-01T10:00:00Z", 422)->assertJsonValidationErrorFor('from');
    }

    $get("$server?types=disk,load,load,network", 200, 'server')
        ->assertExactJson(['disk' => null, 'load' => null, 'network' => null]);
    $get("$server?types=cpu,gpu,disk", 422)->assertJsonValidationErrorFor('types');
    $get("$server?minutes=abc", 422);
    $get("$server?minutes=0", 422);
    $get("$server?from=9999-12-31T00:00:00Z", 422);
    $get("$server?from=2020-01-02&to=2020-01-01", 422);
    $get("$server?from=2020-01-01&minutes=5", 422);
    $get("$server?from=invalid", 422);
    $get("$application/metrics?types=disk", 200, 'application')->assertExactJson(['cpu' => null, 'memory' => null]);
    $get($database, 404, 'application');

    foreach ([$application, $service] as $path) {
        $get("$path/traffic", 200, 'project')->assertJsonPath('enabled', false)->assertJsonPath('range', '24h');
        $get("$path/traffic?range=7d", 200)->assertJsonPath('range', '7d');
        $get("$path/traffic?range=30d", 200, 'sensitive')->assertJsonPath('breakdowns', null);
        $get("$path/traffic?range=1y", 422)->assertJsonValidationErrorFor('range');
        $get("$path/traffic", 401, 'anonymous');
        $get("$path/traffic", 403, 'write');
        $get("$path/traffic", 404, 'foreign');
    }
};

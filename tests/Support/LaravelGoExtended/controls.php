<?php

return static function (object $f, Closure $get): void {
    foreach (['disable', 'servers/missing/validate'] as $path) {
        $get("/api/v1/$path", 405, 'write')->assertHeader('Allow', 'POST');
        $get("/api/v1/$path", 403);
    }
    $get('/api/v1/deploy', 405, 'deploy')->assertHeader('Allow', 'POST');
    $get('/api/v1/deploy', 401, 'anonymous');
    foreach (['applications/missing', 'services/missing', 'databases/missing', 'services/missing/applications/missing'] as $resource) {
        foreach (['start', 'restart', 'stop'] as $action) {
            $path = "/api/v1/$resource/$action";
            $get($path, 405, 'deploy')->assertHeader('Allow', 'POST');
            $get($path, 403);
        }
    }
};

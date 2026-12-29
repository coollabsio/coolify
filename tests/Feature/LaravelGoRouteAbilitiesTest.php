<?php

use Illuminate\Support\Facades\Route;

/*
 * TestRouteAbilitiesAreThoseOfPHP in backend/internal/access compares the Go routes with the same file.
 * The routes in pending-node-routes.txt have no Go handler yet. The list can only get shorter.
 */
it('lists the token abilities of each API route for the Go API', function () {
    $listed = [];
    $file = fopen(base_path('docs/laravel-go-api.csv'), 'r');
    fgetcsv($file, escape: '');
    while ($row = fgetcsv($file, escape: '')) {
        if ($row[5] !== 'Go') {
            $listed["$row[0] $row[1]"] = $row[7];
        }
    }
    fclose($file);

    $actual = [];
    foreach (Route::getRoutes() as $route) {
        if (! str_starts_with($route->uri(), 'api/') || $route->uri() === 'api/{any}') {
            continue;
        }
        $groups = [];
        foreach (Route::gatherRouteMiddleware($route) as $middleware) {
            if (is_string($middleware) && str_contains($middleware, 'ApiAbility:')) {
                $groups[] = str_replace(',', ' or ', str($middleware)->after('ApiAbility:')->value());
            }
        }
        foreach (array_diff($route->methods(), ['HEAD']) as $method) {
            $actual["$method /{$route->uri()}"] = implode(' and ', $groups);
        }
    }
    $pending = file(base_path('backend/bootstrap/testdata/pending-node-routes.txt'), FILE_IGNORE_NEW_LINES);
    expect(array_values(array_diff($pending, array_keys($actual))))->toBe([], 'These routes are not in PHP: remove them from pending-node-routes.txt')
        ->and(array_values(array_intersect($pending, array_keys($listed))))->toBe([], 'These routes are in laravel-go-api.csv: remove them from pending-node-routes.txt');
    $actual = array_diff_key($actual, array_flip($pending));
    ksort($listed);
    ksort($actual);

    expect($actual)->toBe($listed);
});

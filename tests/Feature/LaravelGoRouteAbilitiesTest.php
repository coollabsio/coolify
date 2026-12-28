<?php

use Illuminate\Support\Facades\Route;

/*
 * TestRouteAbilitiesAreThoseOfPHP in backend/internal/access compares the Go routes with the same file.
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
    ksort($listed);
    ksort($actual);

    expect($actual)->toBe($listed);
});

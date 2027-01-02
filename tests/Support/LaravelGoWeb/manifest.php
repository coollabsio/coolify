<?php

use App\Support\Reicons;
use App\Support\UiStack;
use Illuminate\Routing\Route as LaravelRoute;
use Illuminate\Support\Facades\Route;

/**
 * The part of the PHP application that the Go web server cannot derive: routes with their sorted middleware, and constants.
 * backend/bootstrap/web/generated.json must have the same content.
 *
 * @return array<string, mixed>
 */
function laravelGoWebManifest(): array
{
    $hasSvelteVersion = function (LaravelRoute $route): bool {
        $controller = $route->getAction('ui')['inertia'][0] ?? null;

        return ! (is_string($controller) && method_exists($controller, 'hasSvelteVersion')) || $controller::hasSvelteVersion($route);
    };
    $authPages = (new ReflectionClass(UiStack::class))->getConstant('AUTH_PAGE_ROUTES');
    $common = array_map(class_basename(...), app('router')->resolveMiddleware(['web']));
    $routes = [];
    foreach (Route::getRoutes()->getRoutes() as $route) {
        $middleware = array_map(
            fn (string $name): string => class_basename(strtok($name, ':')).(str_contains($name, ':') ? ':'.str($name)->after(':') : ''),
            app('router')->gatherRouteMiddleware($route),
        );
        // Requests of the API do not reach the Go web server.
        if (preg_match('~^(?:api|_boost)/~', $route->uri()) || str_starts_with((string) $route->getName(), 'dev.')) {
            continue;
        }
        // Other clients than the pages use these routes, for example livewire.js. Go gives them to
        // PHP, and needs to know them: a path that is not in the list gets the 404 page of Go. The terminal server calls
        // terminal.session.end without a CSRF token, and the pages do the same with broadcasting/auth.
        $php = ! in_array('VerifyCsrfToken', $middleware, true) && $route->getName() !== 'terminal.session.end' && $route->uri() !== 'broadcasting/auth';
        $ui = $route->getAction('ui');
        // Go has no possessive quantifiers.
        $pattern = str_replace('++', '+', preg_replace('/^\{(.*)\}sDu$/', '(?s)$1', $route->toSymfonyRoute()->compile()->getRegex()));
        $derived = '(?s)^/'.preg_replace('/\\\\\{(\w+)\\\\\}/', '(?P<$1>[^/]+)', preg_quote(ltrim($route->uri(), '/'))).'$';
        $routes[] = array_filter([
            'name' => $route->getName(),
            'methods' => implode('|', $route->methods()),
            'uri' => $route->uri(),
            'pattern' => stripslashes($pattern) === stripslashes($derived) ? null : $pattern,
            'middleware' => $php ? [] : array_values(array_diff($middleware, $common)),
            'without' => $php ? [] : array_values(array_diff($common, $middleware)),
            'php' => $php,
            'page' => $ui !== null,
            'default' => $ui === null ? null : ($ui['default'] ?? UiStack::LIVEWIRE),
            'svelte' => $ui === null ? in_array($route->getName(), $authPages, true) : $hasSvelteVersion($route),
        ]);
        if ($route->uri() === 'livewire/livewire.js') {
            // The name of the file without APP_DEBUG.
            $routes[] = ['methods' => 'GET|HEAD', 'uri' => 'livewire/livewire.min.js', 'php' => true];
        }
    }

    return [
        'iconSprite' => Reicons::spriteUrl(),
        'boardingPaths' => allowedPathsForBoardingAccounts(),
        'unverifiedPaths' => allowedPathsForInvalidAccounts(),
        'unsubscribedPaths' => allowedPathsForUnsubscribedAccounts(),
        'twoFactorPaths' => allowedPathsForTwoFactorSetup(),
        'announcements' => (object) collect(config('announcements'))->map(fn (array $announcement, string $version): array => ['identifier' => 'announcement:'.$version] + $announcement)->all(),
        'contactUrl' => config('constants.urls.contact'),
        'routes' => $routes,
    ];
}

/** One route per line keeps the file reviewable. */
function laravelGoWebManifestJson(): string
{
    $flags = JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR;
    $manifest = laravelGoWebManifest();
    $routes = array_map(fn (array $route): string => json_encode($route, $flags), $manifest['routes']);
    unset($manifest['routes']);

    return rtrim(json_encode($manifest, $flags), '}').",\"routes\":[\n".implode(",\n", $routes)."\n]}\n";
}

/** backend/internal/webshell/root.html: the document of a Svelte page with markers for what changes with the request. */
function laravelGoWebRoot(string $html): string
{
    $markers = [
        '~http://coolify\.test~' => '{{root}}',
        '~(<title>).*?(</title>)~s' => '$1{{title}}$2',
        '~(<meta name="csrf-token" content=")[^"]*~' => '$1{{csrf}}',
        '~(window\.__coolifyUiPreferred = ).*?;~' => '$1{{preferred}};',
        '~(window\.instanceCustomTheme = )null;~' => '$1{{theme}};',
        '~(\n    )<link rel="preload" as="style".*?( {8})<link rel="preload" as="style".*?</script>~s' => '$1{{css}}$2{{app}}',
        '~(</style>\n {8})\s*(?:<meta name="coolify-realtime".*?</script>\n {8}|)(</head>)~s' => '$1{{auth}}$2',
        '~(window\.__coolifySvelteUris = ).*?;\n~' => '$1{{uris}};'."\n",
        '~(<script data-page="app" type="application/json">).*?(</script>)~s' => '$1{{page}}$2',
    ];
    foreach ($markers as $pattern => $replacement) {
        $html = preg_replace($pattern, $replacement, $html, -1, $count);
        if (! $count) {
            throw new RuntimeException("The root view has no part for $pattern");
        }
    }

    return $html;
}

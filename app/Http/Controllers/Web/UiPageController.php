<?php

namespace App\Http\Controllers\Web;

use App\Http\Controllers\Controller;
use App\Support\UiStack;
use Illuminate\Http\Request;
use Livewire\Drawer\ImplicitRouteBinding;
use Symfony\Component\HttpFoundation\Response;

/**
 * Serves a page that Route::ui() registered: the Svelte (Inertia) controller action or the
 * Livewire full-page component, chosen by UiStack. Route middleware has run before this.
 */
class UiPageController extends Controller
{
    public function __invoke(Request $request): mixed
    {
        $route = $request->route();
        $ui = $route->getAction('ui');

        if (UiStack::for($request, $route) === UiStack::SVELTE) {
            [$controller, $method] = $ui['inertia'];

            return app()->call([app($controller), $method], $route->parameters());
        }

        $component = new $ui['livewire'];
        (new ImplicitRouteBinding(app()))->resolveAllParameters($route, $component);

        return $this->toResponse(app()->call([$component, '__invoke']));
    }

    private function toResponse(mixed $response): mixed
    {
        return $response instanceof Response ? $response : response($response);
    }
}

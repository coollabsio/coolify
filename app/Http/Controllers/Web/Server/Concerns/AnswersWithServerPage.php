<?php

namespace App\Http\Controllers\Web\Server\Concerns;

use Illuminate\Http\Request;
use Illuminate\Support\Facades\Route;
use Inertia\Inertia;

/**
 * A server page action (POST) answers with the page itself and a toast, not with a redirect back: a toast in the
 * session can be lost when another request of the session runs at the same time (StorageController does the same).
 */
trait AnswersWithServerPage
{
    /**
     * Flashes a toast like the Livewire `success` / `error` events (title "Success" / "Error"). The description is HTML.
     */
    protected function flashToast(string $type, string $description): void
    {
        Inertia::flash('toast', ['type' => $type, 'title' => $type === 'success' ? 'Success' : 'Error', 'description' => $description]);
    }

    /**
     * The GET request of the page `$routeName` of the server of this request, with the query of the page that sent
     * it (for example ?ui=svelte). The browser keeps that URL, and ServerLayout::props() reads the page route from it.
     */
    protected function pageRequest(Request $request, string $routeName): Request
    {
        $referer = (string) $request->headers->get('referer');
        $query = parse_url($referer, PHP_URL_HOST) === $request->getHost() ? parse_url($referer, PHP_URL_QUERY) : null;
        $url = route($routeName, ['server_uuid' => $request->route('server_uuid')], absolute: false).($query ? '?'.$query : '');
        Inertia::resolveUrlUsing(fn (): string => $url);

        $pageRequest = Request::create($url, 'GET', server: $request->server->all());
        $pageRequest->setUserResolver($request->getUserResolver());
        $pageRequest->setLaravelSession($request->session());
        $route = (clone Route::getRoutes()->getByName($routeName))->bind($pageRequest);
        $pageRequest->setRouteResolver(fn () => $route);

        return $pageRequest;
    }
}

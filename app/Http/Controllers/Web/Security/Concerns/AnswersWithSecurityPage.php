<?php

namespace App\Http\Controllers\Web\Security\Concerns;

use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Http\Request;
use Inertia\Inertia;

/**
 * A Keys & Tokens page action (POST) answers with the page itself and a toast, not with a redirect back: a toast in
 * the session can be lost when another request of the session runs at the same time (StorageController does the same).
 */
trait AnswersWithSecurityPage
{
    /**
     * Flashes a toast like the Livewire `success` / `error` events (title "Success" / "Error"). The description is HTML.
     */
    protected function flashToast(string $type, string $description): void
    {
        Inertia::flash('toast', ['type' => $type, 'title' => $type === 'success' ? 'Success' : 'Error', 'description' => $description]);
    }

    /**
     * Keeps the browser on the URL of the page `$routeName`, with the query of the page that sent the request (for
     * example ?ui=svelte).
     *
     * @param  array<string, mixed>  $parameters
     */
    protected function keepPageUrl(Request $request, string $routeName, array $parameters = []): void
    {
        $referer = (string) $request->headers->get('referer');
        $query = parse_url($referer, PHP_URL_HOST) === $request->getHost() ? parse_url($referer, PHP_URL_QUERY) : null;
        $url = route($routeName, $parameters, absolute: false).($query ? '?'.$query : '');
        Inertia::resolveUrlUsing(fn (): string => $url);
    }

    /**
     * handleError() of a Livewire component: the text of its `error` event (not escaped).
     */
    protected function errorMessage(\Throwable $e): string
    {
        if ($e instanceof ModelNotFoundException) {
            throw $e;
        }

        try {
            return (string) handleError($e);
        } catch (\Exception $thrown) {
            return $thrown->getMessage();
        }
    }

    /**
     * The first message of each field of a failed validation, as the `errors` prop of an Inertia page.
     *
     * @param  array<string, array<int, string>>  $messages
     * @return array<string, string>
     */
    protected function firstErrors(array $messages): array
    {
        return collect($messages)->map(fn (array $fieldMessages): string => $fieldMessages[0])->all();
    }
}

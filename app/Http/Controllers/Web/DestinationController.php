<?php

namespace App\Http\Controllers\Web;

use App\Actions\Destination\CreateDockerDestination;
use App\Http\Controllers\Controller;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\SwarmDocker;
use Illuminate\Database\UniqueConstraintViolationException;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the destination list (Livewire\Destination\Index) and its "New destination"
 * form (Livewire\Destination\New\Docker).
 */
class DestinationController extends Controller
{
    /**
     * @param  array<string, string>  $errors  the field errors of a failed submit
     */
    public function index(array $errors = []): Response
    {
        $servers = Server::isUsable()->get();
        $destinations = $servers
            ->flatMap(fn (Server $server) => $server->standaloneDockers->concat($server->swarmDockers))
            ->values();
        $canCreate = $servers->isNotEmpty() && Gate::allows('createAnyResource');

        $props = [
            'title' => 'Destinations | Coolify',
            'destinations' => $destinations
                ->map(fn (StandaloneDocker|SwarmDocker $destination): array => [
                    'uuid' => $destination->uuid,
                    'name' => $destination->name,
                    'server' => $destination->server->name,
                    'isSwarm' => $destination instanceof SwarmDocker,
                    'url' => route('destination.show', ['destination_uuid' => $destination->uuid], absolute: false),
                ])
                ->values(),
            'create' => $canCreate ? $this->createForm($servers) : null,
        ];
        if ($errors !== []) {
            $props['errors'] = $errors;
        }

        return Inertia::render('Destination/Index', $props);
    }

    /**
     * Same authorization as Livewire\Destination\New\Docker::submit() (update on the server), plus the
     * createAnyResource gate that shows the form. The server must be a usable server of the current team.
     */
    public function store(Request $request): RedirectResponse|Response
    {
        Gate::authorize('createAnyResource');

        $serverId = $request->input('serverId');
        $server = (is_int($serverId) || is_string($serverId)) && filter_var($serverId, FILTER_VALIDATE_INT) !== false
            ? Server::isUsable()->whereKey((int) $serverId)->first()
            : null;
        if (! $server) {
            return $this->failed($request, 'Server not found.');
        }

        try {
            $this->authorize('update', $server);
            $docker = CreateDockerDestination::run($server, $request->input('name'), $request->input('network'));
        } catch (ValidationException $e) {
            // Livewire shows the message as an error toast and each field error below its input.
            return $this->failed($request, $e->getMessage(), collect($e->errors())->map(fn (array $messages): string => $messages[0])->all());
        } catch (\Throwable $e) {
            // handleError() of the Livewire form.
            return $this->failed($request, $e instanceof UniqueConstraintViolationException
                ? 'Duplicate entry found. Please use a different name.'
                : $e->getMessage());
        }

        return redirect()->route('destination.show', $docker->uuid);
    }

    /**
     * @param  Collection<int, Server>  $servers
     * @return array{url: string, network: string, servers: list<array{value: string, label: string}>}
     */
    private function createForm(Collection $servers): array
    {
        return [
            'url' => route('destination.store', absolute: false),
            'network' => new_public_id(),
            'servers' => $servers->map(fn (Server $server): array => ['value' => (string) $server->id, 'label' => $server->name])->values()->all(),
        ];
    }

    /**
     * Answers the failed submit with the page itself instead of a redirect back, like StorageController: a
     * redirect carries the toast through the session, and a concurrent request of the session can drop it.
     *
     * @param  array<string, string>  $errors
     */
    private function failed(Request $request, string $description, array $errors = []): Response
    {
        Inertia::flash('toast', ['type' => 'error', 'title' => 'Error', 'description' => e($description)]);
        Inertia::resolveUrlUsing(fn (): string => $this->pageUrl($request));

        return $this->index($errors);
    }

    /**
     * The destination list with the query of the page that sent the form (for example ?ui=svelte).
     */
    private function pageUrl(Request $request): string
    {
        $referer = (string) $request->headers->get('referer');
        $query = parse_url($referer, PHP_URL_HOST) === $request->getHost() ? parse_url($referer, PHP_URL_QUERY) : null;

        return route('destination.index', absolute: false).($query ? '?'.$query : '');
    }
}

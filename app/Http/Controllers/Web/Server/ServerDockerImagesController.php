<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\Server\DeleteDockerImage;
use App\Actions\Server\ListDockerImages;
use App\Http\Controllers\Controller;
use App\Models\Server;
use App\Support\ServerLayout;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Str;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the "Images" page of a server (Livewire\Server\DockerImages). The page reads the
 * images over SSH after it is shown (wire:init="load"), and searches, sorts, and pages them in the browser.
 */
class ServerDockerImagesController extends Controller
{
    public function show(Request $request, string $server_uuid): Response|RedirectResponse
    {
        // Livewire mount(): a missing server, or one that the user cannot view, opens the server list.
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->first();
        if (! $server || Gate::denies('view', $server)) {
            return redirect()->route('server.index');
        }
        $parameters = ['server_uuid' => $server->uuid];

        return Inertia::render('Server/DockerImages', [
            'title' => Str::limit($server->name, 10).' > Images | Coolify',
            ...ServerLayout::props($server, $request),
            'canUpdate' => Gate::allows('update', $server),
            'urls' => [
                'list' => route('server.docker-images.list', $parameters, absolute: false),
                'delete' => route('server.docker-images.delete', $parameters, absolute: false),
            ],
        ]);
    }

    /**
     * Livewire DockerImages::load(). POST, so that SwitchToResourceTeam does not switch the team on a refresh.
     *
     * @return JsonResponse {images: list<array<string, mixed>>, usage: array{size: string, reclaimable: string}|null} or 422 {message}
     */
    public function list(string $server_uuid): JsonResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('view', $server);
        // Livewire shows an empty list for a server that is not functional.
        if (! $server->isFunctional()) {
            return response()->json(['images' => [], 'usage' => null]);
        }
        try {
            return response()->json(ListDockerImages::run($server));
        } catch (\Throwable $e) {
            return response()->json(['message' => $e->getMessage()], 422);
        }
    }

    /**
     * Livewire DockerImages::delete(), confirmed in the dialog with the image reference. The images are read from
     * the server again, so only a listed image that no container uses can be deleted.
     *
     * @return JsonResponse {toast, images, usage} or 422 {message}
     */
    public function delete(Request $request, string $server_uuid): JsonResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('update', $server);
        $reference = $request->validate(['reference' => ['required', 'string', 'max:1000']])['reference'];
        try {
            DeleteDockerImage::run($server, ListDockerImages::run($server)['images'], $reference);
        } catch (\Throwable $e) {
            return response()->json(['message' => $e->getMessage()], 422);
        }

        try {
            $list = ListDockerImages::run($server);
        } catch (\Throwable) {
            $list = null;
        }

        return response()->json([
            'toast' => ['type' => 'success', 'title' => 'Success', 'description' => e("Deleted {$reference}.")],
            'images' => $list['images'] ?? null,
            'usage' => $list['usage'] ?? null,
        ]);
    }
}

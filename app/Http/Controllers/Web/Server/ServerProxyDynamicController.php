<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\Proxy\DeleteDynamicConfiguration;
use App\Actions\Proxy\ListDynamicConfigurations;
use App\Actions\Proxy\SaveDynamicConfiguration;
use App\Enums\ProxyTypes;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Server\Concerns\AnswersWithToasts;
use App\Models\Server;
use App\Rules\ValidProxyConfigFilename;
use App\Support\ServerLayout;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the dynamic proxy configurations page of a server
 * (Livewire\Server\Proxy\DynamicConfigurations with DynamicConfigurationNavbar and NewDynamicConfiguration).
 * The files are read over SSH after the page loads (`list`), like the x-init of the Livewire page.
 */
class ServerProxyDynamicController extends Controller
{
    use AnswersWithToasts;

    public function show(Request $request, string $server_uuid): Response|RedirectResponse
    {
        // Livewire mount(): a missing server opens the server list.
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->first();
        if (! $server) {
            return redirect()->route('server.index');
        }
        $parameters = ['server_uuid' => $server->uuid];

        return Inertia::render('Server/Proxy/Dynamic', [
            'title' => 'Proxy Dynamic Configuration | Coolify',
            ...ServerLayout::props($server, $request),
            'isFunctional' => $server->isFunctional(),
            'canUpdate' => Gate::allows('update', $server),
            'isTraefik' => $server->proxyType() === ProxyTypes::TRAEFIK->value,
            'urls' => [
                'list' => route('server.proxy.dynamic-confs.list', $parameters, absolute: false),
                'save' => route('server.proxy.dynamic-confs.save', $parameters, absolute: false),
                'delete' => route('server.proxy.dynamic-confs.delete', $parameters, absolute: false),
            ],
        ]);
    }

    /**
     * Livewire DynamicConfigurations::loadDynamicConfigurations(). A user who cannot edit the server gets the file
     * names only.
     */
    public function list(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($server_uuid);
        try {
            $this->authorize('view', $server);
        } catch (\Throwable $e) {
            return $this->errorToast($e, ['files' => null]);
        }
        // Only a validated server: this logs in over SSH outside the validation limit.
        if (! $server->isFunctional()) {
            return $this->toasts([], ['files' => null]);
        }

        $canUpdate = Gate::allows('update', $server);
        try {
            ['contents' => $contents, 'skipped' => $skipped] = ListDynamicConfigurations::run($server, $canUpdate);
        } catch (\Throwable $e) {
            return $this->errorToast($e, ['files' => null]);
        }

        $files = $contents->map(fn (?string $content, string $key): array => [
            'key' => $key,
            'name' => str_replace('|', '.', $key),
            'content' => $canUpdate ? $content : null,
            'managed' => ListDynamicConfigurations::isManaged(str_replace('|', '.', $key)),
        ])->values()->all();

        $toasts = [];
        if ($canUpdate) {
            if ($skipped->isNotEmpty()) {
                $toasts[] = ['warning', null, e('Some dynamic configurations were not loaded because they exceed the safe display limits: '.$skipped->implode(', '))];
            }
            $toasts[] = ['success', null, 'Dynamic configurations loaded.'];
        }

        return $this->toasts($toasts, ['files' => $files]);
    }

    /**
     * Livewire NewDynamicConfiguration::addDynamicConfiguration() (the Add and Edit dialogs).
     */
    public function save(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($server_uuid);
        $fileName = is_string($request->input('fileName')) ? $request->input('fileName') : '';
        try {
            $this->authorize('update', $server);
            Validator::make(
                ['fileName' => $fileName, 'value' => $request->input('value')],
                ['fileName' => ['required', new ValidProxyConfigFilename], 'value' => 'required'],
            )->validate();
            $value = is_string($request->input('value')) ? $request->input('value') : '';
            validateFilenameSafe($fileName, 'proxy configuration filename');
            $fileName = SaveDynamicConfiguration::normalizeFileName($server, $fileName);
            ['value' => $value] = SaveDynamicConfiguration::run($server, $fileName, $value, $request->boolean('newFile'));
        } catch (\Throwable $e) {
            // The dialog shows the name with the extension, like the Livewire property.
            return $this->errorToast($e, ['fileName' => $fileName]);
        }

        // The dialog keeps the saved name and the normalized file, like the Livewire properties.
        return $this->toasts([['success', null, 'Dynamic configuration saved.']], ['saved' => true, 'fileName' => $fileName, 'value' => $value]);
    }

    /**
     * Livewire DynamicConfigurationNavbar::delete().
     */
    public function delete(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($server_uuid);
        try {
            $this->authorize('update', $server);
            DeleteDynamicConfiguration::run($server, is_string($request->input('fileName')) ? $request->input('fileName') : '');
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return $this->toasts([['success', null, 'File deleted.']], ['deleted' => true]);
    }

    private function server(string $uuid): Server
    {
        return Server::ownedByCurrentTeam()->whereUuid($uuid)->firstOrFail();
    }
}

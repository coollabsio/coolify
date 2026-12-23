<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\Server\UpdateServerAdvancedSettings;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Server\Concerns\AnswersWithServerPage;
use App\Models\Server;
use App\Support\ServerLayout;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the "Advanced" page of a server (Livewire\Server\Advanced).
 */
class ServerAdvancedController extends Controller
{
    use AnswersWithServerPage;

    /**
     * @param  array<string, mixed>|null  $form  the form after a request (the Livewire properties); null: the saved values
     * @param  array<string, string>  $errors
     */
    public function show(Request $request, string $server_uuid, ?array $form = null, array $errors = []): Response|RedirectResponse
    {
        // Livewire mount(): another team's or a missing server opens the server list.
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->first();
        if (! $server) {
            return redirect()->route('server.index');
        }

        $props = [
            'title' => Str::limit($server->name, 10).' > Advanced | Coolify',
            ...ServerLayout::props($server, $request),
            'canUpdate' => Gate::allows('update', $server),
            'form' => $form ?? UpdateServerAdvancedSettings::values($server),
            'url' => route('server.advanced.update', ['server_uuid' => $server->uuid], absolute: false),
        ];
        if ($errors !== []) {
            $props['errors'] = $errors;
        }

        return Inertia::render('Server/Advanced', $props);
    }

    /**
     * Livewire Advanced::submit() and instantSave(): every field is saved, then "Server updated.".
     */
    public function update(Request $request, string $server_uuid): Response|RedirectResponse
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $input = collect(UpdateServerAdvancedSettings::RULES)->keys()
            ->mapWithKeys(fn (string $field): array => [$field => is_scalar($request->input($field)) ? $request->input($field) : null])
            ->all();
        // Like the Livewire properties, a refused save keeps the values that the user entered.
        $form = $input;
        $errors = [];
        try {
            $this->authorize('update', $server);
            UpdateServerAdvancedSettings::run($server, $input);
            $form = null;
            $this->flashToast('success', 'Server updated.');
        } catch (ValidationException $e) {
            $errors = collect($e->errors())->map(fn (array $messages): string => $messages[0])->all();
            $this->flashToast('error', e($e->getMessage()));
        } catch (\InvalidArgumentException $e) {
            // Livewire puts the saved check frequency back.
            $form['serverDiskUsageCheckFrequency'] = $server->settings->server_disk_usage_check_frequency;
            $this->flashToast('error', e($e->getMessage()));
        } catch (\Throwable $e) {
            $this->flashToast('error', e($e->getMessage()));
        }

        return $this->show($this->pageRequest($request, 'server.advanced'), $server_uuid, $form, $errors);
    }
}

<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\Server\SaveServerLogDrains;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Server\Concerns\AnswersWithServerPage;
use App\Models\Server;
use App\Support\ServerLayout;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the "Log Drains" page of a server (Livewire\Server\LogDrains). Save posts the
 * form (submit()), a status listbox posts it at once (instantSave(), which also starts or stops the log drain
 * service). Both answer with the page, whose `form` prop is the form after the request, like the Livewire properties.
 */
class ServerLogDrainsController extends Controller
{
    use AnswersWithServerPage;

    /**
     * @param  array<string, mixed>|null  $form  the form after a request; null: the saved values
     * @param  array<string, string>  $errors
     */
    public function show(Request $request, string $server_uuid, ?array $form = null, array $errors = []): Response
    {
        // Livewire mount(): firstOrFail() through handleError() answers 404.
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $canUpdate = Gate::allows('update', $server);

        $props = [
            'title' => Str::limit($server->name, 10).' > Log Drains | Coolify',
            ...ServerLayout::props($server, $request),
            'isFunctional' => $server->isFunctional(),
            'canUpdate' => $canUpdate,
            'drainActive' => (bool) $server->isLogDrainEnabled(),
            'form' => $form ?? SaveServerLogDrains::values($server, $canUpdate),
            'urls' => [
                'submit' => route('server.log-drains.submit', ['server_uuid' => $server->uuid], absolute: false),
                'instant' => route('server.log-drains.instant', ['server_uuid' => $server->uuid], absolute: false),
            ],
        ];
        if ($errors !== []) {
            $props['errors'] = $errors;
        }

        return Inertia::render('Server/LogDrains', $props);
    }

    /**
     * Livewire LogDrains::submit(): saves every field ("Settings saved.").
     */
    public function submit(Request $request, string $server_uuid): Response
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $form = $this->input($request);
        try {
            $this->authorize('update', $server);
            SaveServerLogDrains::validate($server, $form);
            SaveServerLogDrains::run($server, $form);
            $form = null;
            $this->flashToast('success', 'Settings saved.');
        } catch (\Throwable $e) {
            // handleError(): only the toast, no messages under the fields.
            $this->flashToast('error', e($e->getMessage()));
        }

        return $this->show($this->pageRequest($request, 'server.log-drains'), $server_uuid, $form);
    }

    /**
     * Livewire LogDrains::instantSave() (a status listbox): saves every field, then starts or stops the log drain
     * service.
     */
    public function instant(Request $request, string $server_uuid): Response
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $form = $this->input($request);
        $errors = [];
        try {
            $this->authorize('update', $server);
            SaveServerLogDrains::validate($server, $form);
            SaveServerLogDrains::run($server, $form);
            // Livewire audits the update a second time here.
            SaveServerLogDrains::audit($server, 'updated');
            $form = null;
            $this->flashToast('success', SaveServerLogDrains::applyRuntime($server));
        } catch (ValidationException $e) {
            // handleValidationError(): the messages under the fields and the error toast.
            $errors = $this->messages($e);
            $this->flashToast('error', e($e->getMessage()));
        } catch (\Throwable $e) {
            $form = null;
            $this->flashToast('error', e($e->getMessage()));
        }

        return $this->show($this->pageRequest($request, 'server.log-drains'), $server_uuid, $form, $errors);
    }

    /**
     * The submitted fields, typed like the Livewire properties.
     *
     * @return array<string, mixed>
     */
    private function input(Request $request): array
    {
        $form = [];
        foreach (array_keys(SaveServerLogDrains::COLUMNS) as $field) {
            $value = $request->input($field);
            if (in_array($field, SaveServerLogDrains::ENABLED, true)) {
                $form[$field] = filter_var($value, FILTER_VALIDATE_BOOLEAN);
            } else {
                $form[$field] = is_scalar($value) && (string) $value !== '' ? (string) $value : null;
            }
        }

        return $form;
    }

    /**
     * @return array<string, string>
     */
    private function messages(ValidationException $e): array
    {
        return collect($e->errors())->map(fn (array $messages): string => $messages[0])->all();
    }
}

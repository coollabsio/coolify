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
            'form' => $form ?? SaveServerLogDrains::legacyValues($server, $canUpdate),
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
            ['config' => $config] = SaveServerLogDrains::fromLegacy($form);
            SaveServerLogDrains::validateLegacy($config);
            SaveServerLogDrains::run($server, $config);
            SaveServerLogDrains::audit($server, 'updated');
            $form = null;
            $this->flashToast('success', 'Settings saved.');
        } catch (\Throwable $e) {
            // handleError(): only the toast, no messages under the fields.
            $this->flashToast('error', e($e->getMessage()));
        }

        return $this->show($this->pageRequest($request, 'server.log-drains'), $server_uuid, $form);
    }

    /**
     * Livewire LogDrains::toggleLogDrain() (a status listbox): enables the chosen log drain with the fields and
     * starts the log drain service, or disables the active one and stops the service.
     */
    public function instant(Request $request, string $server_uuid): Response
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $form = $this->input($request);
        $errors = [];
        $previousType = $server->settings->logdrain_type;
        try {
            $this->authorize('update', $server);
            ['type' => $type, 'config' => $config] = SaveServerLogDrains::fromLegacy($form);
            if ($type === null) {
                SaveServerLogDrains::validateLegacy($config);
                SaveServerLogDrains::run($server, $config);
                if ($previousType !== null) {
                    SaveServerLogDrains::disable($server, $previousType);
                }
                $this->flashToast('success', 'Log drain service stopped.');
            } else {
                // The fields of every log drain are saved, so the fields of the other log drains must be valid too.
                SaveServerLogDrains::validateLegacy($config, $type);
                SaveServerLogDrains::enable($server, $type, $config);
                $this->flashToast('success', 'Log drain service started.');
            }
            $form = null;
        } catch (ValidationException $e) {
            // Validation runs before anything is saved: the messages under the fields and the error toast.
            $errors = $this->messages($e);
            $this->flashToast('error', e($e->getMessage()));
        } catch (\Throwable $e) {
            // Restore the saved type, so the page never claims a state that Start/StopLogDrain failed to apply.
            $server->settings->logdrain_type = $previousType;
            $server->settings->save();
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
        foreach (array_keys(SaveServerLogDrains::LEGACY_FIELDS) as $field) {
            $value = $request->input($field);
            if (in_array($field, SaveServerLogDrains::LEGACY_ENABLED, true)) {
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

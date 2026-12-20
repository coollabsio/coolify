<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\Server\SaveServerLogDrains;
use App\Enums\LogDrainType;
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
 * fields of every destination (submit()); "Enable" and "Disable" post them with the destination (toggleLogDrain(),
 * which also starts or stops the log drain service). Both answer with the page, whose `form` prop is the form after
 * the request, like the Livewire properties.
 */
class ServerLogDrainsController extends Controller
{
    use AnswersWithServerPage;

    /**
     * @param  array{selectedLogDrainType: string, logDrainConfig: array<string, array<string, string|null>>}|null  $form  the form after a refused request; null: the saved values
     * @param  array<string, string>  $errors
     */
    public function show(Request $request, string $server_uuid, ?array $form = null, array $errors = [], ?string $selectedLogDrainType = null): Response
    {
        // Livewire mount(): firstOrFail() through handleError() answers 404.
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $canUpdate = Gate::allows('update', $server);
        // Livewire syncData(): the active type, else the destination that the form showed.
        $logDrainType = $server->settings->logdrain_type?->value;

        $props = [
            'title' => Str::limit($server->name, 10).' > Log Drains | Coolify',
            ...ServerLayout::props($server, $request),
            'isFunctional' => $server->isFunctional(),
            'canUpdate' => $canUpdate,
            'drainActive' => (bool) $server->isLogDrainEnabled(),
            'logDrainTypes' => LogDrainType::options(),
            'logDrainType' => $logDrainType,
            'form' => $form ?? [
                'selectedLogDrainType' => $logDrainType ?? $selectedLogDrainType ?? LogDrainType::NewRelic->value,
                'logDrainConfig' => SaveServerLogDrains::config($server, $canUpdate),
            ],
            'urls' => [
                'submit' => route('server.log-drains.submit', ['server_uuid' => $server->uuid], absolute: false),
                'toggle' => route('server.log-drains.instant', ['server_uuid' => $server->uuid], absolute: false),
            ],
        ];
        if ($errors !== []) {
            $props['errors'] = $errors;
        }

        return Inertia::render('Server/LogDrains', $props);
    }

    /**
     * Livewire LogDrains::submit(): saves the fields of every destination ("Settings saved.").
     */
    public function submit(Request $request, string $server_uuid): Response
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $form = $this->input($request);
        $errors = [];
        try {
            $this->authorize('update', $server);
            SaveServerLogDrains::validateConfig($form['logDrainConfig']);
            SaveServerLogDrains::run($server, $form['logDrainConfig']);
            SaveServerLogDrains::audit($server, 'updated');
            $form = null;
            $this->flashToast('success', 'Settings saved.');
        } catch (ValidationException $e) {
            // handleValidationError(): the messages under the fields and the error toast.
            $errors = $this->messages($e);
            $this->flashToast('error', e($e->getMessage()));
        } catch (\Throwable $e) {
            $this->flashToast('error', e($e->getMessage()));
        }

        return $this->show($this->pageRequest($request, 'server.log-drains'), $server_uuid, $form, $errors, $this->selectedType($request));
    }

    /**
     * Livewire LogDrains::toggleLogDrain(): disables the `type` when it is the active one, otherwise enables it with
     * the fields and starts the log drain service.
     */
    public function instant(Request $request, string $server_uuid): Response
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $form = $this->input($request);
        $errors = [];
        try {
            $this->authorize('update', $server);
            $type = $request->input('type');
            $message = SaveServerLogDrains::toggle($server, LogDrainType::tryFrom(is_string($type) ? $type : $form['selectedLogDrainType']), $form['logDrainConfig']);
            $form = null;
            $this->flashToast('success', $message);
        } catch (ValidationException $e) {
            // Validation runs before anything is saved: keep the typed values, with the messages under the fields.
            $errors = $this->messages($e);
            $this->flashToast('error', e($e->getMessage()));
        } catch (\Throwable $e) {
            // toggle() restored the saved type; the page shows the saved state (Livewire syncData()).
            $form = null;
            $this->flashToast('error', e($e->getMessage()));
        }

        return $this->show($this->pageRequest($request, 'server.log-drains'), $server_uuid, $form, $errors, $this->selectedType($request));
    }

    /**
     * The submitted form, typed like the Livewire properties: only the fields of the known destinations.
     *
     * @return array{selectedLogDrainType: string, logDrainConfig: array<string, array<string, string|null>>}
     */
    private function input(Request $request): array
    {
        $config = [];
        foreach (LogDrainType::cases() as $type) {
            foreach (array_keys($type->driver()->fields()) as $key) {
                $value = $request->input("logDrainConfig.{$type->value}.{$key}");
                $config[$type->value][$key] = is_scalar($value) && (string) $value !== '' ? (string) $value : null;
            }
        }

        return ['selectedLogDrainType' => $this->selectedType($request), 'logDrainConfig' => $config];
    }

    private function selectedType(Request $request): string
    {
        return LogDrainType::tryFrom((string) $request->input('selectedLogDrainType'))?->value ?? LogDrainType::NewRelic->value;
    }

    /**
     * @return array<string, string>
     */
    private function messages(ValidationException $e): array
    {
        return collect($e->errors())->map(fn (array $messages): string => $messages[0])->all();
    }
}

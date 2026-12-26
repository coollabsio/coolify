<?php

namespace App\Http\Controllers\Web\Settings;

use App\Actions\Server\CheckCoolifyUpgrade;
use App\Actions\Settings\SaveUpdateSettings;
use App\Http\Controllers\Controller;
use App\Jobs\CheckForUpdatesJob;
use App\Models\InstanceSettings;
use App\Models\Server;
use App\Support\InstancePostgres;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Validator;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the Updates settings page (Livewire\Settings\Updates). Like its mount(), only an
 * instance admin opens it; every mutation also authorizes `update` on the instance settings, like the Livewire actions.
 * Each mutation answers with the page itself (with a toast) instead of a redirect back, like StorageController.
 */
class UpdatesController extends Controller
{
    /**
     * @param  array<string, string>  $errors  the field errors of a failed save
     * @param  array<string, string>  $fieldValues  values that the form takes over (Livewire sets them on a failed submit)
     */
    public function show(array $errors = [], array $fieldValues = []): Response|RedirectResponse
    {
        if (! isInstanceAdmin()) {
            return redirect()->route('dashboard');
        }
        $settings = instanceSettings();

        $props = [
            'title' => 'Update Settings | Coolify',
            'settings' => [
                'auto_update_frequency' => (string) $settings->auto_update_frequency,
                'update_check_frequency' => (string) $settings->update_check_frequency,
                'is_auto_update_enabled' => (bool) $settings->is_auto_update_enabled,
                'docker_registry_url' => $settings->docker_registry_url ?: 'docker.io',
                'update_channel' => (string) $settings->update_channel,
                'update_custom_tag' => $settings->update_custom_tag,
            ],
            // AUTOUPDATE in the environment controls automatic updates; the field is then read-only.
            'autoUpdateLocked' => ! is_null(config('constants.coolify.autoupdate', null)),
            // The large upgrade button of the page (Livewire\Upgrade with full-button), next to "Check now". Like the
            // Livewire page it shows also on Cloud; the upgrade endpoints of the shell refuse it there.
            'fullUpgrade' => fn (): array => [
                ...CheckCoolifyUpgrade::run(true),
                'statusUrl' => route('shell.upgrade.status', absolute: false),
                'startUrl' => route('shell.upgrade.start', absolute: false),
                'settingsUrl' => route('settings.updates', absolute: false),
            ],
            'postgres' => fn (): ?array => InstancePostgres::current()?->toArray(),
            'urls' => [
                'save' => route('settings.updates.save', absolute: false),
                'instantSave' => route('settings.updates.instant-save', absolute: false),
                'check' => route('settings.updates.check', absolute: false),
            ],
            'fieldValues' => (object) $fieldValues,
        ];
        if ($errors !== []) {
            $props['errors'] = $errors;
        }

        return Inertia::render('Settings/Updates', $props);
    }

    /**
     * submit() of the Livewire page: validates every field and both cron expressions, saves, and updates the
     * dynamic proxy configuration of the instance server.
     */
    public function save(Request $request): Response|RedirectResponse
    {
        [$settings, $server] = $this->authorizeSettings();
        $input = $this->input($request);

        $validator = Validator::make($input, [
            'auto_update_frequency' => ['string'],
            'update_check_frequency' => ['string', 'required'],
            'is_auto_update_enabled' => ['boolean'],
            ...SaveUpdateSettings::rules(),
        ]);
        if ($validator->fails()) {
            return $this->failedValidation($request, $validator->errors()->toArray());
        }

        if ($input['is_auto_update_enabled'] && ! validate_cron_expression($input['auto_update_frequency'])) {
            return $this->respond($request, 'error', 'Invalid Cron / Human expression for Auto Update Frequency.',
                empty($input['auto_update_frequency']) ? ['auto_update_frequency' => InstanceSettings::randomAutoUpdateFrequency()] : []);
        }
        if (! validate_cron_expression($input['update_check_frequency'])) {
            return $this->respond($request, 'error', 'Invalid Cron / Human expression for Update Check Frequency.',
                empty($input['update_check_frequency']) ? ['update_check_frequency' => '0 * * * *'] : []);
        }

        $response = $this->store($settings, $server, $input);
        if ($response->errors !== []) {
            return $this->failedValidation($request, $response->errors);
        }
        if ($server && ! $response->isError) {
            try {
                $server->setupDynamicProxyConfiguration();
            } catch (\Throwable $e) {
                return $this->respond($request, 'error', $e->getMessage());
            }
        }

        return $this->respond($request, $response->type, $response->message);
    }

    /**
     * instantSave() of the Livewire page (the "Automatic updates" listbox): saves the current values of every field.
     */
    public function instantSave(Request $request): Response|RedirectResponse
    {
        [$settings, $server] = $this->authorizeSettings();
        $input = $this->input($request);

        $response = $this->store($settings, $server, $input);
        if ($response->errors !== []) {
            return $this->failedValidation($request, $response->errors);
        }

        return $this->respond($request, $response->type, $response->message);
    }

    /**
     * checkManually() of the Livewire page. The client reloads the `upgrade` and `fullUpgrade` props with the answer.
     */
    public function check(Request $request): Response|RedirectResponse
    {
        $this->authorizeSettings();
        $checked = (new CheckForUpdatesJob(cdnTries: 1))->handle();
        if (! $checked) {
            return $this->respond($request, 'error', 'Could not check for updates. Try again later.');
        }

        return $this->respond($request, 'success', instanceSettings()->new_version_available ? 'New version available!' : 'No new version available.');
    }

    /**
     * @param  array{auto_update_frequency: string, update_check_frequency: string, is_auto_update_enabled: bool, docker_registry_url: string, update_channel: string, update_custom_tag: string|null}  $input
     * @return object{type: string, message: string, isError: bool, errors: array<string, string>}
     */
    private function store(InstanceSettings $settings, ?Server $server, array $input): object
    {
        $rules = SaveUpdateSettings::rules();
        if ($settings->is_auto_update_enabled === true) {
            $rules = [...SaveUpdateSettings::autoUpdateFrequencyRules(), ...$rules];
        }
        $validator = Validator::make($input, $rules);
        if ($validator->fails()) {
            return (object) ['type' => 'error', 'message' => '', 'isError' => true, 'errors' => collect($validator->errors()->toArray())->map(fn (array $messages): string => $messages[0])->all()];
        }

        try {
            SaveUpdateSettings::run($settings, $input, $server);
        } catch (\Throwable $e) {
            $settings->refresh();

            return (object) ['type' => 'error', 'message' => $e->getMessage(), 'isError' => true, 'errors' => []];
        }

        return (object) ['type' => 'success', 'message' => 'Settings updated!', 'isError' => false, 'errors' => []];
    }

    /**
     * @return array{0: InstanceSettings, 1: Server|null}
     */
    private function authorizeSettings(): array
    {
        abort_unless(isInstanceAdmin(), 403);
        $settings = instanceSettings();
        $this->authorize('update', $settings);

        return [$settings, isCloud() ? null : Server::findOrFail(0)];
    }

    /**
     * The submitted fields with their types; a missing or wrongly typed field fails validation as an empty value.
     *
     * @return array{auto_update_frequency: string, update_check_frequency: string, is_auto_update_enabled: bool, docker_registry_url: string, update_channel: string, update_custom_tag: string|null}
     */
    private function input(Request $request): array
    {
        $string = fn (string $key): string => is_string($request->input($key)) ? $request->input($key) : '';
        $tag = $request->input('update_custom_tag');

        return [
            'auto_update_frequency' => $string('auto_update_frequency'),
            'update_check_frequency' => $string('update_check_frequency'),
            'is_auto_update_enabled' => $request->boolean('is_auto_update_enabled'),
            'docker_registry_url' => $string('docker_registry_url'),
            'update_channel' => $string('update_channel'),
            'update_custom_tag' => is_string($tag) && $tag !== '' ? $tag : null,
        ];
    }

    /**
     * @param  array<string, string|list<string>>  $errors
     */
    private function failedValidation(Request $request, array $errors): Response|RedirectResponse
    {
        Inertia::resolveUrlUsing(fn (): string => $this->pageUrl($request));

        return $this->show(collect($errors)->map(fn (string|array $messages): string => is_array($messages) ? $messages[0] : $messages)->all());
    }

    /**
     * The toast of a Livewire dispatch('success'|'error', $message): the title is the type, the message the description.
     *
     * @param  array<string, string>  $fieldValues
     */
    private function respond(Request $request, string $type, string $message, array $fieldValues = []): Response|RedirectResponse
    {
        Inertia::flash('toast', ['type' => $type, 'title' => ucfirst($type), 'description' => e($message)]);
        Inertia::resolveUrlUsing(fn (): string => $this->pageUrl($request));

        return $this->show(fieldValues: $fieldValues);
    }

    /**
     * The page URL with the query of the page that sent the form (for example ?ui=svelte).
     */
    private function pageUrl(Request $request): string
    {
        $referer = (string) $request->headers->get('referer');
        $query = parse_url($referer, PHP_URL_HOST) === $request->getHost() ? parse_url($referer, PHP_URL_QUERY) : null;

        return route('settings.updates', absolute: false).($query ? '?'.$query : '');
    }
}

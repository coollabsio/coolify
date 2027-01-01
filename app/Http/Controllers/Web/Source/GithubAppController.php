<?php

namespace App\Http\Controllers\Web\Source;

use App\Actions\Source\CheckGithubAppPermissions;
use App\Actions\Source\DeleteGitSource;
use App\Actions\Source\GithubAppToast;
use App\Actions\Source\SaveGithubApp;
use App\Actions\Source\SyncGithubAppName;
use App\Actions\Source\TestGithubAppConnection;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Source\Concerns\FlashesSessionMessages;
use App\Models\Application;
use App\Models\GithubApp;
use App\Models\PrivateKey;
use App\Support\GitSourceSetupState;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;
use Throwable;

/**
 * The Svelte (Inertia) version of the GitHub App source page (Livewire\Source\Github\Change) with its tabs
 * General, Permissions, Resources, and Danger Zone. The actions answer with JSON: `{toast}` (the Livewire
 * `success` / `error` / `info` events), `{errors}` (validation, shown under the fields), or `{redirect}`.
 */
class GithubAppController extends Controller
{
    use FlashesSessionMessages;

    private const TABS = [
        'source.github.permissions' => 'permissions',
        'source.github.resources' => 'resources',
        'source.github.danger' => 'danger',
    ];

    public function show(Request $request, string $github_app_uuid): Response|RedirectResponse
    {
        $githubApp = $this->githubApp($github_app_uuid);
        $this->authorize('view', $githubApp);
        $user = $request->user();
        $canUpdate = $user->can('update', $githubApp);
        $settings = instanceSettings();
        // Before the redirect below, so that the page that it opens shows the message.
        $this->flashSessionMessages();

        // Livewire mount(): back to the resource creation page after the installation that it started.
        if ($githubApp->installation_id && session('from')) {
            $from = session('from');
            session()->forget('from');
            $sourceId = data_get($from, 'source_id');
            if ($sourceId && $githubApp->id === $sourceId) {
                $parameters = data_get($from, 'parameters');

                return redirect()->route(data_get($from, 'back'), [
                    'environment_uuid' => data_get($parameters, 'environment_uuid'),
                    'project_uuid' => data_get($parameters, 'project_uuid'),
                    'type' => data_get($parameters, 'type'),
                    'destination' => data_get($parameters, 'destination'),
                ]);
            }
        }

        $parameters = ['github_app_uuid' => $githubApp->uuid];
        $activeTab = self::TABS[$request->route()?->getName()] ?? 'general';
        $displayName = (string) str($githubApp->name)->kebab();
        $isRegistered = filled($githubApp->app_id);

        $props = [
            'title' => ($githubApp->name ?: 'GitHub App').' | Sources | Coolify',
            'activeTab' => $activeTab,
            'isRegistered' => $isRegistered,
            'githubApp' => [
                'uuid' => $githubApp->uuid,
                // The confirmation text of the delete dialog (data_get($github_app, 'name')).
                'name' => (string) $githubApp->name,
                'displayName' => $displayName,
                // updatingHtmlUrl(): the API URL follows the HTML URL while it is derived from it.
                'derivedApiUrl' => githubApiUrlFromHtmlUrlOrNull($githubApp->html_url),
                'organization' => $githubApp->organization,
                'isInstalled' => filled($githubApp->installation_id),
                'isConnected' => $githubApp->isConnected(),
            ],
            'can' => [
                'update' => $canUpdate,
                'delete' => $user->can('delete', $githubApp),
                'create' => $user->can('create', $githubApp),
                'makeSystemWide' => $user->can('makeSystemWide', GithubApp::class),
            ],
            'isCloud' => isCloud(),
            'urls' => [
                'save' => route('source.github.save', $parameters, absolute: false),
                'checkPermissions' => route('source.github.check-permissions', $parameters, absolute: false),
                'testConnection' => route('source.github.test-connection', $parameters, absolute: false),
                'syncName' => route('source.github.sync-name', $parameters, absolute: false),
                'manual' => route('source.github.manual', $parameters, absolute: false),
                'delete' => route('source.github.delete', $parameters, absolute: false),
                'settings' => route('settings.index', absolute: false),
                // getInstallationPath() puts a one-time state into the cache; Livewire renders it for updaters only.
                'installation' => $canUpdate ? getInstallationPath($githubApp) : null,
                'rename' => $canUpdate ? $githubApp->settingsUrl() : null,
                'permissions' => getPermissionsPath($githubApp),
            ],
        ];

        if ($isRegistered) {
            $settingsMenuItems = [
                ['label' => 'General', 'route' => 'source.github.show', 'key' => 'general', 'icon' => 'settings'],
                ['label' => 'Permissions', 'route' => 'source.github.permissions', 'key' => 'permissions', 'icon' => 'keys'],
                ['label' => 'Resources', 'route' => 'source.github.resources', 'key' => 'resources', 'icon' => 'grid'],
                ['label' => 'Danger Zone', 'route' => 'source.github.danger', 'key' => 'danger', 'icon' => 'danger'],
            ];
            $props['menu'] = collect($settingsMenuItems)->map(fn (array $item): array => [
                'label' => $item['label'],
                'key' => $item['key'],
                'icon' => $item['icon'],
                'href' => route($item['route'], $parameters, absolute: false),
            ])->all();
            $props['searchItems'] = settingsSearchItems(['GitHub App' => $settingsMenuItems], $parameters);
            // <x-main-nav-menu back-label="Sources" back-title="Back to Integrations" :name="...">.
            $props['navContext'] = [['depth' => 0, 'label' => 'Sources', 'backTitle' => 'Back to Integrations', 'name' => $githubApp->name ?: 'GitHub App']];
            $props['form'] = $this->form($githubApp, $canUpdate, $displayName);
            $props['installationAccount'] = $githubApp->installation_account;
            $props['privateKeys'] = PrivateKey::ownedByCurrentTeamCached()
                ->map(fn (PrivateKey $privateKey): array => ['value' => $privateKey->id, 'label' => $privateKey->name])
                ->values()
                ->all();
            $props['permissions'] = [
                'contents' => $githubApp->contents,
                'metadata' => $githubApp->metadata,
                'pullRequests' => $githubApp->pull_requests,
                'deployments' => $githubApp->deployments,
                'organizationSelfHostedRunners' => $githubApp->organization_self_hosted_runners,
                'actions' => $githubApp->actions,
                'webhookEvents' => implode(', ', $githubApp->webhook_events ?? []),
                'missingDeploymentRequirements' => $githubApp->missingDeploymentRequirements(),
                'missingRunnerRequirements' => $githubApp->missingRunnerRequirements(),
            ];
            $props['applications'] = $activeTab === 'resources' ? $this->applications($githubApp) : [];
        } else {
            $props['registration'] = $this->registration($request, $githubApp, $settings, $canUpdate, $displayName);
        }

        return Inertia::render('Source/Github', $props);
    }

    /**
     * Livewire submit(): validation errors show under the fields; other errors are a toast.
     */
    public function save(Request $request, string $github_app_uuid): JsonResponse
    {
        $githubApp = $this->githubApp($github_app_uuid);
        $values = SaveGithubApp::normalize($this->input($request, $githubApp));

        try {
            $this->authorize('update', $githubApp);
            if (filter_var($values['isSystemWide'], FILTER_VALIDATE_BOOL) && ! $githubApp->is_system_wide) {
                $this->authorize('makeSystemWide', GithubApp::class);
            }
            Validator::make($values, SaveGithubApp::rules($githubApp))->validate();
            SaveGithubApp::run($githubApp, $values);
        } catch (ValidationException $e) {
            return response()->json(['errors' => collect($e->errors())->map(fn (array $messages): string => $messages[0])->all()], 422);
        } catch (Throwable $e) {
            return $this->toast('error', $e);
        }

        return $this->toast('success', 'Github App updated.');
    }

    /**
     * Livewire checkPermissions() (the Refetch button of the Permissions tab).
     */
    public function checkPermissions(string $github_app_uuid): JsonResponse
    {
        $githubApp = $this->githubApp($github_app_uuid);
        try {
            $this->authorize('update', $githubApp);
            [$type, $message] = CheckGithubAppPermissions::run($githubApp);
        } catch (Throwable $e) {
            return $this->toast('error', GithubAppToast::unsupportedKey($e) ?? $e);
        }

        return $this->toast($type, $message);
    }

    /**
     * Livewire testConnection().
     */
    public function testConnection(string $github_app_uuid): JsonResponse
    {
        $githubApp = $this->githubApp($github_app_uuid);
        try {
            $this->authorize('update', $githubApp);
            [$type, $message] = TestGithubAppConnection::run($githubApp);
        } catch (Throwable $e) {
            return $this->toast('error', GithubAppToast::unsupportedKey($e) ?? $e);
        }

        return $this->toast($type, e($message));
    }

    /**
     * Livewire updateGithubAppName() with the App ID and private key of the form. Answers `{toast, name}`.
     */
    public function syncName(Request $request, string $github_app_uuid): JsonResponse
    {
        $githubApp = $this->githubApp($github_app_uuid);
        $request->validate([
            'appId' => ['nullable', 'integer'],
            'privateKeyId' => ['nullable', 'integer'],
        ]);
        try {
            $this->authorize('update', $githubApp);
            [$type, $message, $name] = SyncGithubAppName::run(
                $githubApp,
                $request->filled('appId') ? (int) $request->input('appId') : null,
                $request->filled('privateKeyId') ? (int) $request->input('privateKeyId') : null,
            );
        } catch (Throwable $e) {
            return $this->toast('error', $e);
        }

        return response()->json(['toast' => $this->toastBody($type, $message), 'name' => $name]);
    }

    /**
     * Livewire createGithubAppManually(): placeholder IDs, then the General tab.
     */
    public function manual(string $github_app_uuid): JsonResponse
    {
        $githubApp = $this->githubApp($github_app_uuid);
        $this->authorize('update', $githubApp);

        $githubApp->app_id = 1234567890;
        $githubApp->installation_id = 1234567890;
        $githubApp->save();

        return response()->json([
            'redirect' => route('source.github.show', ['github_app_uuid' => $githubApp->uuid], absolute: false),
            'toast' => $this->toastBody('success', 'Github App updated. You can now configure the details.'),
        ]);
    }

    /**
     * Livewire delete() (no password step). Answers in the contract of components/ui/ModalConfirmation.svelte.
     */
    public function destroy(string $github_app_uuid): JsonResponse
    {
        $githubApp = $this->githubApp($github_app_uuid);
        try {
            $this->authorize('delete', $githubApp);
            $error = DeleteGitSource::run($githubApp);
        } catch (Throwable $e) {
            return $this->toast('error', $e);
        }
        if ($error !== null) {
            return $this->toast('error', $error);
        }

        return response()->json(['redirect' => route('source.all', absolute: false)]);
    }

    private function githubApp(string $uuid): GithubApp
    {
        return GithubApp::ownedByCurrentTeam()->whereUuid($uuid)->firstOrFail();
    }

    /**
     * The form fields (Livewire syncData(false)). The secrets only for users who may update the App.
     *
     * @return array<string, mixed>
     */
    private function form(GithubApp $githubApp, bool $canUpdate, string $displayName): array
    {
        return [
            'name' => $displayName,
            'organization' => $githubApp->organization,
            'apiUrl' => $githubApp->api_url,
            'htmlUrl' => $githubApp->html_url,
            'customUser' => $githubApp->custom_user,
            'customPort' => $githubApp->custom_port,
            'appId' => $githubApp->app_id,
            'installationId' => $githubApp->installation_id,
            'clientId' => $githubApp->client_id,
            'clientSecret' => $canUpdate ? $githubApp->client_secret : null,
            'webhookSecret' => $canUpdate ? $githubApp->webhook_secret : null,
            'isSystemWide' => (bool) $githubApp->is_system_wide,
            'privateKeyId' => $githubApp->private_key_id,
        ];
    }

    /**
     * The values of a save request, typed like the Livewire properties. The permission fields are not on the
     * form: they keep the saved values.
     *
     * @return array<string, mixed>
     */
    private function input(Request $request, GithubApp $githubApp): array
    {
        $string = fn (string $key): ?string => is_scalar($request->input($key)) && $request->input($key) !== '' ? (string) $request->input($key) : null;
        $integer = fn (string $key): mixed => is_numeric($request->input($key)) ? (int) $request->input($key) : $string($key);

        return [
            'name' => $string('name'),
            'organization' => $string('organization'),
            'apiUrl' => $string('apiUrl'),
            'htmlUrl' => $string('htmlUrl'),
            'customUser' => $string('customUser'),
            'customPort' => $integer('customPort'),
            'appId' => $integer('appId'),
            'installationId' => $integer('installationId'),
            'clientId' => $string('clientId'),
            'clientSecret' => $string('clientSecret'),
            'webhookSecret' => $string('webhookSecret'),
            'isSystemWide' => is_bool($request->input('isSystemWide')) ? $request->input('isSystemWide') : $string('isSystemWide'),
            'privateKeyId' => $integer('privateKeyId'),
            'contents' => $githubApp->contents,
            'metadata' => $githubApp->metadata,
            'pullRequests' => $githubApp->pull_requests,
        ];
    }

    /**
     * The registration step of an App without an App ID (manifest flow or manual).
     *
     * @return array<string, mixed>
     */
    private function registration(Request $request, GithubApp $githubApp, mixed $settings, bool $canUpdate, string $displayName): array
    {
        $fqdn = $settings->fqdn;
        $ipv4 = null;
        $ipv6 = null;
        // On cloud, the instance IPs are the addresses of the Coolify hosts. Do not send them to the browser.
        if (! isCloud()) {
            if ($settings->public_ipv4) {
                $ipv4 = 'http://'.$settings->public_ipv4.':'.config('app.port');
            }
            if ($settings->public_ipv6) {
                $ipv6 = 'http://'.formatHostForUrl($settings->public_ipv6).':'.config('app.port');
            }
        }
        $webhookEndpoint = isCloud() && ! isDev()
            ? config('app.url')
            : ($fqdn ?? $ipv4 ?? $ipv6 ?? config('app.url') ?? '');

        return [
            'showEndpointChoice' => ! isCloud() || isDev(),
            'endpointOptions' => collect([$fqdn, $ipv4, $ipv6, config('app.url')])
                ->filter()
                ->map(fn (string $endpoint): array => ['value' => $endpoint, 'label' => 'Use '.$endpoint])
                ->values()
                ->all(),
            'webhookEndpoint' => (string) $webhookEndpoint,
            'hasPublicWebhookEndpoint' => GitSourceSetupState::hasPublicWebhookEndpoint($fqdn, $ipv4, $ipv6),
            'previewDeploymentPermissions' => $request->boolean('previews', true),
            'deploymentStatusPermissions' => $request->boolean('deployments', true),
            'githubRunners' => filled($githubApp->organization) && $request->boolean('runners'),
            'hasOrganization' => filled($githubApp->organization),
            // The manifest form of createGithubApp() in the Blade view; rendered for updaters only.
            'manifest' => $canUpdate ? [
                'name' => $displayName,
                'organization' => $githubApp->organization,
                'htmlUrl' => $githubApp->html_url,
                'state' => GitSourceSetupState::github($githubApp, 'manifest'),
                'isDev' => config('app.env') === 'local',
                'devWebhook' => config('constants.webhooks.dev_webhook'),
            ] : null,
        ];
    }

    /**
     * The applications of the team that use this App (Resources tab), sorted by name like the Blade view.
     *
     * @return list<array{project: string, environment: string, name: string, type: string, href: string|null}>
     */
    private function applications(GithubApp $githubApp): array
    {
        return $githubApp->applications()
            ->whereRelation('environment.project.team', 'id', currentTeam()->id)
            ->get()
            ->sortBy('name', SORT_NATURAL)
            ->map(fn (Application $application): array => [
                'project' => (string) data_get($application->project(), 'name'),
                'environment' => (string) data_get($application, 'environment.name'),
                'name' => (string) $application->name,
                'type' => (string) str($application->type())->headline(),
                'href' => ($link = $application->link()) ? (string) parse_url($link, PHP_URL_PATH) : null,
            ])
            ->values()
            ->all();
    }

    /**
     * @return array{type: string, title: string, description: string}
     */
    private function toastBody(string $type, string $description): array
    {
        return ['type' => $type, 'title' => ucfirst($type), 'description' => $description];
    }

    /**
     * A toast answer. An exception becomes its escaped message, like handleError() of the Livewire page.
     */
    private function toast(string $type, string|Throwable $message): JsonResponse
    {
        if ($message instanceof Throwable) {
            $message = e($message->getMessage());
        }

        return response()->json(['toast' => $this->toastBody($type, $message)]);
    }
}

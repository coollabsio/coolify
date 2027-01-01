<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Shared\SaveManualWebhookSecrets;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Models\Application;
use App\Models\GitlabApp;
use App\Models\NodeWorkload;
use App\Services\ProjectConfig\ManagedResources;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Illuminate\Validation\Rule;
use Spatie\Url\Url;

/**
 * The Webhooks section (Livewire Project\Shared\Webhooks) of applications, databases, services, and cluster
 * applications (a cluster stack has ClusterStackWebhooksSection):
 * components/resource/sections/Webhooks.svelte. The manual webhook secrets are in the props only for users who may
 * update the resource, like Webhooks::canViewSecrets().
 */
class WebhooksSection extends Controller implements ResourceSection, SectionRoutes
{
    private const DESCRIPTIONS = [
        'github' => ['GitHub', 'Accepts JSON or form-urlencoded webhook payloads.'],
        'gitlab' => ['GitLab', 'Use the same secret when configuring the webhook in GitLab.'],
        'bitbucket' => ['Bitbucket', 'Use the same secret when configuring the webhook in Bitbucket.'],
        'gitea' => ['Gitea', 'Use the same secret when configuring the webhook in Gitea.'],
    ];

    public static function routeNames(): array
    {
        return ['project.application.webhooks', 'project.database.webhooks', 'project.service.webhooks', 'project.cluster-application.webhooks'];
    }

    public static function component(): string
    {
        return 'Webhooks';
    }

    public static function props(Model $resource, Request $request): array
    {
        $props = [
            // A cluster application has no type of its own; one that builds from source shows the v4 application page.
            'isApplication' => $resource instanceof NodeWorkload ? $resource->buildsFromSource() : $resource->type() === 'application',
            'deployWebhook' => generateDeployWebhook($resource),
            'apiEnabled' => (bool) instanceSettings()->is_api_enabled,
            'isInstanceAdmin' => isInstanceAdmin(),
            'advancedSettingsUrl' => route('settings.advanced', absolute: false),
        ];
        if (! $props['isApplication']) {
            return $props;
        }
        $type = $resource instanceof NodeWorkload ? 'cluster-application' : 'application';
        $isGitBased = $resource instanceof NodeWorkload ? $resource->buildsFromGit() : $resource->git_based();

        $canUpdate = Gate::allows('update', $resource);
        // The coolify.json read-only lock does not hide the secrets (Livewire Webhooks::canViewSecrets()).
        $canViewSecrets = ManagedResources::canUpdateIgnoringFile($request->user(), $resource);
        $parameters = $request->route()->parameters();
        $urls = collect(array_keys(SaveManualWebhookSecrets::SECRET_FIELDS))
            ->mapWithKeys(fn (string $provider) => [$provider => generateGitManualWebhook($resource, $provider)]);
        $stored = SaveManualWebhookSecrets::storedSecrets($resource);
        $gitlabAppWebhook = $resource instanceof Application && $resource->source instanceof GitlabApp ? Url::fromString(base_url()).'/webhooks/source/gitlab/events' : null;

        return [
            ...$props,
            'canUpdate' => $canUpdate,
            'mode' => match (true) {
                $isGitBased && $urls['github'] && $urls['gitlab'] => 'manual',
                (bool) $gitlabAppWebhook => 'gitlab-app',
                default => 'managed',
            },
            'providers' => collect(SaveManualWebhookSecrets::SECRET_FIELDS)->map(fn (array $field, string $provider): array => [
                'key' => $provider,
                'name' => self::DESCRIPTIONS[$provider][0],
                'description' => self::DESCRIPTIONS[$provider][1],
                'url' => $urls[$provider],
                'property' => $field['property'],
                'secret' => $canViewSecrets ? $stored[$field['property']] : null,
            ])->values()->all(),
            'gitlabAppWebhook' => $gitlabAppWebhook,
            'gitWebhook' => self::repositorySettingsUrl($resource),
            'sourceUrl' => $gitlabAppWebhook && Gate::allows('view', $resource->source)
                ? route('source.gitlab.show', ['gitlab_app_uuid' => $resource->source->uuid], absolute: false)
                : null,
            'urls' => [
                'save' => route("project.{$type}.webhooks.save", $parameters, absolute: false),
                'generate' => route("project.{$type}.webhooks.generate", $parameters, absolute: false),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        if (! in_array($type, ['application', 'cluster-application'], true)) {
            return;
        }
        Route::post('/webhooks', [self::class, 'save'])->name("project.{$type}.webhooks.save");
        Route::post('/webhooks/generate', [self::class, 'generate'])->name("project.{$type}.webhooks.generate");
    }

    /**
     * The webhook settings of the repository at its Git host (Livewire Webhooks::$repositoryWebhookSettingsUrl).
     */
    private static function repositorySettingsUrl(Application|NodeWorkload $resource): ?string
    {
        if ($resource instanceof Application) {
            return filled($resource->gitWebhook) ? $resource->gitWebhook : null;
        }

        return str_starts_with((string) $resource->git_repository, 'https://')
            ? preg_replace('/\.git\z/', '', $resource->git_repository).'/settings/hooks'
            : null;
    }

    /**
     * Livewire Webhooks::submit(). Validation errors answer 422 (shown under the fields).
     */
    public function save(Request $request): JsonResponse
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $resource);

        $secrets = [];
        foreach (SaveManualWebhookSecrets::SECRET_FIELDS as $field) {
            $secrets[$field['property']] = $request->input($field['property']);
        }
        validator($secrets, SaveManualWebhookSecrets::changedSecretRules($resource, $secrets), [], SaveManualWebhookSecrets::attributeNames())->validate();

        try {
            SaveManualWebhookSecrets::run($resource, $secrets);
        } catch (\Throwable $e) {
            return SectionResponse::error($e->getMessage());
        }

        return SectionResponse::success('Webhook secrets saved.');
    }

    /**
     * Livewire Webhooks::generateSecret(): answers the new secret, so unsaved edits of the other secrets stay.
     */
    public function generate(Request $request): JsonResponse
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $resource);
        $request->validate(['provider' => ['required', 'string', Rule::in(array_keys(SaveManualWebhookSecrets::SECRET_FIELDS))]]);
        $provider = (string) $request->input('provider');

        try {
            $secret = SaveManualWebhookSecrets::generate($resource, $provider);
        } catch (\Throwable $e) {
            return SectionResponse::error($e->getMessage());
        }
        $field = SaveManualWebhookSecrets::SECRET_FIELDS[$provider];

        return SectionResponse::toasts([['success', 'Success', "New {$field['label']} generated and saved."]], [
            'property' => $field['property'],
            'secret' => $secret,
        ]);
    }
}

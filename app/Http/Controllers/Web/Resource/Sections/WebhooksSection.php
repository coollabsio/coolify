<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Shared\SaveManualWebhookSecrets;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Models\Application;
use App\Models\GitlabApp;
use App\Services\ProjectConfig\ManagedResources;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Illuminate\Validation\Rule;
use Spatie\Url\Url;

/**
 * The Webhooks section (Livewire Project\Shared\Webhooks) of applications, databases, and services:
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
        return ['project.application.webhooks', 'project.database.webhooks', 'project.service.webhooks'];
    }

    public static function component(): string
    {
        return 'Webhooks';
    }

    public static function props(Model $resource, Request $request): array
    {
        $props = [
            'isApplication' => $resource->type() === 'application',
            'deployWebhook' => generateDeployWebhook($resource),
            'apiEnabled' => (bool) instanceSettings()->is_api_enabled,
            'isInstanceAdmin' => isInstanceAdmin(),
            'advancedSettingsUrl' => route('settings.advanced', absolute: false),
        ];
        if (! $resource instanceof Application) {
            return $props;
        }

        $canUpdate = Gate::allows('update', $resource);
        // The coolify.json read-only lock does not hide the secrets (Livewire Webhooks::canViewSecrets()).
        $canViewSecrets = ManagedResources::canUpdateIgnoringFile($request->user(), $resource);
        $parameters = $request->route()->parameters();
        $urls = collect(array_keys(SaveManualWebhookSecrets::SECRET_FIELDS))
            ->mapWithKeys(fn (string $provider) => [$provider => generateGitManualWebhook($resource, $provider)]);
        $stored = SaveManualWebhookSecrets::storedSecrets($resource);
        $gitlabAppWebhook = $resource->source instanceof GitlabApp ? Url::fromString(base_url()).'/webhooks/source/gitlab/events' : null;

        return [
            ...$props,
            'canUpdate' => $canUpdate,
            'mode' => match (true) {
                $resource->git_based() && $urls['github'] && $urls['gitlab'] => 'manual',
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
            'gitWebhook' => filled($resource->gitWebhook) ? $resource->gitWebhook : null,
            'sourceUrl' => $gitlabAppWebhook && Gate::allows('view', $resource->source)
                ? route('source.gitlab.show', ['gitlab_app_uuid' => $resource->source->uuid], absolute: false)
                : null,
            'urls' => [
                'save' => route('project.application.webhooks.save', $parameters, absolute: false),
                'generate' => route('project.application.webhooks.generate', $parameters, absolute: false),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        if ($type !== 'application') {
            return;
        }
        Route::post('/webhooks', [self::class, 'save'])->name('project.application.webhooks.save');
        Route::post('/webhooks/generate', [self::class, 'generate'])->name('project.application.webhooks.generate');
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

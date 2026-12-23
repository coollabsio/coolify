<?php

namespace App\Actions\Shared;

use App\Rules\ManualWebhookSecret;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Str;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Livewire Project\Shared\Webhooks::submit() and its Svelte endpoint (Sections\WebhooksSection): saves the secrets of
 * the manual Git webhooks of an application. The caller authorizes `update` and validates with changedSecretRules().
 * generate() is Webhooks::generateSecret().
 */
class SaveManualWebhookSecrets
{
    use AsAction;

    /**
     * Each manual webhook provider with its form field, model attribute, and label.
     *
     * @var array<string, array{property: string, attribute: string, label: string}>
     */
    public const SECRET_FIELDS = [
        'github' => ['property' => 'githubManualWebhookSecret', 'attribute' => 'manual_webhook_secret_github', 'label' => 'GitHub webhook secret'],
        'gitlab' => ['property' => 'gitlabManualWebhookSecret', 'attribute' => 'manual_webhook_secret_gitlab', 'label' => 'GitLab webhook secret'],
        'bitbucket' => ['property' => 'bitbucketManualWebhookSecret', 'attribute' => 'manual_webhook_secret_bitbucket', 'label' => 'Bitbucket webhook secret'],
        'gitea' => ['property' => 'giteaManualWebhookSecret', 'attribute' => 'manual_webhook_secret_gitea', 'label' => 'Gitea webhook secret'],
    ];

    /**
     * The stored secret of each form field.
     *
     * @return array<string, string|null>
     */
    public static function storedSecrets(Model $resource): array
    {
        $secrets = [];
        foreach (self::SECRET_FIELDS as $field) {
            $secrets[$field['property']] = data_get($resource, $field['attribute']);
        }

        return $secrets;
    }

    /**
     * Rules only for secrets that differ from the stored value, so existing short secrets keep saving until they are
     * changed.
     *
     * @param  array<string, mixed>  $secrets  By form field.
     * @return array<string, array<int, mixed>>
     */
    public static function changedSecretRules(Model $resource, array $secrets): array
    {
        $rules = [];
        foreach (self::SECRET_FIELDS as $field) {
            $currentValue = data_get($resource, $field['attribute']);
            if (($secrets[$field['property']] ?? null) !== $currentValue) {
                $rules[$field['property']] = ['nullable', 'string', new ManualWebhookSecret($currentValue)];
            }
        }

        return $rules;
    }

    /**
     * @return array<string, string>
     */
    public static function attributeNames(): array
    {
        return collect(self::SECRET_FIELDS)
            ->mapWithKeys(fn (array $field) => [$field['property'] => $field['label']])
            ->all();
    }

    /**
     * @param  array<string, string|null>  $secrets  Validated secrets by form field.
     */
    public function handle(Model $resource, array $secrets): void
    {
        $resource->update(collect(self::SECRET_FIELDS)
            ->mapWithKeys(fn (array $field) => [$field['attribute'] => $secrets[$field['property']] ?? null])
            ->all());
    }

    /**
     * Generates a random secret for one provider and saves it.
     *
     * @param  key-of<self::SECRET_FIELDS>  $provider
     * @return string The new secret.
     */
    public static function generate(Model $resource, string $provider): string
    {
        if (! array_key_exists($provider, self::SECRET_FIELDS)) {
            throw new \InvalidArgumentException('Unknown webhook provider.');
        }
        $secret = Str::random(40);
        $resource->update([self::SECRET_FIELDS[$provider]['attribute'] => $secret]);

        return $secret;
    }
}

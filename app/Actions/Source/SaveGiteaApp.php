<?php

namespace App\Actions\Source;

use App\Models\GiteaApp;
use App\Rules\SafeExternalUrl;
use Illuminate\Validation\Rule;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the settings form of a Gitea or Forgejo source. The Livewire page (Livewire\Source\Gitea\Change) and its Svelte
 * version (Web\Source\GitOAuthSourceController) use this action. The caller authorizes `update` (and
 * `makeSystemWide` when the source becomes system wide) and validates the values with rules().
 */
class SaveGiteaApp
{
    use AsAction;

    /** The field names (the Livewire properties) of the form. */
    public const FIELDS = ['name', 'apiUrl', 'htmlUrl', 'customUser', 'customPort', 'clientId', 'clientSecretInput', 'webhookSecret', 'organization', 'isSystemWide', 'privateKeyId'];

    /**
     * @return array<string, mixed>
     */
    public static function rules(GiteaApp $giteaApp): array
    {
        return [
            'name' => 'required|string',
            'apiUrl' => ['required', 'string', 'url', SafeExternalUrl::forGitSource()],
            'htmlUrl' => ['required', 'string', 'url', SafeExternalUrl::forGitSource()],
            'customUser' => 'required|string',
            'customPort' => 'required|int',
            'clientId' => 'nullable|string',
            'clientSecretInput' => 'nullable|string',
            'webhookSecret' => 'nullable|string',
            'organization' => 'nullable|string',
            'isSystemWide' => 'required|bool',
            'privateKeyId' => ['nullable', 'integer', Rule::exists('private_keys', 'id')->where('team_id', $giteaApp->team_id)],
        ];
    }

    /**
     * An empty secret keeps the saved one.
     *
     * @param  array<string, mixed>  $values  the FIELDS, validated
     */
    public function handle(GiteaApp $giteaApp, array $values, ?string $redirectUri): void
    {
        $giteaApp->name = $values['name'];
        $giteaApp->api_url = $values['apiUrl'];
        $giteaApp->html_url = rtrim($values['htmlUrl'], '/');
        $giteaApp->custom_user = $values['customUser'];
        $giteaApp->custom_port = $values['customPort'];
        $giteaApp->client_id = $values['clientId'];
        if (! empty($values['clientSecretInput'])) {
            $giteaApp->client_secret = $values['clientSecretInput'];
        }
        if (! empty($values['webhookSecret'])) {
            $giteaApp->webhook_secret = $values['webhookSecret'];
        }
        $giteaApp->organization = $values['organization'];
        $giteaApp->is_system_wide = $values['isSystemWide'];
        $giteaApp->private_key_id = $values['privateKeyId'];
        $giteaApp->redirect_uri = $redirectUri;
        $giteaApp->save();
    }
}

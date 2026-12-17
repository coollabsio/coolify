<?php

namespace App\Actions\Source;

use App\Models\GitlabApp;
use App\Rules\SafeExternalUrl;
use Illuminate\Validation\Rule;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the settings form of a GitLab source. The Livewire page (Livewire\Source\Gitlab\Change) and its Svelte
 * version (Web\Source\GitOAuthSourceController) use this action. The caller authorizes `update` (and
 * `makeSystemWide` when the source becomes system wide) and validates the values with rules().
 */
class SaveGitlabApp
{
    use AsAction;

    /** The field names (the Livewire properties) of the form. */
    public const FIELDS = ['name', 'apiUrl', 'htmlUrl', 'customUser', 'customPort', 'clientId', 'clientSecretInput', 'webhookToken', 'groupName', 'isSystemWide', 'privateKeyId'];

    /**
     * @return array<string, mixed>
     */
    public static function rules(GitlabApp $gitlabApp): array
    {
        return [
            'name' => 'required|string',
            'apiUrl' => ['required', 'string', 'url', SafeExternalUrl::forGitSource()],
            'htmlUrl' => ['required', 'string', 'url', SafeExternalUrl::forGitSource()],
            'customUser' => 'required|string',
            'customPort' => 'required|int',
            'clientId' => 'nullable|string',
            'clientSecretInput' => 'nullable|string',
            'webhookToken' => 'nullable|string',
            'groupName' => 'nullable|string',
            'isSystemWide' => 'required|bool',
            'privateKeyId' => ['nullable', 'integer', Rule::exists('private_keys', 'id')->where('team_id', $gitlabApp->team_id)],
        ];
    }

    /**
     * An empty secret keeps the saved one.
     *
     * @param  array<string, mixed>  $values  the FIELDS, validated
     */
    public function handle(GitlabApp $gitlabApp, array $values, ?string $redirectUri): void
    {
        $gitlabApp->name = $values['name'];
        $gitlabApp->api_url = $values['apiUrl'];
        $gitlabApp->html_url = rtrim($values['htmlUrl'], '/');
        $gitlabApp->custom_user = $values['customUser'];
        $gitlabApp->custom_port = $values['customPort'];
        $gitlabApp->client_id = $values['clientId'];
        if (! empty($values['clientSecretInput'])) {
            $gitlabApp->client_secret = $values['clientSecretInput'];
        }
        if (! empty($values['webhookToken'])) {
            $gitlabApp->webhook_token = $values['webhookToken'];
        }
        $gitlabApp->group_name = $values['groupName'];
        $gitlabApp->is_system_wide = $values['isSystemWide'];
        $gitlabApp->private_key_id = $values['privateKeyId'];
        $gitlabApp->redirect_uri = $redirectUri;
        $gitlabApp->save();
    }
}

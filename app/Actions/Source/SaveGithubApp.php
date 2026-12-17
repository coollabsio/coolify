<?php

namespace App\Actions\Source;

use App\Models\GithubApp;
use App\Rules\SafeExternalUrl;
use Illuminate\Validation\Rule;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the settings form of a GitHub App source. The Livewire page (Livewire\Source\Github\Change) and its Svelte
 * version (Web\Source\GithubAppController) use this action. The caller authorizes `update` (and `makeSystemWide`
 * when the source becomes system wide) and validates the values with rules().
 */
class SaveGithubApp
{
    use AsAction;

    /** The field names (the Livewire properties) of the form. */
    public const FIELDS = [
        'name', 'organization', 'apiUrl', 'htmlUrl', 'customUser', 'customPort', 'appId', 'installationId', 'clientId',
        'clientSecret', 'webhookSecret', 'isSystemWide', 'privateKeyId', 'contents', 'metadata', 'pullRequests',
    ];

    /**
     * @return array<string, mixed>
     */
    public static function rules(GithubApp $githubApp): array
    {
        return [
            'name' => 'required|string',
            'organization' => ['nullable', 'string', 'regex:/\A[^\s\/?#]+\z/'],
            'apiUrl' => ['required', 'string', 'url', SafeExternalUrl::forGitSource()],
            'htmlUrl' => ['required', 'string', 'url', SafeExternalUrl::forGitSource()],
            'customUser' => 'required|string',
            'customPort' => 'required|int',
            'appId' => 'nullable|int',
            'installationId' => 'nullable|int',
            'clientId' => 'nullable|string',
            'clientSecret' => 'nullable|string',
            'webhookSecret' => 'nullable|string',
            'isSystemWide' => 'required|bool',
            'contents' => 'nullable|string',
            'metadata' => 'nullable|string',
            'pullRequests' => 'nullable|string',
            'privateKeyId' => ['nullable', 'integer', Rule::exists('private_keys', 'id')->where('team_id', $githubApp->team_id)],
        ];
    }

    /**
     * The organization without slashes, and the API URL of the HTML URL when it is empty.
     *
     * @param  array<string, mixed>  $values
     * @return array<string, mixed>
     */
    public static function normalize(array $values): array
    {
        $values['organization'] = normalizeGithubOrganization($values['organization'] ?? null);
        $values['apiUrl'] = filled($values['apiUrl'] ?? null)
            ? $values['apiUrl']
            : (githubApiUrlFromHtmlUrlOrNull($values['htmlUrl'] ?? null) ?? '');

        return $values;
    }

    /**
     * @param  array<string, mixed>  $values  the FIELDS, validated
     */
    public function handle(GithubApp $githubApp, array $values): void
    {
        $values = self::normalize($values);

        $githubApp->name = $values['name'];
        $githubApp->organization = $values['organization'];
        $githubApp->api_url = $values['apiUrl'];
        $githubApp->html_url = $values['htmlUrl'];
        $githubApp->custom_user = $values['customUser'];
        $githubApp->custom_port = $values['customPort'];
        $githubApp->app_id = $values['appId'];
        $githubApp->installation_id = $values['installationId'];
        $githubApp->client_id = $values['clientId'];
        $githubApp->client_secret = $values['clientSecret'];
        $githubApp->webhook_secret = $values['webhookSecret'];
        $githubApp->is_system_wide = $values['isSystemWide'];
        $githubApp->private_key_id = $values['privateKeyId'];
        $githubApp->contents = $values['contents'];
        $githubApp->metadata = $values['metadata'];
        $githubApp->pull_requests = $values['pullRequests'];
        $githubApp->save();
    }
}

<?php

namespace App\Actions\Source;

use App\Models\GithubApp;
use App\Rules\SafeExternalUrl;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The "New GitHub App" form: Livewire\Source\Github\Create and its Svelte version (Web\Source\SourceController).
 * The caller authorizes `create`, keeps the form on the team that it was opened for, normalizes the values with
 * normalize(), and validates them with rules() and messages(). The action authorizes `makeSystemWide`.
 */
class CreateGithubApp
{
    use AsAction;

    /** The field names (the Livewire properties) of the form. */
    public const FIELDS = ['name', 'organization', 'api_url', 'html_url', 'custom_user', 'custom_port', 'is_system_wide', 'use_for_pull_request_previews', 'use_for_github_deployments', 'use_for_github_runners'];

    /**
     * Trims the organization and fills an empty API URL from the HTML URL.
     *
     * @param  array<string, mixed>  $values
     * @return array<string, mixed>
     */
    public static function normalize(array $values): array
    {
        if (is_string($values['organization'] ?? null) || ($values['organization'] ?? null) === null) {
            $values['organization'] = normalizeGithubOrganization($values['organization'] ?? null);
        }
        if (blank($values['api_url'] ?? null) && is_string($values['html_url'] ?? null)) {
            $values['api_url'] = githubApiUrlFromHtmlUrlOrNull($values['html_url']) ?? '';
        }

        return $values;
    }

    /**
     * @return array<string, mixed>
     */
    public static function rules(bool $useForGithubRunners): array
    {
        return [
            'name' => 'required|string',
            'organization' => [$useForGithubRunners ? 'required' : 'nullable', 'string', 'regex:/\A[^\s\/?#]+\z/'],
            'api_url' => ['required', 'string', 'url', SafeExternalUrl::forGitSource()],
            'html_url' => ['required', 'string', 'url', SafeExternalUrl::forGitSource()],
            'custom_user' => 'required|string',
            'custom_port' => 'required|int',
            'is_system_wide' => 'required|bool',
            'use_for_pull_request_previews' => 'required|bool',
            'use_for_github_deployments' => 'required|bool',
            'use_for_github_runners' => 'required|bool',
        ];
    }

    /**
     * @return array<string, string>
     */
    public static function messages(): array
    {
        return [
            'organization.required' => 'GitHub Actions runners are registered at organization level. Enter the organization.',
        ];
    }

    /**
     * @param  array<string, mixed>  $values  the FIELDS, normalized and validated
     */
    public function handle(array $values, int $teamId): GithubApp
    {
        $isSystemWide = (bool) $values['is_system_wide'];
        if ($isSystemWide) {
            Gate::authorize('makeSystemWide', GithubApp::class);
        }

        $githubApp = GithubApp::create([
            'name' => $values['name'],
            'organization' => $values['organization'],
            'api_url' => $values['api_url'],
            'html_url' => $values['html_url'],
            'custom_user' => $values['custom_user'],
            'custom_port' => (int) $values['custom_port'],
            'is_system_wide' => $isSystemWide,
            'team_id' => $teamId,
        ]);
        if (session('from')) {
            session(['from' => session('from') + ['source_id' => $githubApp->id]]);
        }

        return $githubApp;
    }
}

<?php

namespace App\Actions\Source;

use App\Models\GiteaApp;
use App\Rules\SafeExternalUrl;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Str;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The "New Gitea / Forgejo App" form: Livewire\Source\Gitea\Create and its Svelte version (Web\Source\SourceController).
 * The caller authorizes `create`, keeps the form on the team that it was opened for, normalizes the values with
 * normalize(), and validates them with rules(). The action authorizes `makeSystemWide`.
 */
class CreateGiteaApp
{
    use AsAction;

    /** @var array<string, string> Hosted instances that the provider choice fills in. */
    public const HOSTED_PROVIDERS = [
        'gitea.com' => 'https://gitea.com',
        'codeberg.org' => 'https://codeberg.org',
    ];

    /** The field names (the Livewire properties) of the form. */
    public const FIELDS = ['name', 'html_url', 'api_url', 'custom_user', 'custom_port', 'is_system_wide', 'organization'];

    public static function apiUrlFromHtmlUrl(string $htmlUrl): string
    {
        return rtrim($htmlUrl, '/').'/api/v1';
    }

    /**
     * Trims the trailing slash of the URLs and fills an empty API URL from the HTML URL.
     *
     * @param  array<string, mixed>  $values
     * @return array<string, mixed>
     */
    public static function normalize(array $values): array
    {
        if (is_string($values['html_url'] ?? null)) {
            $values['html_url'] = rtrim($values['html_url'], '/');
        }
        if (filled($values['api_url'] ?? null)) {
            if (is_string($values['api_url'])) {
                $values['api_url'] = rtrim($values['api_url'], '/');
            }
        } elseif (is_string($values['html_url'] ?? null)) {
            $values['api_url'] = self::apiUrlFromHtmlUrl($values['html_url']);
        }

        return $values;
    }

    /**
     * @return array<string, mixed>
     */
    public static function rules(): array
    {
        return [
            'name' => 'required|string',
            'html_url' => ['required', 'string', 'url', SafeExternalUrl::forGitSource()],
            'api_url' => ['required', 'string', 'url', SafeExternalUrl::forGitSource()],
            'custom_user' => 'required|string',
            'custom_port' => 'required|int',
            'is_system_wide' => 'required|bool',
            'organization' => 'nullable|string',
        ];
    }

    /**
     * @param  array<string, mixed>  $values  the FIELDS, normalized and validated
     */
    public function handle(array $values, int $teamId): GiteaApp
    {
        $isSystemWide = (bool) $values['is_system_wide'];
        if ($isSystemWide) {
            Gate::authorize('makeSystemWide', GiteaApp::class);
        }

        $app = GiteaApp::create([
            'name' => $values['name'],
            'api_url' => $values['api_url'],
            'html_url' => $values['html_url'],
            'custom_user' => $values['custom_user'],
            'custom_port' => (int) $values['custom_port'],
            'is_system_wide' => $isSystemWide,
            'organization' => $values['organization'],
            'webhook_secret' => Str::random(32),
            'team_id' => $teamId,
        ]);

        if (session('from')) {
            session(['from' => session('from') + ['source_id' => $app->id]]);
        }

        return $app;
    }
}

<?php

namespace App\Support;

use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Str;

/**
 * The one-time `state` values of the setup flows of the Git sources (GitHub App manifest, GitLab and Gitea OAuth).
 * The webhook controllers (Webhook\Github, Webhook\Gitlab, Webhook\Gitea) pull them from the cache. Used by the
 * Livewire source pages and their Svelte versions (Web\Source\*).
 */
final class GitSourceSetupState
{
    /**
     * A state for the GitHub App manifest or installation flow (Webhook\Github reads `action`).
     */
    public static function github(GithubApp $githubApp, string $action): string
    {
        $state = Str::random(64);

        Cache::put('github-app-setup-state:'.hash('sha256', $state), [
            'action' => $action,
            'github_app_id' => $githubApp->id,
            'team_id' => $githubApp->team_id,
            'user_id' => auth()->id(),
        ], now()->addMinutes(60));

        return $state;
    }

    /**
     * A state for the OAuth authorization of a Gitea source, bound to the current team and user.
     */
    public static function gitea(GiteaApp $source): string
    {
        $state = Str::random(64);

        Cache::put(self::giteaStateKey($state), [
            'gitea_app_id' => $source->id,
            'team_id' => currentTeam()->id,
            'user_id' => auth()->id(),
        ], now()->addMinutes(60));

        return $state;
    }

    /**
     * A state for the OAuth authorization of a GitLab source, bound to the current team and user.
     *
     * @param  string  $scope  Scope that the authorization asks for. It selects which token the callback stores.
     * @param  bool  $renewMainToken  Continue with the main token after the clone token, also when the source has one.
     */
    public static function gitlab(GitlabApp $source, string $scope, bool $renewMainToken = false): string
    {
        $state = Str::random(64);

        Cache::put(self::gitlabStateKey($state), [
            'gitlab_app_id' => $source->id,
            'team_id' => currentTeam()->id,
            'user_id' => auth()->id(),
            'scope' => $scope,
            'renew_main_token' => $renewMainToken,
        ], now()->addMinutes(60));

        return $state;
    }

    /**
     * Whether GitHub can reach one of the instance endpoints. APP_URL stays http://localhost on a default install.
     */
    public static function hasPublicWebhookEndpoint(?string $fqdn, ?string $ipv4, ?string $ipv6): bool
    {
        if (filled($fqdn) || filled($ipv4) || filled($ipv6)) {
            return true;
        }

        $host = strtolower(trim((string) parse_url((string) config('app.url'), PHP_URL_HOST), '[]'));
        if ($host === '' || $host === 'localhost' || str_ends_with($host, '.localhost')) {
            return false;
        }

        return filter_var($host, FILTER_VALIDATE_IP) === false || DnsRecordHints::isPublicAddress($host);
    }

    public static function giteaStateKey(string $state): string
    {
        return 'gitea-app-oauth-state:'.hash('sha256', $state);
    }

    public static function gitlabStateKey(string $state): string
    {
        return 'gitlab-app-oauth-state:'.hash('sha256', $state);
    }
}

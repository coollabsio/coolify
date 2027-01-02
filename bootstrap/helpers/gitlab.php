<?php

use App\Models\GitlabApp;
use App\Models\PrivateKey;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Http;

/**
 * @param  string  $prefix  Column prefix of the token: empty for the main token, `clone_` for the clone token.
 */
function refreshGitlabToken(GitlabApp $source, string $prefix = ''): void
{
    if (! $source->{"{$prefix}refresh_token"}) {
        throw new RuntimeException('GitLab source has no refresh token. Please reconnect the GitLab app.');
    }

    $isFresh = fn (): bool => $source->{"{$prefix}expires_at"} && $source->{"{$prefix}expires_at"} > time() + 60;
    if ($isFresh()) {
        return;
    }

    $lock = Cache::lock("gitlab_{$prefix}token_refresh_{$source->id}", 20);
    if (! $lock->block(20)) {
        $source->refresh();
        if ($isFresh()) {
            return;
        }
        throw new RuntimeException('GitLab token refresh timed out. Please try again.');
    }

    try {
        $source->refresh();
        if ($isFresh()) {
            return;
        }

        $baseUrl = rtrim($source->html_url, '/');

        $response = Http::GitSource($baseUrl)->asForm()->post("{$baseUrl}/oauth/token", [
            'client_id' => $source->client_id,
            'client_secret' => $source->client_secret,
            'refresh_token' => $source->{"{$prefix}refresh_token"},
            'grant_type' => 'refresh_token',
            'redirect_uri' => $source->redirect_uri,
        ]);

        if (! $response->successful()) {
            $error = data_get($response->json(), 'error_description', $response->body());
            throw new RuntimeException("Failed to refresh GitLab token: {$error}");
        }

        storeGitlabToken($source, $response->json(), $prefix);
    } finally {
        $lock->release();
    }
}

/**
 * @param  array<string, mixed>|null  $data  Answer of the GitLab token endpoint. It is null when the answer is not JSON, and the array access then throws an exception that the callers report.
 */
function storeGitlabToken(GitlabApp $source, ?array $data, string $prefix = ''): void
{
    $source->update([
        "{$prefix}access_token" => $data['access_token'],
        "{$prefix}refresh_token" => $data['refresh_token'],
        "{$prefix}expires_at" => time() + ($data['expires_in'] ?? 7200),
    ]);
}

function gitlabAuthorizationUrl(string $htmlUrl, ?string $clientId, ?string $redirectUri, string $scope, string $state): string
{
    return rtrim($htmlUrl, '/').'/oauth/authorize?'.http_build_query([
        'client_id' => $clientId,
        'redirect_uri' => $redirectUri,
        'response_type' => 'code',
        'scope' => $scope,
        'state' => $state,
    ]);
}

function gitlabApi(GitlabApp $source, string $endpoint, string $method = 'get', ?array $data = null): array
{
    refreshGitlabToken($source);

    $apiUrl = $source->apiUrlBase();

    $client = Http::GitLab($apiUrl, $source->access_token)
        ->timeout(20)
        ->retry(3, 200, throw: false);

    if ($data && in_array(strtolower($method), ['post', 'patch', 'put'])) {
        $response = $client->$method($endpoint, $data);
    } else {
        $response = $client->$method($endpoint);
    }

    if (! $response->successful()) {
        $errorMessage = data_get($response->json(), 'message', $response->body());
        throw new RuntimeException("GitLab API call failed: {$errorMessage}");
    }

    return [
        'data' => collect($response->json()),
        'total' => (int) $response->header('x-total', 0),
    ];
}

function gitlabAppPrivateKey(GitlabApp $source): ?PrivateKey
{
    $privateKey = $source->privateKey;

    return $privateKey?->team_id === $source->team_id ? $privateKey : null;
}

/**
 * The token that git uses on a server. Sources from before the clone token use the main token until an admin approves one.
 */
function generateGitlabCloneToken(GitlabApp $source): string
{
    $prefix = $source->hasCloneToken() ? 'clone_' : '';
    refreshGitlabToken($source, $prefix);

    return $source->{"{$prefix}access_token"};
}

function loadGitlabRepositories(GitlabApp $source, int $page = 1): array
{
    refreshGitlabToken($source);

    $apiUrl = $source->apiUrlBase();
    $response = Http::GitLab($apiUrl, $source->access_token)
        ->timeout(20)
        ->retry(3, 200, throw: false)
        ->get('/projects', [
            'membership' => 'true',
            'per_page' => 100,
            'page' => $page,
            'order_by' => 'name',
            'sort' => 'asc',
        ]);

    if (! $response->successful()) {
        return ['total_count' => 0, 'has_more' => false, 'repositories' => []];
    }

    $projects = collect($response->json());
    $rawCount = count($response->json());
    $hasMore = $rawCount === 100;

    $groupName = $source->group_name;
    if (! empty($groupName)) {
        $groups = collect(explode(',', $groupName))->map(fn ($g) => strtolower(trim($g)))->filter();
        $projects = $projects->filter(function ($project) use ($groups) {
            $namespacePath = strtolower(data_get($project, 'namespace.full_path', ''));

            return $groups->contains(fn ($group) => $namespacePath === $group || str_starts_with($namespacePath, $group.'/'));
        });
    }

    return [
        'total_count' => $projects->count(),
        'has_more' => $hasMore,
        'repositories' => $projects->map(fn ($project) => [
            'id' => data_get($project, 'id'),
            'name' => data_get($project, 'name'),
            'path_with_namespace' => data_get($project, 'path_with_namespace'),
            'default_branch' => data_get($project, 'default_branch', 'main'),
            'web_url' => data_get($project, 'web_url'),
            'namespace' => [
                'full_path' => data_get($project, 'namespace.full_path'),
                'kind' => data_get($project, 'namespace.kind'),
            ],
        ])->values()->all(),
    ];
}

function loadGitlabBranches(GitlabApp $source, int $projectId, int $page = 1): array
{
    refreshGitlabToken($source);

    $apiUrl = $source->apiUrlBase();
    $response = Http::GitLab($apiUrl, $source->access_token)
        ->timeout(20)
        ->retry(3, 200, throw: false)
        ->get("/projects/{$projectId}/repository/branches", [
            'per_page' => 100,
            'page' => $page,
        ]);

    if (! $response->successful()) {
        return [];
    }

    return $response->json();
}

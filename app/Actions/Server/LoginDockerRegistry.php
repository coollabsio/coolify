<?php

namespace App\Actions\Server;

use App\Models\Server;
use App\Services\DockerRegistryLogins;
use Illuminate\Support\Collection;
use Lorisleiva\Actions\Concerns\AsAction;
use Throwable;

/**
 * Runs docker login for one registry on one or more servers. Livewire\Server\DockerRegistries\Login and its Svelte
 * version (Web\Server\DockerRegistriesController) use this action. The caller authorizes `update` on each server
 * and validates the input with rules() and messages() first.
 */
class LoginDockerRegistry
{
    use AsAction;

    /**
     * A provider with a registry has one fixed host. A provider with a host pattern has one host per region or account,
     * so the user types it and it must match the pattern.
     *
     * @var array<string, array{label: string, registry: string, username: string, placeholder: string, hint: string, host_pattern?: string}>
     */
    public const PROVIDERS = [
        'dockerhub' => ['label' => 'Docker Hub', 'registry' => 'docker.io', 'username' => '', 'placeholder' => 'docker.io', 'hint' => 'Use your Docker Hub username and a personal access token.'],
        'ghcr' => ['label' => 'GitHub Container Registry', 'registry' => 'ghcr.io', 'username' => '', 'placeholder' => 'ghcr.io', 'hint' => 'Use your GitHub username and a personal access token (classic) with the read:packages scope.'],
        'gitlab' => ['label' => 'GitLab Container Registry', 'registry' => 'registry.gitlab.com', 'username' => '', 'placeholder' => 'registry.gitlab.com', 'hint' => 'Use a deploy token or a personal access token with the read_registry scope.'],
        'google' => ['label' => 'Google Artifact Registry', 'registry' => '', 'username' => '_json_key', 'placeholder' => 'europe-west1-docker.pkg.dev', 'hint' => 'Paste the JSON key of a service account with the Artifact Registry Reader role.', 'host_pattern' => '/(^|\.)gcr\.io$|-docker\.pkg\.dev$/'],
        'azure' => ['label' => 'Azure Container Registry', 'registry' => '', 'username' => '', 'placeholder' => 'myregistry.azurecr.io', 'hint' => 'Use a service principal ID and secret, or a repository-scoped token.', 'host_pattern' => '/\.azurecr\.(io|cn|us)$/'],
        'aws' => ['label' => 'AWS ECR', 'registry' => '', 'username' => 'AWS', 'placeholder' => '123456789012.dkr.ecr.eu-west-1.amazonaws.com', 'hint' => 'Paste the output of aws ecr get-login-password. This token expires after 12 hours.', 'host_pattern' => '/^[0-9]{12}\.dkr\.ecr(-fips)?\.[a-z0-9-]+\.amazonaws\.com(\.cn)?$/'],
        'custom' => ['label' => 'Other', 'registry' => '', 'username' => '', 'placeholder' => 'registry.example.com', 'hint' => ''],
    ];

    public static function providerFor(string $registry): string
    {
        foreach (self::PROVIDERS as $provider => $preset) {
            if ($preset['registry'] === $registry || (isset($preset['host_pattern']) && preg_match($preset['host_pattern'], $registry))) {
                return $provider;
            }
        }

        return 'custom';
    }

    /**
     * @return array{label: string, registry: string, username: string, placeholder: string, hint: string, host_pattern?: string}
     */
    public static function preset(string $provider): array
    {
        return self::PROVIDERS[$provider] ?? self::PROVIDERS['custom'];
    }

    /**
     * The registry that the login uses: the edited one, the fixed host of the provider, or the typed host.
     */
    public static function resolveRegistry(string $provider, ?string $editRegistry, string $registry): string
    {
        $preset = self::preset($provider);

        return $editRegistry
            ?? ($preset['registry'] !== '' ? $preset['registry'] : DockerRegistryLogins::normalizeRegistry($registry));
    }

    /**
     * @return array<string, array<int, string>>
     */
    public static function rules(string $provider, ?string $editRegistry): array
    {
        $preset = self::preset($provider);
        $hostRules = $editRegistry === null && isset($preset['host_pattern']) ? ['regex:'.$preset['host_pattern']] : [];

        return [
            'registry' => ['required', 'string', 'max:255', 'regex:'.DockerRegistryLogins::REGISTRY_PATTERN, ...$hostRules],
            'username' => ['required', 'string', 'max:255', 'regex:/^[^\\s]+$/'],
            'password' => ['required', 'string', 'max:20000'],
        ];
    }

    /**
     * @return array<string, string>
     */
    public static function messages(string $provider, ?string $editRegistry): array
    {
        $preset = self::preset($provider);
        $hasHostRule = $editRegistry === null && isset($preset['host_pattern']);

        return [
            'registry.regex' => $hasHostRule
                ? "Enter a valid {$preset['label']} host, for example {$preset['placeholder']}. Choose Other for a different registry."
                : 'Enter a registry host, for example ghcr.io or registry.example.com:5000.',
            'username.regex' => 'The username must not contain spaces.',
        ];
    }

    /**
     * Logs in on each server and writes an audit entry per server.
     *
     * @param  Collection<int, Server>  $servers
     * @return array{succeeded: list<Server>, failures: array<string, string>}
     */
    public function handle(Collection $servers, string $registry, string $username, string $password, bool $isEdit): array
    {
        $auditAction = $isEdit ? 'login_updated' : 'login';
        $succeeded = [];
        $failures = [];
        foreach ($servers as $server) {
            try {
                DockerRegistryLogins::login($server, $registry, $username, $password);
                DockerRegistryLogins::audit($server, $auditAction, $registry);
                $succeeded[] = $server;
            } catch (Throwable $exception) {
                DockerRegistryLogins::audit($server, $auditAction, $registry, succeeded: false);
                $failures[$server->name] = $exception->getMessage();
            }
        }

        return ['succeeded' => $succeeded, 'failures' => $failures];
    }

    /**
     * The toast of a login: [type, title, description (HTML or null)].
     *
     * @param  array<string, string>  $failures
     * @return array{0: string, 1: string, 2: ?string}
     */
    public static function toast(int $serverCount, array $failures, string $registry, bool $isEdit): array
    {
        if ($failures !== []) {
            $details = collect($failures)->map(fn (string $error, string $name) => $serverCount > 1 ? e($name).': '.e($error) : e($error))->implode('<br>');

            return ['error', count($failures) === $serverCount ? 'Login failed.' : 'Login failed on some servers.', $details];
        }

        return ['success', $isEdit ? "Updated the login for {$registry}." : "Logged in to {$registry}.", null];
    }
}

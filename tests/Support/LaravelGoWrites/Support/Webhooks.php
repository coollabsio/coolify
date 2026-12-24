<?php

namespace Tests\Support\LaravelGoWrites\Support;

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\EnvironmentConfigLink;
use App\Models\PrivateKey;
use App\Models\Server;
use Illuminate\Cache\RateLimiter;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Facade;

/**
 * Signed deliveries of git providers, and applications that they can deploy.
 */
final class Webhooks
{
    public const SECRET = 'a-manual-webhook-secret-of-more-than-32-characters';

    public const COMMIT = '0123456789abcdef0123456789abcdef01234567';

    public const BEFORE = 'fedcba9876543210fedcba9876543210fedcba98';

    public const ZEROS = '0000000000000000000000000000000000000000';

    /**
     * An application of the repository acme/shop with manual secrets for each provider.
     *
     * @param  array<string, mixed>  $attributes
     * @param  array<string, mixed>  $settings
     */
    public static function application(object $f, string $uuid, array $attributes = [], array $settings = []): Application
    {
        $app = Application::factory()->create($attributes + $f->location + [
            'uuid' => $uuid, 'name' => $uuid, 'git_repository' => 'acme/shop', 'git_branch' => 'main', 'git_commit_sha' => 'HEAD', 'fqdn' => "https://$uuid.example.com:3000",
            ...array_fill_keys(array_map(fn (string $provider): string => "manual_webhook_secret_$provider", ['github', 'gitlab', 'gitea', 'bitbucket']), self::SECRET),
        ]);
        $app->settings->update($settings + ['is_auto_deploy_enabled' => true, 'is_preview_deployments_enabled' => true]);

        return $app;
    }

    /**
     * Give the server of the team an SSH key, so that commands reach the stub of ssh.
     */
    public static function connect(object $f, string $user = 'root'): PrivateKey
    {
        openssl_pkey_export(openssl_pkey_new(['private_key_bits' => 2048]), $pem);
        $key = PrivateKey::create(['name' => 'hooks', 'team_id' => $f->team->id, 'private_key' => $pem]);
        $f->server->forceFill(['private_key_id' => $key->id, 'user' => $user])->save();

        return $key;
    }

    /**
     * Applications for each answer of a push: deployed, on a server that is down, without automatic deployments, and
     * with watch paths.
     */
    public static function applications(object $f, array $attributes = []): void
    {
        self::application($f, 'hook-deploy', $attributes);
        self::application($f, 'hook-manual', $attributes, ['is_auto_deploy_enabled' => false, 'is_preview_deployments_enabled' => false]);
        self::application($f, 'hook-watch', $attributes + ['watch_paths' => "api/**\n!api/docs/**"]);
        self::application($f, 'hook-other-branch', $attributes + ['git_branch' => 'develop']);
        $down = Server::factory()->create(['uuid' => 'hook-down', 'team_id' => $f->team->id, 'name' => 'down', 'ip' => '10.0.3.1']);
        $down->settings->update(['is_reachable' => false, 'is_usable' => false]);
        self::application($f, 'hook-down-app', ['destination_id' => $down->standaloneDockers()->firstOrFail()->id] + $attributes);
    }

    /**
     * Each run starts without failure counters, audit windows and deployments of the run before.
     */
    public static function reset(): void
    {
        Cache::flush();
        // The rate limiter was made before the harness selected the Redis cache.
        app()->forgetInstance(RateLimiter::class);
        Facade::clearResolvedInstance(RateLimiter::class);
        ApplicationDeploymentQueue::query()->delete();
    }

    public static function sign(string $body, string $secret = self::SECRET): string
    {
        return hash_hmac('sha256', $body, $secret);
    }

    /**
     * @param  array<string, mixed>  $attributes
     */
    public static function configLink(object $f, array $attributes = []): EnvironmentConfigLink
    {
        return EnvironmentConfigLink::forceCreate($attributes + [
            'uuid' => 'hook-link', 'environment_id' => $f->environment->id, 'mode' => 'git', 'repository' => 'acme/shop', 'branch' => 'main',
            'webhook_secret' => self::SECRET, 'auto_apply' => true,
        ]);
    }

    /**
     * The commits of a push in the form of GitHub, GitLab and Gitea.
     *
     * @param  list<string>  $files
     * @return list<array<string, mixed>>
     */
    public static function commits(string $message = 'Change', array $files = ['api/main.go']): array
    {
        return [['id' => self::COMMIT, 'message' => $message, 'added' => $files, 'removed' => [], 'modified' => []]];
    }
}

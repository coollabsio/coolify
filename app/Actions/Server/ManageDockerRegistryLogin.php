<?php

namespace App\Actions\Server;

use App\Models\Server;
use App\Services\DockerRegistryLogins;
use Throwable;

/**
 * Reads, tests, and deletes the registry logins of a server. Livewire\Server\DockerRegistries\ServerRegistries and
 * its Svelte version (Web\Server\DockerRegistriesController) use these methods. The caller authorizes `update` on the
 * server first.
 */
class ManageDockerRegistryLogin
{
    /**
     * The rows of the registries card, and the error when the logins cannot be read.
     *
     * @return array{registries: array<int, array{registry: string, logged_in: bool, source: ?string, username: ?string, used_by: array<int, array{type: string, name: string, link: ?string}>}>, error: ?string}
     */
    public static function load(Server $server): array
    {
        $error = null;
        $loggedIn = [];
        if (! $server->isFunctional()) {
            $error = 'The server is not reachable. Validate the server to read its registry logins.';
        } else {
            try {
                $loggedIn = DockerRegistryLogins::forServer($server);
            } catch (Throwable) {
                $error = 'Could not read the Docker configuration on this server.';
            }
        }

        return ['registries' => DockerRegistryLogins::rows($server, $loggedIn), 'error' => $error];
    }

    /**
     * Runs docker login with the saved credentials of a registry that the server is logged in to.
     *
     * @param  array<int, string>  $loggedInRegistries
     * @return array{ok: bool, message: string}|null null when the registry is not a saved login
     */
    public static function test(Server $server, string $registry, array $loggedInRegistries): ?array
    {
        $registry = DockerRegistryLogins::normalizeRegistry($registry);
        if (! in_array($registry, $loggedInRegistries, true) || ! preg_match(DockerRegistryLogins::REGISTRY_PATTERN, $registry)) {
            return null;
        }

        try {
            DockerRegistryLogins::checkLogin($server, $registry);

            return ['ok' => true, 'message' => 'The login works.'];
        } catch (Throwable $exception) {
            return ['ok' => false, 'message' => $exception->getMessage()];
        }
    }

    /**
     * Runs docker logout and writes the audit entry.
     *
     * @return string|null the error description (HTML), or null on success
     */
    public static function logout(Server $server, string $registry): ?string
    {
        $registry = DockerRegistryLogins::normalizeRegistry($registry);
        if (! preg_match(DockerRegistryLogins::REGISTRY_PATTERN, $registry)) {
            return 'The registry name is not valid.';
        }

        try {
            DockerRegistryLogins::logout($server, $registry);
        } catch (Throwable $exception) {
            return e($exception->getMessage());
        }

        DockerRegistryLogins::audit($server, 'logout', $registry);

        return null;
    }
}

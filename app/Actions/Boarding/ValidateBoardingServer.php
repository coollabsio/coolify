<?php

namespace App\Actions\Boarding;

use App\Enums\ProxyTypes;
use App\Models\Server;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The server checks of the onboarding (Livewire\Boarding\Index::validateServer() and its helpers): the SSH
 * connection, the prerequisites (installed in the background, at most MAX_PREREQUISITE_INSTALL_ATTEMPTS times), the
 * Docker version, and Traefik as the proxy. The Livewire onboarding and its Svelte version
 * (Web\Boarding\OnboardingController) use this action. The caller authorizes `update` on the server first.
 */
class ValidateBoardingServer
{
    use AsAction;

    public const MAX_PREREQUISITE_INSTALL_ATTEMPTS = 3;

    /**
     * Throttled. Marks the server reachable or unreachable.
     *
     * @throws \Throwable when the server is not reachable or the validation limit is reached
     */
    public function connect(Server $server): void
    {
        try {
            Server::throttleValidation($server->team_id, $server->ip);
            ['uptime' => $reachable, 'error' => $error] = $server->validateConnection();
            if (! $reachable) {
                throw new \RuntimeException($error ?: 'The server is not reachable.');
            }

            $server->settings()->update([
                'is_reachable' => true,
            ]);
        } catch (\Throwable $e) {
            $server->settings()->update([
                'is_reachable' => false,
            ]);

            throw $e;
        }
    }

    /**
     * Checks the prerequisites. When some are missing, it starts their installation and returns the activity ID.
     *
     * @return int|null The activity of the installation, or null when all prerequisites are installed.
     *
     * @throws \Exception when the prerequisites are still missing after the last attempt
     */
    public function prerequisites(Server $server, int $attempts): ?int
    {
        $validationResult = $server->validatePrerequisites();
        if ($validationResult['success']) {
            return null;
        }

        if ($attempts >= self::MAX_PREREQUISITE_INSTALL_ATTEMPTS) {
            $missingCommands = implode(', ', $validationResult['missing']);
            throw new \Exception("Prerequisites ({$missingCommands}) could not be installed after ".self::MAX_PREREQUISITE_INSTALL_ATTEMPTS.' attempts. Please install them manually.');
        }

        return $server->installPrerequisites()->id;
    }

    /**
     * Checks the Docker Engine version, marks the server usable, and sets Traefik as its proxy.
     *
     * @throws DockerNotFound when Docker is missing or too old
     * @throws \Throwable when the check fails (the server is then not usable)
     */
    public function docker(Server $server): void
    {
        try {
            $dockerVersion = instant_remote_process(["docker version|head -2|grep -i version| awk '{print $2}'"], $server, true);
            $dockerVersion = checkMinimumDockerEngineVersion($dockerVersion);
            if (is_null($dockerVersion)) {
                throw new DockerNotFound('Docker not found or old version is installed.');
            }
            $server->settings()->update([
                'is_usable' => true,
            ]);
            $this->selectProxy($server, ProxyTypes::TRAEFIK->value);
        } catch (\Throwable $e) {
            $server->settings()->update([
                'is_usable' => false,
            ]);

            throw $e;
        }
    }

    public function selectProxy(Server $server, string $proxyType): void
    {
        $server->proxy->type = $proxyType;
        $server->proxy->status = 'exited';
        $server->proxy->last_saved_settings = null;
        $server->proxy->last_applied_settings = null;
        $server->save();
    }
}

<?php

namespace App\Actions\Server;

use App\Actions\Proxy\CheckProxy;
use App\Actions\Proxy\StartProxy;
use App\Events\ServerValidated;
use App\Jobs\CheckAndStartSentinelJob;
use App\Models\Server;
use Illuminate\Support\Facades\Log;
use Lorisleiva\Actions\Concerns\AsAction;
use Spatie\Activitylog\Models\Activity;

/**
 * The steps of "Validate and configure" of a server: connection, OS, prerequisites, Docker Engine and Compose,
 * Docker version. The Livewire dialog (Livewire\Server\ValidateAndInstall) and its Svelte version
 * (Web\Server\ServerValidationController) run one step per request. The caller authorizes `update` on the server.
 * A step that fails writes its error to the validation logs of the server.
 */
class RunServerValidationStep
{
    use AsAction;

    public const MAX_TRIES = 3;

    public const STEPS = ['connection', 'os', 'prerequisites', 'docker', 'version'];

    /**
     * Livewire validateConnection(): the state of the linked cloud provider server, then an SSH login.
     *
     * @return array{uptime: mixed, error: string|null}
     */
    public function connection(Server $server): array
    {
        Server::throttleValidation($server->team_id, $server->ip);
        if ($server->hetzner_server_id) {
            try {
                $status = $server->refreshHetznerState();
            } catch (\Throwable $e) {
                // The provider API can be down or the token revoked; the SSH checks below still decide.
                Log::warning('Could not refresh the Hetzner server status before validation', ['server_id' => $server->id, 'error' => $e->getMessage()]);
                $status = null;
            }
            $server->refresh();

            if (in_array($status, ['initializing', 'starting', 'stopping', 'off', 'deleting', 'rebuilding', 'migrating'], true)) {
                return $this->failed($server, ['uptime' => null], $status === 'off'
                    ? 'Hetzner server is off. Power it on before validating.'
                    : "Hetzner server is {$status}. Wait until it is running, then validate.");
            }
        }

        if ($server->vultr_instance_id) {
            $status = $server->refreshVultrState();
            $server->refresh();

            if (in_array($status, ['stopped', 'suspended', 'deleted'], true)) {
                return $this->failed($server, ['uptime' => null], $status === 'deleted'
                    ? 'Vultr instance is deleted or no longer accessible. Relink this server before validating.'
                    : 'Vultr instance is '.e($status ?? 'not running').'. Power it on before validating.');
            }
        }

        if ($server->digitalocean_droplet_id) {
            $status = $server->refreshDigitalOceanState();
            $server->refresh();

            if (in_array($status, ['off', 'archive', 'deleted'], true)) {
                return $this->failed($server, ['uptime' => null], $status === 'deleted'
                    ? 'DigitalOcean droplet is deleted or no longer accessible. Relink this server before validating.'
                    : 'DigitalOcean droplet is '.e($status ?? 'not running').'. Power it on before validating.');
            }
        }

        if ($server->hostinger_virtual_machine_id) {
            $status = $server->refreshHostingerState();
            $server->refresh();

            if (in_array($status, ['stopping', 'stopped', 'suspending', 'suspended', 'destroying', 'destroyed', 'error'], true)) {
                return $this->failed($server, ['uptime' => null], 'Hostinger VPS is '.e($status ?? 'not running').'. Power it on before validating.');
            }
        }

        ['uptime' => $uptime, 'error' => $error] = $server->validateConnection();
        if (! $uptime) {
            $sanitizedError = htmlspecialchars($error ?? '', ENT_QUOTES, 'UTF-8');

            return $this->failed($server, ['uptime' => $uptime], 'Server is not reachable. Please validate your configuration and connection.<br>Check this <a target="_blank" class="text-black underline dark:text-white" href="https://coolify.io/docs/knowledge-base/server/openssh">documentation</a> for further help. <br><br><div class="text-error">Error: '.$sanitizedError.'</div>');
        }

        return ['uptime' => $uptime, 'error' => null];
    }

    /**
     * @return array{supported_os_type: mixed, error: string|null}
     */
    public function os(Server $server): array
    {
        $supported = $server->validateOS();
        if (! $supported) {
            return $this->failed($server, ['supported_os_type' => $supported], Server::UNSUPPORTED_OS_MESSAGE);
        }

        return ['supported_os_type' => $supported, 'error' => null];
    }

    /**
     * Installs the missing prerequisites (up to MAX_TRIES times) when `$install` is set. `activity` is the
     * installation; the next try starts when it finished.
     *
     * @return array{prerequisites_installed: bool, error: string|null, activity: Activity|null, tries: int}
     */
    public function prerequisites(Server $server, bool $install, int $tries): array
    {
        $result = $server->validatePrerequisites();
        $state = ['prerequisites_installed' => (bool) $result['success'], 'activity' => null, 'tries' => $tries];
        if ($result['success']) {
            return [...$state, 'error' => null];
        }
        $missingCommands = implode(', ', $result['missing']);
        if (! $install) {
            return $this->failed($server, $state, "Prerequisites ({$missingCommands}) are not installed. Please install them before continuing.");
        }
        if ($tries >= self::MAX_TRIES) {
            return $this->failed($server, $state, "Prerequisites ({$missingCommands}) could not be installed. Please install them manually before continuing.");
        }

        return [...$state, 'error' => null, 'activity' => $server->installPrerequisites(), 'tries' => $tries + 1];
    }

    /**
     * @return array{docker_installed: mixed, docker_compose_installed: mixed, error: string|null, activity: Activity|null, tries: int}
     */
    public function docker(Server $server, bool $install, int $tries): array
    {
        $state = [
            'docker_installed' => $server->validateDockerEngine(),
            'docker_compose_installed' => $server->validateDockerCompose(),
            'activity' => null,
            'tries' => $tries,
        ];
        if ($state['docker_installed'] && $state['docker_compose_installed']) {
            return [...$state, 'error' => null];
        }
        if (! $install) {
            return $this->failed($server, $state, 'Docker Engine is not installed. Please install Docker manually before continuing: <a target="_blank" class="underline" href="https://docs.docker.com/engine/install/#server">documentation</a>.');
        }
        if ($tries >= self::MAX_TRIES) {
            return $this->failed($server, $state, 'Docker Engine could not be installed. Please install Docker manually before continuing: <a target="_blank" class="underline" href="https://docs.docker.com/engine/install/#server">documentation</a>.');
        }

        return [...$state, 'error' => null, 'activity' => $server->installDocker(), 'tries' => $tries + 1];
    }

    /**
     * The last step. On success it ends the validation, fetches the server details, and announces ServerValidated.
     * `message` is the success toast; `startProxy` asks the caller to call startProxy() after showing it.
     *
     * @return array{docker_version: mixed, error: string|null, message: string|null, startProxy: bool}
     */
    public function version(Server $server): array
    {
        if ($server->isSwarm()) {
            return [
                'docker_version' => null,
                'error' => null,
                'message' => $server->validateDockerSwarm() ? 'Docker Swarm is initiated.' : null,
                'startProxy' => false,
            ];
        }

        $version = $server->validateDockerEngineVersion();
        if (! $version) {
            return $this->failed($server, ['docker_version' => $version, 'message' => null, 'startProxy' => false], $server->dockerEngineVersionError());
        }

        // Mark validation as complete
        $server->update(['is_validating' => false]);
        // Auto-fetch server details now that validation passed
        $server->gatherServerMetadata();
        ServerValidated::dispatch($server->team_id, $server->uuid);
        if ($server->isSentinelEnabled()) {
            CheckAndStartSentinelJob::dispatch($server);
        }
        if (! $server->isProxyShouldRun()) {
            return ['docker_version' => $version, 'error' => null, 'message' => 'Server validated.', 'startProxy' => false];
        }

        return ['docker_version' => $version, 'error' => null, 'message' => 'Server validated, proxy is starting in a moment.', 'startProxy' => true];
    }

    /**
     * Starts the proxy after a validation (after the success toast of version()).
     */
    public function startProxy(Server $server): void
    {
        $proxyShouldRun = CheckProxy::run($server, true);
        if (! $proxyShouldRun) {
            return;
        }
        // Ensure networks exist BEFORE dispatching async proxy startup
        // This prevents race condition where proxy tries to start before networks are created
        instant_remote_process(ensureProxyNetworksExist($server)->toArray(), $server, false);
        StartProxy::dispatch($server);
    }

    /**
     * @template T of array
     *
     * @param  T  $state
     * @return T&array{error: string}
     */
    private function failed(Server $server, array $state, string $error): array
    {
        $server->update(['validation_logs' => $error]);

        return [...$state, 'error' => $error];
    }
}

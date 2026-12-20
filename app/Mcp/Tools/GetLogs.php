<?php

namespace App\Mcp\Tools;

use App\Mcp\Concerns\BuildsResponse;
use App\Mcp\Concerns\ChecksTokenAbilities;
use App\Mcp\Concerns\ResolvesResource;
use App\Mcp\Concerns\ResolvesTeam;
use App\Models\Application;
use App\Models\EnvironmentVariable;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use Illuminate\Contracts\JsonSchema\JsonSchema;
use Illuminate\Support\Collection;
use Laravel\Mcp\Request;
use Laravel\Mcp\Response;
use Laravel\Mcp\Server\Tool;
use Laravel\Mcp\Server\Tools\Annotations\IsReadOnly;

#[IsReadOnly]
class GetLogs extends Tool
{
    /** The RFC 3339 timestamp that `docker logs --timestamps` puts before each line. */
    private const DOCKER_TIMESTAMP_PREFIX = '/^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?Z) /';

    protected string $name = 'get_logs';

    protected string $description = 'Fetch recent container logs for an application, database, service, or service child. Requires read:sensitive ability. Output is best-effort redacted (not a guarantee). Multi-container services require resource=service_application|service_database. Docker Compose applications with more than one service require service_name (the compose service name); without it the tool returns reason=multiple_containers with the choices. Reads any existing container (running, restarting, or exited) on a reachable server. Returns the newest lines of the range set by since/until (default: the whole log). truncated=true means older lines in the range were left out: call again with until=first_timestamp to read them (until is inclusive, so that line repeats). On failure returns structured reason + next_tools (DB-only follow-ups). Default 100 lines, max 500.';

    use BuildsResponse;
    use ChecksTokenAbilities;
    use ResolvesResource;
    use ResolvesTeam;

    public function shouldRegister(): bool
    {
        return $this->currentTokenCan('read:sensitive');
    }

    public function handle(Request $request): Response
    {
        if ($error = $this->ensureAbility($request, 'read:sensitive', $this->name)) {
            return $error;
        }

        $teamId = $this->resolveTeamId($request);
        if (is_null($teamId)) {
            return $this->mcpError($request, 'Invalid token.');
        }

        $resourceType = $request->get('resource');
        $uuid = $request->get('uuid');
        $parentUuid = $request->get('parent_uuid');
        $serviceName = $request->get('service_name');

        if (! is_string($resourceType) || ! $this->isValidResourceType($resourceType, $this->logResourceTypes)) {
            return $this->mcpError($request, 'resource must be one of: application, database, service, service_application, service_database.');
        }
        if (! is_string($uuid) || $uuid === '') {
            return $this->mcpError($request, 'uuid argument is required.');
        }
        if (! is_null($serviceName) && (! is_string($serviceName) || $serviceName === '')) {
            return $this->mcpError($request, 'service_name must be a non-empty string.');
        }
        if (is_string($serviceName) && $resourceType !== 'application') {
            return $this->mcpError($request, 'service_name is only supported for resource=application.');
        }

        $resource = $this->resolveTeamLogResource(
            $teamId,
            $resourceType,
            $uuid,
            is_string($parentUuid) ? $parentUuid : null,
        );

        if (! $resource) {
            return $this->mcpError($request, ucfirst(str_replace('_', ' ', $resourceType))." [{$uuid}] not found.", ['resource_uuid' => $uuid]);
        }

        $lines = $this->normalizeMcpLogLines($request->get('lines'));
        $showTimestamps = parseLogTimestampFlag($request->get('show_timestamps'));
        try {
            $since = parseLogTimeBound($request->get('since'), 'since');
            $until = parseLogTimeBound($request->get('until'), 'until');
        } catch (\InvalidArgumentException $e) {
            return $this->mcpError($request, $e->getMessage(), ['resource_uuid' => $uuid]);
        }

        $failure = $this->preflightFailure($resource, $resourceType, $uuid);
        if ($failure !== null) {
            return $this->mcpSuccess($request, $this->respond($failure), ['resource_uuid' => $uuid, 'outcome' => 'unavailable']);
        }

        $secrets = $this->logRedactionSecrets($resource);

        try {
            // One extra line tells whether older lines in the range were left out.
            $output = $this->fetchLogs($resource, $resourceType, $lines + 1, $since, $until, $serviceName);
        } catch (MultipleContainersException $e) {
            $payload = $this->failurePayload(
                reason: $e->reason,
                message: $this->redactLogText($e->getMessage(), $secrets),
                resourceType: $resourceType,
                uuid: $uuid,
                status: $resource->status ?? null,
                server: $this->resolveServerMeta($resource, $resourceType),
            );
            $payload['choices'] = $e->choices;

            return $this->mcpSuccess($request, $this->respond($payload), ['resource_uuid' => $uuid, 'outcome' => $e->reason]);
        } catch (NoContainerException $e) {
            return $this->mcpSuccess($request, $this->respond(
                $this->failurePayload(
                    reason: 'no_container',
                    message: $e->getMessage(),
                    resourceType: $resourceType,
                    uuid: $uuid,
                    status: $resource->status ?? null,
                    server: $this->resolveServerMeta($resource, $resourceType),
                )
            ), ['resource_uuid' => $uuid, 'outcome' => 'unavailable']);
        } catch (\Throwable $e) {
            return $this->mcpSuccess($request, $this->respond(
                $this->failurePayload(
                    reason: 'log_fetch_failed',
                    message: $this->redactLogText($e->getMessage(), $secrets),
                    resourceType: $resourceType,
                    uuid: $uuid,
                    status: $resource->status ?? null,
                    server: $this->resolveServerMeta($resource, $resourceType),
                )
            ), ['resource_uuid' => $uuid, 'outcome' => 'error']);
        }

        $logLines = $output === '' ? [] : explode("\n", rtrim($output, "\n"));
        $truncated = count($logLines) > $lines;
        if ($truncated) {
            array_shift($logLines);
        }
        $timestamps = array_values(array_filter(array_map($this->dockerTimestamp(...), $logLines)));
        if (! $showTimestamps) {
            $logLines = array_map(fn (string $line) => preg_replace(self::DOCKER_TIMESTAMP_PREFIX, '', $line), $logLines);
        }

        return $this->mcpSuccess($request, $this->respond([
            'ok' => true,
            'resource' => $resourceType,
            'uuid' => $uuid,
            ...(is_string($serviceName) ? ['service_name' => $serviceName] : []),
            'lines' => $lines,
            'since' => $since,
            'until' => $until,
            'returned_lines' => count($logLines),
            'truncated' => $truncated,
            'first_timestamp' => $timestamps[0] ?? null,
            'last_timestamp' => $timestamps[count($timestamps) - 1] ?? null,
            'logs' => $this->redactLogText(implode("\n", $logLines), $secrets),
            'redacted' => true,
        ]), ['resource_uuid' => $uuid]);
    }

    private function dockerTimestamp(string $line): ?string
    {
        return preg_match(self::DOCKER_TIMESTAMP_PREFIX, $line, $matches) === 1 ? $matches[1] : null;
    }

    /**
     * Environment values and database credentials of the resource that owns the log output.
     *
     * @return array{known: array<int, string>, locked: array<int, string>}
     */
    private function logRedactionSecrets(mixed $resource): array
    {
        if ($resource instanceof ServiceApplication || $resource instanceof ServiceDatabase) {
            $resource = $resource->service;
        }

        return EnvironmentVariable::logRedactionSecretsFor($resource);
    }

    /**
     * @return array<string, mixed>|null
     */
    private function preflightFailure(mixed $resource, string $resourceType, string $uuid): ?array
    {
        $status = $resource->status ?? null;
        $serverMeta = $this->resolveServerMeta($resource, $resourceType);

        if ($serverMeta === null) {
            return $this->failurePayload(
                reason: 'no_server',
                message: 'Resource has no server destination; cannot fetch logs.',
                resourceType: $resourceType,
                uuid: $uuid,
                status: $status,
                server: null,
            );
        }

        if ($serverMeta['is_reachable'] === false) {
            return $this->failurePayload(
                reason: 'server_unreachable',
                message: 'Destination server is not reachable from Coolify; cannot fetch live logs.',
                resourceType: $resourceType,
                uuid: $uuid,
                status: $status,
                server: $serverMeta,
            );
        }

        return null;
    }

    /**
     * @param  array{uuid: ?string, name: ?string, is_reachable: ?bool}|null  $server
     * @return array<string, mixed>
     */
    private function failurePayload(
        string $reason,
        string $message,
        string $resourceType,
        string $uuid,
        mixed $status,
        ?array $server,
    ): array {
        $next = [
            ['tool' => 'list_unhealthy_resources', 'args' => new \stdClass, 'hint' => 'See all unhealthy resources'],
            ['tool' => 'list_deployments', 'args' => $resourceType === 'application' ? ['application_uuid' => $uuid] : new \stdClass, 'hint' => 'Check deploy history'],
        ];

        if ($resourceType === 'application') {
            $next[] = ['tool' => 'get_application', 'args' => ['uuid' => $uuid], 'hint' => 'Refresh application status'];
            $next[] = ['tool' => 'get_deployment', 'args' => ['uuid' => '{deployment_uuid}', 'include_log_summary' => true], 'hint' => 'If a failed deploy exists, use its UUID'];
            $next[] = ['tool' => 'control', 'args' => ['resource' => 'application', 'action' => 'start', 'uuid' => $uuid], 'hint' => 'Start/deploy if token has deploy ability'];
        } elseif ($resourceType === 'database') {
            $next[] = ['tool' => 'get_database', 'args' => ['uuid' => $uuid], 'hint' => 'Refresh database status'];
            $next[] = ['tool' => 'control', 'args' => ['resource' => 'database', 'action' => 'start', 'uuid' => $uuid], 'hint' => 'Start if token has deploy ability'];
        } elseif ($resourceType === 'service') {
            $next[] = ['tool' => 'get_service', 'args' => ['uuid' => $uuid], 'hint' => 'Refresh service status'];
            $next[] = ['tool' => 'control', 'args' => ['resource' => 'service', 'action' => 'start', 'uuid' => $uuid], 'hint' => 'Start if token has deploy ability'];
        }

        $next = $this->onlyVisibleTools($next);

        return [
            'ok' => false,
            'reason' => $reason,
            'message' => $message,
            'resource' => $resourceType,
            'uuid' => $uuid,
            'status' => $status,
            'server' => $server,
            'next_tools' => $next,
        ];
    }

    /**
     * @return array{uuid: ?string, name: ?string, is_reachable: ?bool}|null
     */
    private function resolveServerMeta(mixed $resource, string $resourceType): ?array
    {
        $server = null;
        if ($resource instanceof Application || $resourceType === 'database') {
            $server = $resource->destination?->server;
        } elseif ($resource instanceof Service) {
            $server = $resource->server;
        } elseif ($resource instanceof ServiceApplication || $resource instanceof ServiceDatabase) {
            $server = $resource->service?->server;
        }

        if (! $server) {
            return null;
        }

        return [
            'uuid' => $server->uuid,
            'name' => $server->name,
            'is_reachable' => $server->settings?->is_reachable,
        ];
    }

    /**
     * Reads the logs with timestamps, so the response can give the time of the first and last line.
     */
    private function fetchLogs(mixed $resource, string $resourceType, int $lines, ?string $since, ?string $until, ?string $serviceName = null): string
    {
        if ($resource instanceof Application) {
            $server = $resource->destination?->server;
            if (! $server) {
                throw new \RuntimeException('Application has no server destination.');
            }
            $containers = getCurrentApplicationContainerStatus($server, $resource);
            if ($containers->count() === 0) {
                throw new NoContainerException('Application has no container on the server.');
            }
            $container = $this->pickApplicationContainer($resource, $containers, $serviceName);

            return (string) getContainerLogs($server, $container['ID'], $lines, true, $since, $until);
        }

        if ($resourceType === 'database') {
            $server = $resource->destination?->server;
            if (! $server) {
                throw new \RuntimeException('Database has no server destination.');
            }
            $this->ensureContainerExists($server, $resource->uuid);

            return (string) getContainerLogs($server, $resource->uuid, $lines, true, $since, $until);
        }

        if ($resource instanceof Service) {
            $server = $resource->server;
            if (! $server) {
                throw new \RuntimeException('Service has no server.');
            }

            $apps = $resource->applications()->get(['id', 'uuid', 'name', 'service_id', 'status']);
            $dbs = $resource->databases()->get(['id', 'uuid', 'name', 'service_id', 'status']);
            $total = $apps->count() + $dbs->count();

            if ($total === 0) {
                throw new \RuntimeException('Service has no containers.');
            }

            // Multi-container services need an explicit child resource type.
            if ($total > 1) {
                $choices = $apps->map(fn ($app) => [
                    'resource' => 'service_application',
                    'uuid' => $app->uuid,
                    'name' => $app->name,
                ])->concat($dbs->map(fn ($db) => [
                    'resource' => 'service_database',
                    'uuid' => $db->uuid,
                    'name' => $db->name,
                ]))->values()->all();

                throw new MultipleContainersException(
                    'Service has multiple containers. Call get_logs with resource=service_application or service_database and the child uuid.',
                    $choices,
                );
            }

            $child = $apps->first() ?? $dbs->first();
            $containerName = $child->name.'-'.$resource->uuid;
            $this->ensureContainerExists($server, $containerName);

            return (string) getContainerLogs($server, $containerName, $lines, true, $since, $until);
        }

        if ($resource instanceof ServiceApplication || $resource instanceof ServiceDatabase) {
            $service = $resource->service;
            $server = $service?->server;
            if (! $server) {
                throw new \RuntimeException('Service child has no server.');
            }
            $containerName = $resource->name.'-'.$service->uuid;
            $this->ensureContainerExists($server, $containerName);

            return (string) getContainerLogs($server, $containerName, $lines, true, $since, $until);
        }

        throw new \RuntimeException('Unsupported resource type for logs.');
    }

    /**
     * Picks the container of a compose service by its `com.docker.compose.service` label.
     * A Docker Compose application with more than one service needs an explicit service_name.
     *
     * @param  Collection<int, array<string, mixed>>  $containers
     * @return array<string, mixed>
     */
    private function pickApplicationContainer(Application $application, Collection $containers, ?string $serviceName): array
    {
        $serviceOf = function ($container): ?string {
            $labels = data_get($container, 'Labels');

            return filled($labels) ? format_docker_labels_to_json($labels)->get('com.docker.compose.service') : null;
        };
        $choices = fn () => $containers->map($serviceOf)->filter()->unique()->sort()->values()
            ->map(fn (string $name) => ['resource' => 'application', 'uuid' => $application->uuid, 'service_name' => $name])
            ->all();

        if (is_string($serviceName)) {
            $container = $containers->first(fn ($container) => $serviceOf($container) === $serviceName);
            if (! $container) {
                throw new MultipleContainersException("No container found for service_name '{$serviceName}'.", $choices(), 'service_not_found');
            }

            return $container;
        }

        if ($application->build_pack === 'dockercompose' && count($choices()) > 1) {
            throw new MultipleContainersException(
                'Application has multiple compose services. Call get_logs with resource=application, the uuid, and service_name.',
                $choices(),
            );
        }

        return $containers->firstWhere('State', 'running') ?? $containers->first();
    }

    /**
     * `docker logs` reads a container in any state, so only a missing container stops the fetch.
     */
    private function ensureContainerExists(Server $server, string $containerName): void
    {
        if (! is_array(getContainerStatus($server, $containerName, all_data: true))) {
            throw new NoContainerException('No container exists on the server.');
        }
    }

    public function schema(JsonSchema $schema): array
    {
        return [
            'resource' => $schema->string()->description('application | database | service | service_application | service_database')->required(),
            'uuid' => $schema->string()->description('Resource UUID.')->required(),
            'parent_uuid' => $schema->string()->description('Optional parent service UUID for service_application / service_database.'),
            'service_name' => $schema->string()->description('Compose service name for a Docker Compose application (resource=application). Required when the application runs more than one service.'),
            'lines' => $schema->integer()->description('Number of log lines (default 100, max 500).'),
            'show_timestamps' => $schema->boolean()->description('Include timestamps in log output.'),
            'since' => $schema->string()->description('Only logs after this time: RFC 3339 timestamp (2026-12-17T19:15:00Z), Unix timestamp, or duration before now (2h, 1h30m).'),
            'until' => $schema->string()->description('Only logs up to this time (inclusive), same formats as since. lines counts back from here. Use first_timestamp of a truncated answer to read older lines.'),
        ];
    }
}

/**
 * The resource has more than one container, or the requested one does not exist; the caller must pick one of the choices.
 */
class MultipleContainersException extends \RuntimeException
{
    /**
     * @param  list<array<string, mixed>>  $choices
     */
    public function __construct(
        string $message,
        public readonly array $choices,
        public readonly string $reason = 'multiple_containers',
    ) {
        parent::__construct($message);
    }
}

/**
 * The resource has no container on its server, so there are no logs to read.
 */
class NoContainerException extends \RuntimeException {}

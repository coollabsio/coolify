<?php

use App\Actions\Proxy\SaveProxyConfiguration;
use App\Actions\Server\StartSentinel;
use App\Enums\ProxyTypes;
use App\Models\Application;
use App\Models\Server;
use App\Support\ValidationPatterns;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Log;
use Symfony\Component\Yaml\Tag\TaggedValue;
use Symfony\Component\Yaml\Yaml;

function traefikAccessLogCommands(bool $enabled): array
{
    if (! $enabled) {
        return [];
    }

    return [
        '--accesslog=true',
        '--accesslog.filepath=/traefik/access.log',
        '--accesslog.format=json',
        '--accesslog.fields.headers.names.Cf-Connecting-Ip=keep',
        '--accesslog.fields.headers.names.Cf-Ipcountry=keep',
        '--accesslog.fields.headers.names.Cf-Cache-Status=keep',
        '--accesslog.fields.headers.names.Cf-Verified-Bot=keep',
        '--accesslog.fields.headers.names.Cf-Ray=keep',
        // Kept so Sentinel can resolve the real client IP behind a non-Cloudflare
        // reverse proxy (leftmost X-Forwarded-For entry) and report User-Agents/referrers.
        '--accesslog.fields.headers.names.X-Forwarded-For=keep',
        '--accesslog.fields.headers.names.User-Agent=keep',
        '--accesslog.fields.headers.names.Referer=keep',
    ];
}

function applyTrafficAnalyticsToProxyConfiguration(Server $server, string $configuration): string
{
    $config = parseProxyComposeYaml($configuration);

    if (! is_array($config)) {
        throw new RuntimeException('Proxy configuration must be a YAML mapping.');
    }

    $config = applyTrafficAnalyticsToProxyConfigArray($server, $config);

    return Yaml::dump($config, 12, 2, Yaml::DUMP_OBJECT_AS_MAP | Yaml::DUMP_EMPTY_ARRAY_AS_SEQUENCE);
}

function withP384Certificates(Server $server, string $configuration): string
{
    [$path, $prefix, $value] = $server->proxyType() === ProxyTypes::CADDY->value
        ? ['services.caddy.labels', 'caddy.key_type=', 'caddy.key_type=p384']
        : ['services.traefik.command', '--certificatesresolvers.letsencrypt.acme.keytype=', '--certificatesresolvers.letsencrypt.acme.keytype=EC384'];
    if (str_contains($configuration, $value)) {
        return $configuration;
    }
    $config = parseProxyComposeYaml($configuration);
    data_set($config, $path, updateTaggedProxyComposeList(
        data_get($config, $path, []),
        fn (array $items): array => array_is_list($items)
            ? [...array_values(array_filter($items, fn (mixed $item): bool => ! str_starts_with((string) $item, $prefix))), $value]
            : throw new RuntimeException('The proxy configuration must be a YAML list.'),
        'The proxy configuration must be a YAML list.',
    ));

    return Yaml::dump($config, 12, 2, Yaml::DUMP_OBJECT_AS_MAP | Yaml::DUMP_EMPTY_ARRAY_AS_SEQUENCE);
}

function addP384CertificateKeyType(Server $server, string $configuration): string
{
    $isTraefikWithLetsEncrypt = $server->proxyType() === ProxyTypes::TRAEFIK->value && str_contains($configuration, '--certificatesresolvers.letsencrypt.');
    if (! ($isTraefikWithLetsEncrypt || $server->proxyType() === ProxyTypes::CADDY->value)
        || str_contains($configuration, 'acme.keytype=') || str_contains($configuration, 'caddy.key_type')) {
        return $configuration;
    }

    try {
        return withP384Certificates($server, $configuration);
    } catch (Throwable) {
        return $configuration;
    }
}

/**
 * Parses a proxy Compose file so that it can be written back with Yaml::DUMP_OBJECT_AS_MAP and
 * Yaml::DUMP_EMPTY_ARRAY_AS_SEQUENCE without changes: Docker Compose merge tags such as `!reset`
 * and `!override` stay TaggedValue objects, and an empty map stays a stdClass so that `{}` and `[]`
 * keep their type (Compose rejects `!override {}` for a list such as `volumes`).
 */
function parseProxyComposeYaml(string $configuration): mixed
{
    return proxyComposeMapsToArrays(Yaml::parse($configuration, Yaml::PARSE_CUSTOM_TAGS | Yaml::PARSE_OBJECT_FOR_MAP));
}

function proxyComposeMapsToArrays(mixed $value): mixed
{
    if ($value instanceof TaggedValue) {
        return new TaggedValue($value->getTag(), proxyComposeMapsToArrays($value->getValue()));
    }

    if ($value instanceof stdClass) {
        $value = get_object_vars($value);
        if ($value === []) {
            return new stdClass;
        }
    }

    return is_array($value) ? array_map(proxyComposeMapsToArrays(...), $value) : $value;
}

/**
 * The value of a proxy Compose file without Docker Compose merge tags, for reading only.
 */
function withoutProxyComposeTags(mixed $value): mixed
{
    if ($value instanceof TaggedValue) {
        return withoutProxyComposeTags($value->getValue());
    }

    return is_array($value) ? array_map(withoutProxyComposeTags(...), $value) : $value;
}

/**
 * Changes a Compose list that may have a merge tag. The tag is kept when the list is unchanged or
 * the tag is `!override`. Other tags such as `!reset` make Compose ignore the value, so a changed
 * list is written without its tag.
 */
function updateTaggedProxyComposeList(mixed $value, Closure $update, string $error): mixed
{
    $list = $value instanceof TaggedValue ? $value->getValue() : $value;
    if ($list instanceof stdClass && get_object_vars($list) === []) {
        $list = [];
    }

    if (! is_array($list)) {
        throw new RuntimeException($error);
    }

    $updated = $update($list);

    if (! $value instanceof TaggedValue) {
        return $updated;
    }

    if ($updated === $list) {
        return $value;
    }

    return $value->getTag() === 'override' ? new TaggedValue('override', $updated) : $updated;
}

/**
 * Server proxy attribute that remembers the user's own `--accesslog*` Traefik flags while
 * traffic analytics replaces them with the managed set, so disabling can restore them exactly.
 */
const TRAEFIK_USER_ACCESSLOG_COMMANDS_KEY = 'traffic_analytics_user_accesslog_commands';

function isTraefikAccessLogCommand(mixed $command): bool
{
    if (! is_string($command)) {
        return false;
    }

    $flag = strtolower(explode('=', $command, 2)[0]);

    return $flag === '--accesslog' || str_starts_with($flag, '--accesslog.');
}

/**
 * Rotates the Traefik access log with BusyBox tools from the Alpine base image only (no package
 * install, no network). Uses copytruncate semantics: Traefik keeps its file handle and Sentinel's
 * tailer handles the truncation. Keeps at most 5 gzip-compressed rotations (access.log.1.gz..5.gz).
 * The environment overrides exist for tests; the sidecar does not set them.
 */
function traefikAccessLogRotationScript(): string
{
    return <<<'SH'
log="${TRAEFIK_ACCESS_LOG:-/traefik/access.log}"
max_bytes="${TRAEFIK_ACCESS_LOG_MAX_BYTES:-20971520}"
interval="${TRAEFIK_ACCESS_LOG_ROTATE_INTERVAL:-60}"
keep=5
while true; do
  size=$(stat -c %s "$log" 2>/dev/null || echo 0)
  if [ "$size" -gt "$max_bytes" ]; then
    rm -f "$log.$keep.gz"
    i=$((keep - 1))
    while [ "$i" -ge 1 ]; do
      if [ -f "$log.$i.gz" ]; then mv -f "$log.$i.gz" "$log.$((i + 1)).gz"; fi
      i=$((i - 1))
    done
    if cp "$log" "$log.1"; then
      : > "$log"
      gzip -f "$log.1"
    fi
  fi
  sleep "$interval"
done
SH;
}

/**
 * Replace the user's own access log flags with the managed set while analytics is enabled, and
 * restore them exactly when it is disabled. Flags that were never added by Coolify are kept.
 *
 * @param  array<int, mixed>  $commands
 * @return array<int, mixed>
 */
function applyTraefikAccessLogCommands(Server $server, array $commands, bool $enabled): array
{
    $managedCommands = traefikAccessLogCommands(true);
    $storedUserCommands = $server->proxy->get(TRAEFIK_USER_ACCESSLOG_COMMANDS_KEY);
    $hasStoredUserCommands = is_array($storedUserCommands);
    $userCommands = $hasStoredUserCommands ? array_values($storedUserCommands) : [];

    // Managed flags are Coolify's when their user flags were remembered on enable, or (analytics
    // enabled before flags were remembered) when the complete managed set is present. Otherwise a
    // matching flag such as `--accesslog=true` belongs to the user and is kept.
    $managedCommandsAddedByCoolify = $hasStoredUserCommands || array_diff($managedCommands, $commands) === [];
    if ($managedCommandsAddedByCoolify) {
        $commands = array_values(array_filter(
            $commands,
            fn (mixed $command): bool => ! in_array($command, $managedCommands, true)
        ));
    }

    if ($enabled) {
        foreach ($commands as $command) {
            if (isTraefikAccessLogCommand($command) && ! in_array($command, $userCommands, true)) {
                $userCommands[] = $command;
            }
        }

        $commands = [
            ...array_filter($commands, fn (mixed $command): bool => ! isTraefikAccessLogCommand($command)),
            ...$managedCommands,
        ];

        if ($storedUserCommands !== $userCommands) {
            $server->proxy->set(TRAEFIK_USER_ACCESSLOG_COMMANDS_KEY, $userCommands);
            $server->save();
        }
    } elseif ($hasStoredUserCommands) {
        foreach ($userCommands as $command) {
            if (! in_array($command, $commands, true)) {
                $commands[] = $command;
            }
        }

        $server->proxy->forget(TRAEFIK_USER_ACCESSLOG_COMMANDS_KEY);
        $server->save();
    }

    return array_values($commands);
}

/**
 * Container of the Traefik access log rotation sidecar that traffic analytics adds to the proxy.
 */
const TRAEFIK_LOGROTATE_CONTAINER = 'coolify-proxy-logrotate';

function applyTrafficAnalyticsToProxyConfigArray(Server $server, array $config): array
{
    $enabled = $server->isTrafficAnalyticsEnabled();

    if ($server->proxyType() === ProxyTypes::TRAEFIK->value) {
        data_set($config, 'services.traefik.command', updateTaggedProxyComposeList(
            data_get($config, 'services.traefik.command', []),
            fn (array $commands): array => applyTraefikAccessLogCommands($server, $commands, $enabled),
            'Traefik commands must be a YAML list.',
        ));
        unset($config['services']['traefik-logrotate']);

        if ($enabled && ! $server->isSwarm()) {
            $proxyPath = devHostDockerPath($server, $server->proxyPath());
            $config['services']['traefik-logrotate'] = [
                'container_name' => TRAEFIK_LOGROTATE_CONTAINER,
                'image' => 'alpine:3.24',
                'restart' => RESTART_MODE,
                'network_mode' => 'none',
                'volumes' => [
                    "{$proxyPath}:/traefik",
                ],
                'labels' => [
                    'coolify.managed=true',
                ],
                // Docker Compose interpolates `$VAR`, so every `$` is escaped as `$$`.
                'entrypoint' => ['/bin/sh', '-c', str_replace('$', '$$', traefikAccessLogRotationScript())],
            ];
        }
    } elseif ($server->proxyType() === ProxyTypes::CADDY->value) {
        // Caddy writes /traffic/access.log and Sentinel reads <trafficLogDirectory>/access.log, so both use one path.
        $trafficVolume = StartSentinel::trafficLogDirectory($server).':/traffic';
        data_set($config, 'services.caddy.volumes', updateTaggedProxyComposeList(
            data_get($config, 'services.caddy.volumes', []),
            function (array $volumes) use ($enabled, $trafficVolume): array {
                // Coolify owns /traffic: replace an older mount with a different source path.
                $volumes = array_values(array_filter($volumes, fn (mixed $volume): bool => ! isCaddyTrafficVolume($volume)));
                if ($enabled) {
                    $volumes[] = $trafficVolume;
                }

                return $volumes;
            },
            'Caddy volumes must be a YAML list.',
        ));
    }

    return $config;
}

/**
 * True for a Caddy volume that mounts to the /traffic access-log directory (short or long syntax).
 */
function isCaddyTrafficVolume(mixed $volume): bool
{
    if (is_array($volume)) {
        return rtrim((string) data_get($volume, 'target'), '/') === '/traffic';
    }

    if (! is_string($volume)) {
        return false;
    }

    $parts = explode(':', $volume);

    return count($parts) >= 2 && rtrim($parts[1], '/') === '/traffic';
}

/**
 * Check if a network name is a Docker predefined system network.
 * These networks cannot be created, modified, or managed by docker network commands.
 *
 * @param  string  $network  Network name to check
 * @return bool True if it's a predefined network that should be skipped
 */
function isDockerPredefinedNetwork(string $network): bool
{
    // Only filter 'default' and 'host' to match existing codebase patterns
    // See: bootstrap/helpers/parsers.php:891, bootstrap/helpers/shared.php:689,748
    return in_array($network, ['default', 'host'], true);
}

function isUsableDockerNetworkName(mixed $network): bool
{
    return is_string($network)
        && $network !== ''
        && ! isDockerPredefinedNetwork($network)
        && ValidationPatterns::isValidDockerNetwork($network);
}

/**
 * Create a Docker network when it does not exist. The network name is always a single escaped argument.
 */
function dockerNetworkEnsureCommand(string $network, bool $overlay = false, bool $quietCreate = false): string
{
    $safe = escapeshellarg($network);
    $createFlags = $overlay
        ? '--driver overlay --attachable'
        : '--attachable';
    $quiet = $quietCreate ? ' >/dev/null' : '';

    return "docker network inspect {$safe} >/dev/null 2>&1 || docker network create {$createFlags} {$safe}{$quiet}";
}

/**
 * Create a bridge network that the proxy receives traffic from, with IPv6 when Docker can allocate it.
 * On an IPv4-only network, Docker forwards IPv6 clients through docker-proxy, so the proxy sees the
 * bridge gateway (172.x.0.1) instead of the client address (#3436). Falls back to IPv4 only when IPv6
 * is not available, or when Docker reports the IPv6 gateway with a prefix length (Docker 27.0 to 28.0.0,
 * moby/moby#49520), which the Docker CLI and Compose in the helper image cannot read. Like scripts/upgrade.sh.
 * An existing network is not changed.
 *
 * It is one `sh -c` script that always exits 0, so parseCommandsByLineForSudo() only puts sudo in front.
 * Do not add a suffix such as `|| true`: then the parser adds sudo inside the script.
 */
function dockerProxyNetworkEnsureCommand(string $network): string
{
    $script = 'net='.escapeshellarg($network)."\n".<<<'SH'
        docker network inspect "$net" >/dev/null 2>&1 && exit 0
        if docker network create --attachable --ipv6 "$net" >/dev/null 2>&1; then
            case "$(docker network inspect --format '{{range .IPAM.Config}}{{.Gateway}} {{end}}' "$net" 2>/dev/null)" in
                */*) docker network rm "$net" >/dev/null 2>&1 && docker network create --attachable "$net" >/dev/null ;;
            esac
        else
            docker network create --attachable "$net" >/dev/null
        fi
        exit 0
        SH;

    return 'sh -c '.escapeShellValue($script);
}

/**
 * Connects coolify-proxy to $network without making it the default gateway of the proxy.
 * Docker picks the gateway by name when priorities are equal, and a gateway change breaks the open
 * connections of the proxy. Docker < 28 has no --gw-priority, so the second command connects without it.
 */
function dockerProxyNetworkConnectCommand(string $network): string
{
    $safe = escapeshellarg($network);

    return "docker network connect --gw-priority -1 {$safe} coolify-proxy >/dev/null 2>&1 || docker network connect {$safe} coolify-proxy >/dev/null 2>&1 || true";
}

function collectProxyDockerNetworksByServer(Server $server)
{
    if (! $server->isFunctional()) {
        return collect();
    }
    $proxyType = $server->proxyType();
    if (is_null($proxyType) || $proxyType === 'NONE') {
        return collect();
    }
    $networks = instant_remote_process([remoteCommandWithTimeout('docker inspect --format="{{json .NetworkSettings.Networks }}" coolify-proxy')], $server, false, timeout: 30);

    return collect($networks)->map(function ($network) {
        return collect(json_decode($network))->keys();
    })->flatten()->unique();
}
function collectDockerNetworksByServer(Server $server)
{
    $allNetworks = collect([]);
    if ($server->isSwarm()) {
        $networks = collect($server->swarmDockers)->map(function ($docker) {
            return $docker['network'];
        });
    } else {
        // Standalone networks
        $networks = collect($server->standaloneDockers)->map(function ($docker) {
            return $docker['network'];
        });
    }
    $allNetworks = $allNetworks->merge($networks);
    // Service networks
    foreach ($server->services()->get() as $service) {
        if ($service->isRunning()) {
            $networks->push($service->proxyNetworks());
        }
        $allNetworks->push($service->proxyNetworks());
    }
    // Docker compose based apps
    $docker_compose_apps = $server->dockerComposeBasedApplications();
    foreach ($docker_compose_apps as $app) {
        if ($app->isRunning()) {
            $networks->push($app->uuid);
        }
        $allNetworks->push($app->uuid);
    }
    // Docker compose based preview deployments
    $docker_compose_previews = $server->dockerComposeBasedPreviewDeployments();
    foreach ($docker_compose_previews as $preview) {
        if (! $preview->isRunning()) {
            continue;
        }
        $pullRequestId = $preview->pull_request_id;
        $applicationId = $preview->application_id;
        $application = Application::find($applicationId);
        if (! $application) {
            continue;
        }
        $network = "{$application->uuid}-{$pullRequestId}";
        $networks->push($network);
        $allNetworks->push($network);
    }
    $networks = collect($networks)->flatten()->unique()->filter(fn ($network) => isUsableDockerNetworkName($network));
    $allNetworks = $allNetworks->flatten()->unique()->filter(fn ($network) => isUsableDockerNetworkName($network));
    if ($server->isSwarm()) {
        if ($networks->count() === 0) {
            $networks = collect(['coolify-overlay']);
            $allNetworks = collect(['coolify-overlay']);
        }
    } else {
        if ($networks->count() === 0) {
            $networks = collect(['coolify']);
            $allNetworks = collect(['coolify']);
        }
    }

    return [
        'networks' => $networks,
        'allNetworks' => $allNetworks,
    ];
}
function connectProxyToNetworks(Server $server)
{
    if ($server->isSwarm()) {
        ['networks' => $networks] = collectDockerNetworksByServer($server);
        $commands = $networks->map(function ($network) {
            $safe = escapeshellarg($network);

            return [
                dockerNetworkEnsureCommand($network, overlay: true, quietCreate: true),
                dockerProxyNetworkConnectCommand($network),
                "echo 'Successfully connected coolify-proxy to {$safe} network.'",
            ];
        });

        return $commands->flatten();
    }

    return collect([
        'for network in $(docker inspect $(docker ps -a --filter label=coolify.managed=true --format "{{.ID}}") --format=\'{{range $network, $_ := .NetworkSettings.Networks}}{{println $network}}{{end}}\' 2>/dev/null | sort -u); do',
        '    if [ -z "$network" ] || [ "$network" = "bridge" ] || [ "$network" = "host" ] || [ "$network" = "none" ] || [ "$network" = "default" ]; then',
        '        continue',
        '    fi',
        '    if docker network inspect "$network" >/dev/null 2>&1; then',
        '        docker network connect --gw-priority -1 "$network" coolify-proxy >/dev/null 2>&1 || docker network connect "$network" coolify-proxy >/dev/null 2>&1 || true',
        '    fi',
        'done',
    ]);
}

/**
 * Ensures all required networks exist before docker compose up.
 * This must be called BEFORE docker compose up since the compose file declares networks as external.
 *
 * @param  Server  $server  The server to ensure networks on
 * @return Collection Commands to create networks if they don't exist
 */
function ensureProxyNetworksExist(Server $server)
{
    ['allNetworks' => $networks] = collectDockerNetworksByServer($server);

    $commands = $networks->map(function ($network) use ($server) {
        $safe = escapeshellarg($network);

        return [
            "echo 'Ensuring network {$safe} exists...'",
            $server->isSwarm()
                ? dockerNetworkEnsureCommand($network, overlay: true)
                : dockerProxyNetworkEnsureCommand($network),
        ];
    });

    return $commands->flatten();
}

function extractCustomProxyCommands(Server $server, string $existing_config): array
{
    $custom_commands = [];
    $proxy_type = $server->proxyType();

    if ($proxy_type !== ProxyTypes::TRAEFIK->value || empty($existing_config)) {
        return $custom_commands;
    }

    try {
        $yaml = withoutProxyComposeTags(Yaml::parse($existing_config, Yaml::PARSE_CUSTOM_TAGS));
        $existing_commands = data_get($yaml, 'services.traefik.command', []);

        if (empty($existing_commands) || ! is_array($existing_commands)) {
            return $custom_commands;
        }

        // Define default commands that Coolify generates
        $default_command_prefixes = [
            '--ping=',
            '--api.',
            '--entrypoints.http.address=',
            '--entrypoints.https.address=',
            '--entrypoints.http.http.encodequerysemicolons=',
            '--entryPoints.http.http2.maxConcurrentStreams=',
            '--entrypoints.https.http.encodequerysemicolons=',
            '--entryPoints.https.http2.maxConcurrentStreams=',
            '--entrypoints.https.http3',
            '--providers.file.',
            '--certificatesresolvers.',
            '--providers.docker',
            '--providers.swarm',
            '--log.level=',
            '--accesslog.',
        ];

        // Extract commands that don't match default prefixes (these are custom)
        foreach ($existing_commands as $command) {
            $is_default = false;
            foreach ($default_command_prefixes as $prefix) {
                if (str_starts_with($command, $prefix)) {
                    $is_default = true;
                    break;
                }
            }
            if (! $is_default) {
                $custom_commands[] = $command;
            }
        }
    } catch (Exception $e) {
        // If we can't parse the config, return empty array
        // Silently fail to avoid breaking the proxy regeneration
    }

    return $custom_commands;
}

/**
 * Removes the dashboard router labels that older Coolify versions generated for Traefik.
 * These labels route requests with the proxy container name as Host header to the Traefik API and dashboard.
 * Comments and formatting are kept. A router or label set that the user changed is not touched.
 */
function removeLegacyTraefikDashboardLabels(string $configuration): string
{
    $legacyLabels = [
        'traefik.enable=true',
        'traefik.http.routers.traefik.entrypoints=http',
        'traefik.http.routers.traefik.service=api@internal',
        'traefik.http.services.traefik.loadbalancer.server.port=8080',
    ];

    try {
        // Merge tags such as `!override` are kept in the text; the comparison below ignores them.
        $yaml = withoutProxyComposeTags(Yaml::parse($configuration, Yaml::PARSE_CUSTOM_TAGS));
    } catch (Throwable) {
        return $configuration;
    }

    $expected = $yaml;
    $changed = false;
    foreach (['services.traefik.labels', 'services.traefik.deploy.labels'] as $path) {
        $labels = data_get($yaml, $path);
        if (! is_array($labels) || ! array_is_list($labels) || array_filter($labels, 'is_string') !== $labels) {
            continue;
        }

        $traefikLabels = array_filter($labels, fn (string $label) => str_starts_with($label, 'traefik.'));
        if (! in_array('traefik.http.routers.traefik.service=api@internal', $traefikLabels, true) || array_diff($traefikLabels, $legacyLabels) !== []) {
            continue;
        }

        $newLabels = [];
        foreach ($labels as $label) {
            if ($label === 'traefik.enable=true') {
                $newLabels[] = 'traefik.enable=false';
            } elseif (! in_array($label, $legacyLabels, true)) {
                $newLabels[] = $label;
            }
        }
        data_set($expected, $path, $newLabels);
        $changed = true;
    }

    if (! $changed) {
        return $configuration;
    }

    // Edit only the lines of the traefik service, so equal labels of other services stay unchanged.
    $block = traefikServiceBlockRange($configuration);
    if ($block === null) {
        return $configuration;
    }
    [$start, $length] = $block;
    $traefikBlock = preg_replace('/^([ \t]*-[ \t]*([\'"]?))traefik\.enable=true(\2[ \t]*)(?=\R|\z)/m', '$1traefik.enable=false$3', substr($configuration, $start, $length));
    foreach (array_slice($legacyLabels, 1) as $label) {
        $traefikBlock = preg_replace('/^[ \t]*-[ \t]*([\'"]?)'.preg_quote($label, '/').'\1[ \t]*(?:\R|\z)/m', '', $traefikBlock);
    }
    $fixed = substr($configuration, 0, $start).$traefikBlock.substr($configuration, $start + $length);

    // Keep the original when the line edit also changed other parts of the file.
    try {
        return withoutProxyComposeTags(Yaml::parse($fixed, Yaml::PARSE_CUSTOM_TAGS)) === $expected ? $fixed : $configuration;
    } catch (Throwable) {
        return $configuration;
    }
}

/**
 * The byte offset and length of the `traefik` service block under the top-level `services` key,
 * or null when the block cannot be found in the text.
 *
 * @return array{0: int, 1: int}|null
 */
function traefikServiceBlockRange(string $configuration): ?array
{
    if (! preg_match('/^services:[ \t]*(?:#.*)?$/m', $configuration, $services, PREG_OFFSET_CAPTURE)) {
        return null;
    }
    $offset = $services[0][1] + strlen($services[0][0]);

    // The services are the lines with the indent of the first content line below `services:`.
    if (! preg_match('/^([ \t]+)[^\s#]/m', $configuration, $firstChild, PREG_OFFSET_CAPTURE, $offset)) {
        return null;
    }
    $indent = preg_quote($firstChild[1][0], '/');
    if (! preg_match('/^'.$indent.'([\'"]?)traefik\1:[ \t]*(?:#.*)?(?:\R|\z)/m', $configuration, $traefik, PREG_OFFSET_CAPTURE, $offset)) {
        return null;
    }
    $start = $traefik[0][1] + strlen($traefik[0][0]);

    // The block ends at the next content line that is not indented deeper than the service key.
    $end = preg_match('/^(?!'.$indent.'[ \t])(?=[ \t]*[^\s#])/m', $configuration, $next, PREG_OFFSET_CAPTURE, $start)
        ? $next[0][1]
        : strlen($configuration);

    return [$start, $end - $start];
}

/**
 * Saves the Traefik configuration without the legacy dashboard labels. The next proxy restart applies it.
 */
function removeLegacyTraefikDashboardExposure(Server $server): bool
{
    $configuration = $server->proxy->get('last_saved_proxy_configuration');
    if ($server->proxyType() !== ProxyTypes::TRAEFIK->value || ! is_string($configuration) || blank($configuration)) {
        return false;
    }

    $fixed = removeLegacyTraefikDashboardLabels($configuration);
    if ($fixed === $configuration) {
        return false;
    }

    // The running proxy still uses the old configuration, so the UI must ask for a restart.
    if (blank($server->proxy->get('last_applied_settings'))) {
        $server->proxy->last_applied_settings = md5(base64_encode($configuration));
    }
    $server->proxy->last_saved_proxy_configuration = $fixed;
    $server->proxy->last_saved_settings = md5(base64_encode($fixed));
    $server->save();

    Log::info('Removed legacy Traefik dashboard labels from the proxy configuration', ['server_id' => $server->id]);

    return true;
}

/**
 * Development only. Older dev builds wrote the dev data volume path (/var/lib/docker/volumes/<name>_coolify_data/_data)
 * into the proxy configuration of every server. Replace it with the path for this server (devHostDockerPath()):
 * /data/coolify on a dev KVM VM, the configured volume path on the testing-host server. The next proxy restart applies it.
 */
function replaceDevHostDockerProxyPaths(Server $server): bool
{
    if (! app()->bound('config') || ! isDev()) {
        return false;
    }
    $configuration = $server->proxy->get('last_saved_proxy_configuration');
    if (! is_string($configuration) || blank($configuration)) {
        return false;
    }

    $configuredVolume = preg_quote(basename(dirname(devDockerVolumeDataPath('constants.coolify.dev_data_volume', 'coolify_dev_coolify_data'))), '#');
    $pattern = "#/var/lib/docker/volumes/(?:[A-Za-z0-9][A-Za-z0-9_.-]*_coolify_data|{$configuredVolume})/_data(?=[/:'\"\\s]|$)#m";
    $fixed = preg_replace($pattern, devHostDockerPath($server, base_configuration_dir()), $configuration);
    if (! is_string($fixed) || $fixed === $configuration) {
        return false;
    }

    try {
        // The Caddy /traffic mount and the Traefik log rotation mount depend on the proxy type, so rebuild them.
        $fixed = applyTrafficAnalyticsToProxyConfiguration($server, $fixed);
    } catch (Throwable) {
        // Keep the plain path replacement for a configuration that is not a YAML mapping.
    }

    if (blank($server->proxy->get('last_applied_settings'))) {
        $server->proxy->last_applied_settings = md5(base64_encode($configuration));
    }
    $server->proxy->last_saved_proxy_configuration = $fixed;
    $server->proxy->last_saved_settings = md5(base64_encode($fixed));
    $server->save();

    Log::info('Replaced the development data volume path in the proxy configuration', ['server_id' => $server->id]);

    return true;
}

function generateDefaultProxyConfiguration(Server $server, array $custom_commands = [])
{
    Log::info('Generating default proxy configuration', [
        'server_id' => $server->id,
        'server_name' => $server->name,
        'custom_commands_count' => count($custom_commands),
        'caller' => debug_backtrace(DEBUG_BACKTRACE_IGNORE_ARGS, 3)[1]['class'] ?? 'unknown',
    ]);

    $proxy_path = $server->proxyPath();
    $proxy_type = $server->proxyType();

    if ($server->isSwarm()) {
        $networks = collect($server->swarmDockers)->map(function ($docker) {
            return $docker['network'];
        })->unique();
        if ($networks->count() === 0) {
            $networks = collect(['coolify-overlay']);
        }
    } else {
        $networks = collect($server->standaloneDockers)->map(function ($docker) {
            return $docker['network'];
        })->unique();
        if ($networks->count() === 0) {
            $networks = collect(['coolify']);
        }
    }

    $array_of_networks = collect([]);
    $filtered_networks = collect([]);
    $networks->map(function ($network) use ($array_of_networks, $filtered_networks) {
        if (isDockerPredefinedNetwork($network)) {
            return; // Predefined networks cannot be used in network configuration
        }

        $array_of_networks[$network] = [
            'external' => true,
        ];
        $filtered_networks->push($network);
    });
    if ($proxy_type === ProxyTypes::TRAEFIK->value) {
        $labels = [
            'traefik.enable=false',
            'coolify.managed=true',
            'coolify.proxy=true',
        ];
        $config = [
            'name' => 'coolify-proxy',
            'networks' => $array_of_networks->toArray(),
            'services' => [
                'traefik' => [
                    'container_name' => 'coolify-proxy',
                    'image' => 'traefik:v3.8',
                    'restart' => RESTART_MODE,
                    'extra_hosts' => [
                        'host.docker.internal:host-gateway',
                    ],
                    'networks' => $filtered_networks->toArray(),
                    'ports' => [
                        '80:80',
                        '443:443',
                        '443:443/udp',
                        '8080:8080',
                    ],
                    'healthcheck' => [
                        'test' => 'wget -qO- http://localhost:80/ping || exit 1',
                        'interval' => '4s',
                        'timeout' => '2s',
                        'retries' => 5,
                    ],
                    'volumes' => [
                        '/var/run/docker.sock:/var/run/docker.sock:ro',

                    ],
                    'command' => [
                        '--ping=true',
                        '--ping.entrypoint=http',
                        '--api.dashboard=true',
                        '--entrypoints.http.address=:80',
                        '--entrypoints.https.address=:443',
                        '--entrypoints.http.http.encodequerysemicolons=true',
                        '--entryPoints.http.http2.maxConcurrentStreams=250',
                        '--entrypoints.https.http.encodequerysemicolons=true',
                        '--entryPoints.https.http2.maxConcurrentStreams=250',
                        '--entrypoints.https.http3',
                        '--providers.file.directory=/traefik/dynamic/',
                        '--providers.file.watch=true',
                        '--certificatesresolvers.letsencrypt.acme.httpchallenge=true',
                        '--certificatesresolvers.letsencrypt.acme.httpchallenge.entrypoint=http',
                        '--certificatesresolvers.letsencrypt.acme.storage=/traefik/acme.json',
                        '--certificatesresolvers.letsencrypt.acme.keytype=EC384',
                    ],
                    'labels' => $labels,
                ],
            ],
        ];
        if (isDev()) {
            $config['services']['traefik']['command'][] = '--api.insecure=true';
            $config['services']['traefik']['command'][] = '--log.level=debug';
            $config['services']['traefik']['command'][] = '--accesslog.bufferingsize=100';
        } else {
            $config['services']['traefik']['command'][] = '--api.insecure=false';
        }
        $config['services']['traefik']['volumes'][] = devHostDockerPath($server, $proxy_path).':/traefik';
        if ($server->isSwarm()) {
            data_forget($config, 'services.traefik.container_name');
            data_forget($config, 'services.traefik.restart');
            data_forget($config, 'services.traefik.labels');

            $config['services']['traefik']['command'][] = '--providers.swarm.endpoint=unix:///var/run/docker.sock';
            $config['services']['traefik']['command'][] = '--providers.swarm.exposedbydefault=false';
            $config['services']['traefik']['deploy'] = [
                'labels' => $labels,
                'placement' => [
                    'constraints' => [
                        'node.role==manager',
                    ],
                ],
            ];
        } else {
            $config['services']['traefik']['command'][] = '--providers.docker=true';
            $config['services']['traefik']['command'][] = '--providers.docker.exposedbydefault=false';
        }

        // Append custom commands (e.g., trustedIPs for Cloudflare)
        if (! empty($custom_commands)) {
            foreach ($custom_commands as $custom_command) {
                $config['services']['traefik']['command'][] = $custom_command;
            }
        }

    } elseif ($proxy_type === 'CADDY') {
        $config = [
            'networks' => $array_of_networks->toArray(),
            'services' => [
                'caddy' => [
                    'container_name' => 'coolify-proxy',
                    'image' => Server::RECOMMENDED_CADDY_PROXY_IMAGE,
                    'restart' => RESTART_MODE,
                    'extra_hosts' => [
                        'host.docker.internal:host-gateway',
                    ],
                    'environment' => [
                        'CADDY_DOCKER_POLLING_INTERVAL=5s',
                        'CADDY_DOCKER_CADDYFILE_PATH=/dynamic/Caddyfile',
                    ],
                    'networks' => $filtered_networks->toArray(),
                    'ports' => [
                        '80:80',
                        '443:443',
                        '443:443/udp',
                    ],
                    'labels' => [
                        'coolify.managed=true',
                        'coolify.proxy=true',
                        'caddy.key_type=p384',
                    ],
                    'volumes' => [
                        '/var/run/docker.sock:/var/run/docker.sock:ro',
                        devHostDockerPath($server, "{$proxy_path}/dynamic").':/dynamic',
                        devHostDockerPath($server, "{$proxy_path}/config").':/config',
                        devHostDockerPath($server, "{$proxy_path}/data").':/data',
                    ],
                ],
            ],
        ];
    } else {
        return null;
    }

    $config = applyTrafficAnalyticsToProxyConfigArray($server, $config);
    $config = Yaml::dump($config, 12, 2);
    SaveProxyConfiguration::run($server, $config);

    return $config;
}

function getExactTraefikVersionFromContainer(Server $server): ?string
{
    try {
        Log::debug("getExactTraefikVersionFromContainer: Server '{$server->name}' (ID: {$server->id}) - Checking for exact version");

        // Method A: Execute traefik version command (most reliable)
        $versionCommand = remoteCommandWithTimeout('docker exec coolify-proxy traefik version')." 2>/dev/null | grep -oP 'Version:\s+\K\d+\.\d+\.\d+'";
        Log::debug("getExactTraefikVersionFromContainer: Server '{$server->name}' (ID: {$server->id}) - Running: {$versionCommand}");

        $output = instant_remote_process([$versionCommand], $server, false, timeout: 30);

        if (! empty(trim($output))) {
            $version = trim($output);
            Log::debug("getExactTraefikVersionFromContainer: Server '{$server->name}' (ID: {$server->id}) - Detected exact version from command: {$version}");

            return $version;
        }

        // Method B: Try OCI label as fallback
        $labelCommand = "docker inspect coolify-proxy --format '{{index .Config.Labels \"org.opencontainers.image.version\"}}' 2>/dev/null";
        Log::debug("getExactTraefikVersionFromContainer: Server '{$server->name}' (ID: {$server->id}) - Trying OCI label");

        $label = instant_remote_process([$labelCommand], $server, false);

        if (! empty(trim($label))) {
            // Extract version number from label (might have 'v' prefix)
            if (preg_match('/(\d+\.\d+\.\d+)/', trim($label), $matches)) {
                Log::debug("getExactTraefikVersionFromContainer: Server '{$server->name}' (ID: {$server->id}) - Detected from OCI label: {$matches[1]}");

                return $matches[1];
            }
        }

        Log::debug("getExactTraefikVersionFromContainer: Server '{$server->name}' (ID: {$server->id}) - Could not detect exact version");

        return null;
    } catch (Exception $e) {
        Log::error("getExactTraefikVersionFromContainer: Server '{$server->name}' (ID: {$server->id}) - Error: ".$e->getMessage());

        return null;
    }
}

function getTraefikVersionFromDockerCompose(Server $server): ?string
{
    try {
        Log::debug("getTraefikVersionFromDockerCompose: Server '{$server->name}' (ID: {$server->id}) - Starting version detection");

        // Try to get exact version from running container (e.g., "3.6.0")
        $exactVersion = getExactTraefikVersionFromContainer($server);
        if ($exactVersion) {
            Log::debug("getTraefikVersionFromDockerCompose: Server '{$server->name}' (ID: {$server->id}) - Using exact version: {$exactVersion}");

            return $exactVersion;
        }

        // Fallback: Check image tag (current method)
        Log::debug("getTraefikVersionFromDockerCompose: Server '{$server->name}' (ID: {$server->id}) - Falling back to image tag detection");

        $containerName = 'coolify-proxy';
        $inspectCommand = "docker inspect {$containerName} --format '{{.Config.Image}}' 2>/dev/null";

        $image = instant_remote_process([$inspectCommand], $server, false);

        if (empty(trim($image))) {
            Log::debug("getTraefikVersionFromDockerCompose: Server '{$server->name}' (ID: {$server->id}) - Container '{$containerName}' not found or not running");

            return null;
        }

        $image = trim($image);
        Log::debug("getTraefikVersionFromDockerCompose: Server '{$server->name}' (ID: {$server->id}) - Running container image: {$image}");

        // Extract version from image string (e.g., "traefik:v3.6" or "traefik:3.6.0" or "traefik:latest")
        if (preg_match('/traefik:(v?\d+\.\d+(?:\.\d+)?|latest)/i', $image, $matches)) {
            Log::debug("getTraefikVersionFromDockerCompose: Server '{$server->name}' (ID: {$server->id}) - Extracted version from image tag: {$matches[1]}");

            return $matches[1];
        }

        Log::debug("getTraefikVersionFromDockerCompose: Server '{$server->name}' (ID: {$server->id}) - Image format doesn't match expected pattern: {$image}");

        return null;
    } catch (Exception $e) {
        Log::error("getTraefikVersionFromDockerCompose: Server '{$server->name}' (ID: {$server->id}) - Error: ".$e->getMessage());

        return null;
    }
}

/**
 * Validation rule for an HTML page that Coolify sends to the proxy in one shell command
 * (see Server::PROXY_ERROR_PAGE_MAX_BYTES).
 */
function proxyPageSizeRule(string $name): Closure
{
    return function (string $attribute, mixed $value, Closure $fail) use ($name): void {
        if (strlen((string) $value) > Server::PROXY_ERROR_PAGE_MAX_BYTES) {
            $fail("The {$name} must not be larger than ".(Server::PROXY_ERROR_PAGE_MAX_BYTES / 1024).' KB.');
        }
    };
}

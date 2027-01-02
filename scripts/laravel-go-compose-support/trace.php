<?php

/**
 * Records each call of the Compose parsers for compare-laravel-go-compose.
 *
 * The script copies this file into bootstrap/helpers of a temporary copy of the
 * repository, where it renames the real functions to recorded*. A record holds
 * the rows before and after the call, with the field names of the Go structs.
 */

use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Models\EnvironmentVariable;
use App\Models\LocalFileVolume;
use App\Models\LocalPersistentVolume;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\SharedEnvironmentVariable;
use Illuminate\Support\Carbon;
use Illuminate\Support\Collection;
use Illuminate\Support\Str;

function serviceParser(Service $resource): Collection
{
    return composeTraceCall('service', $resource, [], fn () => recordedServiceParser($resource));
}

function applicationParser(Application $resource, int $pull_request_id = 0, ?int $preview_id = null, ?string $commit = null): Collection
{
    return composeTraceCall('application', $resource, [
        'PullRequest' => $pull_request_id,
        'PreviewID' => $preview_id ?? 0,
        'Commit' => $commit ?? '',
    ], fn () => recordedApplicationParser($resource, $pull_request_id, $preview_id, $commit));
}

function parseDockerComposeFile(Service|Application $resource, bool $isNew = false, int $pull_request_id = 0, ?int $preview_id = null)
{
    return composeTraceCall($resource instanceof Service ? 'service' : 'application', $resource, $resource instanceof Service ? [] : [
        'PullRequest' => $pull_request_id,
        'PreviewID' => $preview_id ?? 0,
    ], fn () => recordedLegacyParser($resource, $isNew, $pull_request_id, $preview_id));
}

/** Replaces the dispatch of ServerFilesFromServerJob in the legacy parser. */
function composeTraceFilesRead(Application|ServiceApplication|ServiceDatabase $resource): void
{
    $GLOBALS['composeTraceFilesRead'][] = $resource instanceof Application ? '' : (string) $resource->name;
}

function updateCompose(ServiceApplication|ServiceDatabase $resource)
{
    return composeTraceCall('update', $resource->service, [
        'Part' => (string) $resource->name,
        'IsDatabase' => $resource instanceof ServiceDatabase,
    ], fn () => recordedUpdateCompose($resource));
}

function validateDockerComposeForInjection(string $composeYaml): void
{
    $record = ['Kind' => 'validate', 'Test' => 'validation', 'Options' => ['Source' => $composeYaml]];
    try {
        recordedValidation($composeYaml);
    } catch (Throwable $e) {
        $record['Error'] = class_basename($e).': '.$e->getMessage();
        throw $e;
    } finally {
        composeTraceWrite($record);
    }
}

/** Saves the domains of a service application, as the Domains page does. */
function composeTraceSaveDomains(ServiceApplication $part, string $domains): void
{
    composeTraceCall('domains', $part->service, ['Part' => $part->name, 'Domains' => $domains], function () use ($part, $domains) {
        $part->fqdn = $domains;
        $part->save();
    });
}

/** The wrapper of ApplicationPreview::generate_preview_fqdn_compose() calls this. */
function composeTracePreviewDomains(ApplicationPreview $preview, bool $withoutApplicationDomain, bool $keepExisting, Closure $call): mixed
{
    if ($preview->exists && ! $preview->isDirty()) {
        // PHP does not save a column that is equal in a stale model.
        $preview->refresh();
    }

    return composeTraceCall('preview', $preview->application, [
        'PullRequest' => $preview->pull_request_id,
        'WithoutApplicationDomain' => $withoutApplicationDomain,
        'KeepExisting' => $keepExisting,
    ], $call);
}

function composeTraceCall(string $kind, Service|Application|null $resource, array $options, Closure $call): mixed
{
    if ($resource === null) {
        return $call();
    }
    $filesRead = $GLOBALS['composeTraceFilesRead'] ?? [];
    $GLOBALS['composeTraceFilesRead'] = [];
    // A fixed time makes the container names and the Supabase tokens repeatable.
    $testNow = Carbon::getTestNow();
    Carbon::setTestNow($testNow ?? now()->startOfSecond());
    $record = ['Kind' => $kind, 'Test' => composeTraceTest(), 'Version' => (string) $resource->compose_parsing_version, 'Options' => (object) $options];
    try {
        $record['Before'] = composeTraceState($resource);
    } catch (Throwable $e) {
        $record['Skipped'] = $e->getMessage();
    }
    try {
        $result = $call();
        $record['Result'] = $result instanceof Collection ? $result->toArray() : null;

        return $result;
    } catch (Throwable $e) {
        $record['Error'] = class_basename($e).': '.$e->getMessage();
        throw $e;
    } finally {
        if (! isset($record['Skipped'])) {
            $record['FilesRead'] = $GLOBALS['composeTraceFilesRead'];
            $record['Warnings'] = $resource->composeVolumeWarnings();
            // updateCompose() saves another model of the service during a legacy parse.
            $isLegacyService = $resource instanceof Service && (int) $resource->compose_parsing_version < 3;
            $record['After'] = composeTraceState($isLegacyService ? $resource->fresh() : $resource);
        }
        composeTraceWrite($record);
        Carbon::setTestNow($testNow);
        $GLOBALS['composeTraceFilesRead'] = [...$filesRead, ...$GLOBALS['composeTraceFilesRead']];
    }
}

function composeTraceWrite(array $record): void
{
    // A name can contain bytes that are not UTF-8. The Go parser gets the same text only without them.
    $json = json_encode($record, JSON_UNESCAPED_SLASHES | JSON_PRESERVE_ZERO_FRACTION)
        ?: json_encode(['Kind' => $record['Kind'], 'Test' => $record['Test'], 'Skipped' => json_last_error_msg()]);
    file_put_contents('compress.zlib://'.getenv('COMPOSE_TRACE').'/'.getmypid().'.jsonl.gz', $json."\n", FILE_APPEND);
}

function composeTraceTest(): string
{
    $name = Str::after(test()->name(), '__pest_evaluable_');
    $case = trim(Str::after((string) test()->dataName(), 'dataset '), '"');

    return str_contains($name, 'exactly_as_recorded') ? $case : trim("{$name} {$case}");
}

function composeTraceState(Service|Application $resource): array
{
    if (! $resource->exists) {
        throw new LogicException('The resource is not saved.');
    }
    // A caller can change the text without a save, for example for the file of a pull request.
    $compose = $resource->docker_compose_raw;
    $usesPullRequestFile = $resource instanceof Application && $resource->usesPullRequestComposeFile;
    $resource = $resource->fresh();
    $server = $resource instanceof Service ? $resource->server : $resource->destination->server;
    $state = [
        'UUID' => $resource->uuid,
        'Name' => $resource->name,
        'ParsingVersion' => $resource->compose_parsing_version ?? '0',
        'ComposeRaw' => $compose ?? '',
        'Compose' => $resource->docker_compose,
        'Variables' => EnvironmentVariable::where('resourceable_type', $resource::class)->where('resourceable_id', $resource->id)
            ->orderBy('id')->get()->map(composeTraceVariable(...))->all(),
        'Shared' => composeTraceSharedVariables($resource, $server),
        'Server' => composeTraceServer($server),
        'Project' => $resource->project()->name,
        'Environment' => $resource->environment->name,
        'Network' => $resource->destination->network,
        'Version' => config('constants.coolify.version'),
        'Now' => now()->toIso8601String(),
    ];

    return $state + ($resource instanceof Service
        ? composeTraceService($resource)
        : ['UsePullRequestCompose' => $usesPullRequestFile] + composeTraceApplication($resource));
}

function composeTraceVariable(EnvironmentVariable $variable): array
{
    return [
        'ID' => $variable->id,
        'Key' => $variable->key,
        'Value' => $variable->value,
        'Comment' => $variable->comment,
        'IsPreview' => (bool) $variable->is_preview,
        'IsRequired' => (bool) $variable->is_required,
        'IsShared' => (bool) $variable->getRawOriginal('is_shared'),
        'IsShownOnce' => (bool) $variable->is_shown_once,
        'IsLiteral' => (bool) $variable->is_literal,
        'IsMultiline' => (bool) $variable->is_multiline,
        'IsRuntime' => (bool) $variable->is_runtime,
        'IsBuildtime' => (bool) $variable->is_buildtime,
        'IsProductionCopy' => (bool) $variable->is_production_value_copy,
        'PreserveNull' => (bool) $variable->preserve_compose_null,
        'UsesLegacyEscaping' => (bool) $variable->uses_legacy_escaping,
        'Services' => $variable->compose_services,
    ];
}

function composeTraceSharedVariables(Service|Application $resource, Server $server): array
{
    $scopes = [
        'team' => $resource->team()->id,
        'project' => $resource->environment->project_id,
        'environment' => $resource->environment_id,
        'server' => $server->id,
    ];

    return collect($scopes)->flatMap(fn (int $id, string $type) => SharedEnvironmentVariable::where('type', $type)
        ->where('team_id', $resource->team()->id)->where("{$type}_id", $id)->orderBy('id')->get()
        ->map(fn ($shared) => ['Type' => $type, 'Key' => $shared->key, 'Value' => (string) $shared->value]))->values()->all();
}

function composeTraceServer(Server $server): array
{
    $hostPaths = collect([backup_dir(), base_configuration_dir()])
        ->map(fn (string $path) => ['Container' => $path, 'Host' => devHostDockerPath($server, $path)])
        ->reject(fn (array $paths) => $paths['Container'] === $paths['Host'])->values()->all();

    return [
        'HostPaths' => $hostPaths,
        'IP' => $server->ip,
        'WildcardDomain' => $server->settings->wildcard_domain ?? '',
        'FallbackDomain' => sslip($server),
        'ProxyType' => $server->proxyType() ?? '',
        'CertificateResolver' => $server->traefikCertificateResolver() ?? '',
        'ExactLabels' => (bool) $server->settings->generate_exact_labels,
        'TrafficAnalytics' => $server->isTrafficAnalyticsEnabled(),
        'CaddyLogAppend' => $server->caddySupportsLogAppend(),
        'LogDrain' => $server->isLogDrainEnabled() ? generate_log_drain_configuration($server) : null,
    ];
}

function composeTraceStorages(Application|ServiceApplication|ServiceDatabase $resource): array
{
    return [
        'Volumes' => $resource->persistentStorages()->orderBy('id')->get()->map(fn (LocalPersistentVolume $volume) => [
            'ID' => $volume->id,
            'Name' => $volume->name,
            'MountPath' => $volume->mount_path,
            'HostPath' => $volume->host_path,
            'IsExternal' => (bool) $volume->is_external,
            'PreviewSuffix' => (bool) $volume->is_preview_suffix_enabled,
            'IgnoreDriverOptions' => (bool) $volume->ignores_compose_driver_options,
        ])->all(),
        'Files' => $resource->fileStorages()->orderBy('id')->get()->map(fn (LocalFileVolume $file) => [
            'ID' => $file->id,
            'FsPath' => $file->fs_path,
            'MountPath' => $file->mount_path,
            'VariableFsPath' => $file->variable_fs_path,
            'Content' => $file->content,
            'IsDirectory' => (bool) $file->is_directory,
            'IsHostFile' => (bool) $file->is_host_file,
            'PreviewSuffix' => (bool) $file->is_preview_suffix_enabled,
            'ComposeStatus' => $file->compose_status,
            'Pending' => (bool) $file->pending_initialization,
            'HasBackups' => $file->scheduledBackups()->exists(),
        ])->all(),
    ];
}

function composeTraceService(Service $service): array
{
    $parts = $service->applications()->orderBy('id')->get()->concat($service->databases()->orderBy('id')->get());

    return [
        'EscapeLabels' => (bool) $service->is_container_label_escape_enabled,
        'IncludeDefaults' => $service->include_coolify_default_variables !== false,
        'Type' => $service->service_type ?? '',
        'TemplatePort' => $service->getRequiredPort(),
        'Parts' => $parts->map(fn (ServiceApplication|ServiceDatabase $part) => composeTraceStorages($part) + [
            'ID' => $part->id,
            'UUID' => $part->uuid,
            'Name' => (string) $part->name,
            'HumanName' => $part->human_name,
            'IsDatabase' => $part instanceof ServiceDatabase,
            'Image' => $part->getRawOriginal('image'),
            'IsMigrated' => (bool) $part->is_migrated,
            'IsRemoved' => (bool) $part->is_removed_from_compose,
            'ExcludeFromStatus' => (bool) $part->exclude_from_status,
            'LogDrain' => (bool) $part->is_log_drain_enabled,
            'Ports' => $part->ports,
            'FQDN' => $part->fqdn,
            'DomainPortOverrides' => $part->domain_port_overrides,
            'DomainEndpoints' => $part->domain_endpoints,
            'NoindexDomains' => $part->noindex_domains,
            'DomainDNSStatuses' => $part->domain_dns_statuses,
            'IsDomainRemoved' => (bool) $part->is_domain_removed,
            'Redirect' => $part->redirect,
            'ForceHTTPS' => (bool) ($part->is_force_https_enabled ?? true),
            'PermanentRedirect' => (bool) $part->is_permanent_redirect_enabled,
            'Gzip' => (bool) ($part->is_gzip_enabled ?? true),
            'StripPrefix' => (bool) ($part->is_stripprefix_enabled ?? true),
            'CertificateResolver' => $part->traefik_certificate_resolver,
        ])->all(),
    ];
}

function composeTraceApplication(Application $application): array
{
    $settings = $application->settings;

    return composeTraceStorages($application) + [
        'EscapeLabels' => (bool) $settings->is_container_label_escape_enabled,
        'IncludeDefaults' => $settings->include_coolify_default_variables !== false,
        'BuildPack' => $application->build_pack,
        'FQDN' => $application->fqdn,
        'DomainPortOverrides' => $application->domain_port_overrides,
        'NoindexDomains' => $application->noindex_domains,
        'ComposeDomains' => $application->docker_compose_domains,
        'ImageOverrides' => $application->docker_compose_image_overrides,
        'IPAllowlist' => (string) $application->ip_allowlist,
        'GitBranch' => $application->git_branch,
        'PreviewURLTemplate' => $application->preview_url_template,
        'Previews' => $application->previews()->reorder('id')->get()->map(fn (ApplicationPreview $preview) => [
            'ID' => $preview->id,
            'PullRequestID' => $preview->pull_request_id,
            'FQDN' => $preview->fqdn,
            'DomainPortOverrides' => $preview->domain_port_overrides,
            'ComposeDomains' => $preview->docker_compose_domains,
            'KeepsProductionValue' => (bool) $preview->keeps_production_values,
        ])->all(),
        'Databases' => $application->databases()->orderBy('id')->get()->map(fn (ServiceDatabase $database) => [
            'ID' => $database->id,
            'Name' => $database->name,
            'Image' => $database->getRawOriginal('image'),
            'CustomType' => $database->custom_type,
            'IsRemoved' => (bool) $database->is_removed_from_compose,
        ])->all(),
        'Settings' => [
            'ForceHTTPS' => (bool) $settings->is_force_https_enabled,
            'PermanentRedirect' => (bool) $settings->is_permanent_redirect_enabled,
            'Gzip' => (bool) $settings->is_gzip_enabled,
            'StripPrefix' => (bool) $settings->is_stripprefix_enabled,
            'LogDrain' => (bool) $settings->is_log_drain_enabled,
            'ConnectToDockerNetwork' => (bool) $settings->connect_to_docker_network,
            'ConsistentContainerName' => (bool) $settings->is_consistent_container_name_enabled,
            'CustomInternalName' => $settings->custom_internal_name ?? '',
            'CustomContainerNamePrefix' => $settings->custom_container_name_prefix ?? '',
            'ProductionValuesInPreviews' => $settings->use_production_values_in_previews !== false,
            'PublicPreviews' => $settings->hasPublicPrDeployments(),
            'RawComposeDeployment' => (bool) $settings->is_raw_compose_deployment_enabled,
            'CertificateResolver' => $settings->traefik_certificate_resolver,
        ],
    ];
}

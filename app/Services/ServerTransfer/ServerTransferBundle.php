<?php

namespace App\Services\ServerTransfer;

use App\Enums\BackupStorageType;
use App\Helpers\SslHelper;
use App\Models\ApplicationSetting;
use App\Rules\SafeWebhookUrl;
use App\Rules\ValidS3BucketName;
use App\Support\ValidationPatterns;
use Closure;
use Illuminate\Support\Arr;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Throwable;

class ServerTransferBundle
{
    /**
     * Increase this when an older instance would lose an access limit or data that it does not know.
     * Version 2 adds the environment access of integration tokens.
     */
    public const SCHEMA_VERSION = 2;

    /**
     * The oldest version that the importer still reads. Version 1 comes from instances where every
     * integration token has access to all environments.
     */
    public const OLDEST_SUPPORTED_SCHEMA_VERSION = 1;

    /**
     * Every `uuid`, `*_uuid`, and `*_uuids` value in a bundle. Coolify ids are random lowercase
     * letters and digits (new_public_id) or RFC 4122 UUIDs. The ids go into file paths and local
     * shell commands (SSH key file, SSH mux socket, project icon directory).
     */
    public const ID_PATTERN = '/\A[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}\z/';

    /**
     * The most items a bundle can have for each list key, summed over the whole bundle.
     *
     * @var array<string, int>
     */
    public const MAX_ITEMS = [
        'projects' => 1000,
        'environments' => 5000,
        'applications' => 5000,
        'databases' => 5000,
        'services' => 2000,
        'previews' => 10000,
        'environment_variables' => 50000,
        'environment_variables_preview' => 50000,
        'shared_environment_variables' => 20000,
        'persistent_storages' => 20000,
        'file_storages' => 20000,
        'scheduled_tasks' => 10000,
        'scheduled_backups' => 10000,
        'volume_backups' => 10000,
        'tags' => 20000,
        'resource_links' => 10000,
        'destinations' => 1000,
        'private_keys' => 1000,
        'github_apps' => 1000,
        'gitlab_apps' => 1000,
        'gitea_apps' => 1000,
        's3_storages' => 1000,
        'cloud_provider_tokens' => 1000,
        'integration_tokens' => 1000,
        'dns_zones' => 1000,
        'managed_dns_records' => 10000,
        'ssl_certificates' => 10000,
        'image_scan_policies' => 10000,
        'image_scan_ignores' => 20000,
        'warnings' => 1000,
        'post_transfer_checklist' => 1000,
    ];

    public static function supportsSchemaVersion(int $version): bool
    {
        return $version >= self::OLDEST_SUPPORTED_SCHEMA_VERSION && $version <= self::SCHEMA_VERSION;
    }

    /**
     * @param  array<string, mixed>  $payload
     */
    public static function wrap(array $payload): array
    {
        return array_merge([
            'schema_version' => self::SCHEMA_VERSION,
            'coolify_version' => config('constants.coolify.version'),
            'exported_at' => now()->toIso8601String(),
            'export_id' => new_public_id(),
        ], $payload);
    }

    /**
     * @param  array<string, mixed>  $bundle
     * @return array{valid: bool, errors: list<string>, warnings: list<string>}
     */
    public static function validate(array $bundle): array
    {
        $errors = [];
        $warnings = [];

        if (! isset($bundle['schema_version'])) {
            $errors[] = 'Missing schema_version.';
        } elseif (! self::supportsSchemaVersion((int) $bundle['schema_version'])) {
            $errors[] = 'Unsupported schema_version '.$bundle['schema_version'].'. Expected '.self::OLDEST_SUPPORTED_SCHEMA_VERSION.' to '.self::SCHEMA_VERSION.'.';
        }

        $bundleVersion = data_get($bundle, 'coolify_version');
        $instanceVersion = (string) config('constants.coolify.version');
        if (! is_string($bundleVersion) || $bundleVersion === '') {
            $errors[] = 'Missing coolify_version. Export the server again with Coolify '.$instanceVersion.' or newer.';
        } elseif (version_compare($bundleVersion, $instanceVersion, '>')) {
            $errors[] = "This bundle was exported from Coolify {$bundleVersion}. Upgrade this instance (Coolify {$instanceVersion}) to {$bundleVersion} or newer before you import it.";
        }

        if (! isset($bundle['export_id']) || ! is_string($bundle['export_id']) || $bundle['export_id'] === '') {
            $errors[] = 'Missing export_id.';
        }

        if (! isset($bundle['server']) || ! is_array($bundle['server'])) {
            $errors[] = 'Missing server payload.';
        } else {
            foreach (['uuid', 'name', 'ip', 'port', 'user'] as $field) {
                if (! array_key_exists($field, $bundle['server'])) {
                    $errors[] = "Missing server.{$field}.";
                }
            }
        }

        if (! isset($bundle['private_key']) || ! is_array($bundle['private_key'])) {
            $errors[] = 'Missing private_key payload.';
        } else {
            if (blank(data_get($bundle, 'private_key.private_key'))) {
                $errors[] = 'Missing private_key.private_key material.';
            }
        }

        if (! isset($bundle['destinations']) || ! is_array($bundle['destinations'])) {
            $errors[] = 'Missing destinations array.';
        } elseif (count($bundle['destinations']) === 0) {
            $warnings[] = 'Bundle has no destinations; a default destination will be used.';
        }

        if (! isset($bundle['projects']) || ! is_array($bundle['projects'])) {
            $errors[] = 'Missing projects array.';
        }

        $errors = array_merge($errors, self::contentErrors($bundle));

        return [
            'valid' => $errors === [],
            'errors' => $errors,
            'warnings' => $warnings,
        ];
    }

    /**
     * @param  array<string, mixed>  $bundle
     */
    public static function assertValid(array $bundle): void
    {
        $result = self::validate($bundle);
        if (! $result['valid']) {
            throw ValidationException::withMessages([
                'bundle' => $result['errors'],
            ]);
        }
    }

    /**
     * Checks the values of a bundle before the import writes anything. A bundle comes from the
     * API, so each value gets the validation that the normal API applies to it.
     *
     * @param  array<string, mixed>  $bundle
     * @return list<string>
     */
    public static function contentErrors(array $bundle): array
    {
        $errors = [];
        $counts = [];
        self::walk($bundle, '', $errors, $counts);

        foreach ($counts as $key => $count) {
            if ($count > self::MAX_ITEMS[$key]) {
                $errors[] = "The bundle has {$count} {$key}. A bundle can have at most ".self::MAX_ITEMS[$key]." {$key}.";
            }
        }

        // Stop before the field checks: a bundle with a bad id or too many items is not imported.
        if ($errors !== []) {
            return $errors;
        }

        // Coolify writes an md5 hash here, and the proxy save puts it into shell commands.
        self::check($errors, 'server.proxy.last_saved_settings', data_get($bundle, 'server.proxy.last_saved_settings'), ['nullable', 'string', 'regex:/\A[0-9a-f]{32}\z/']);
        // Line breaks would add blocks to the generated proxy configuration. Older servers may have
        // any URL here, so the check is only for control characters.
        self::check($errors, 'server.proxy.redirect_url', data_get($bundle, 'server.proxy.redirect_url'), ['nullable', 'string', 'not_regex:/[\x00-\x1F\x7F]/']);
        self::check($errors, 'server.detected_traefik_version', data_get($bundle, 'server.detected_traefik_version'), ['nullable', 'string', 'max:255', 'regex:/\A[A-Za-z0-9.+_-]+\z/']);

        foreach (self::items(data_get($bundle, 'destinations')) as $i => $destination) {
            self::check($errors, "destinations.{$i}.network", $destination['network'] ?? null, ['nullable', 'string', 'max:255', 'regex:'.ValidationPatterns::DOCKER_NETWORK_PATTERN]);
        }

        // Only http and https URLs, as for a git source made with the API. The import does not resolve the host:
        // the target may not reach the git host yet, and SafeExternalUrl checks the host on every request.
        $gitSourceUrl = function (string $attribute, mixed $value, Closure $fail): void {
            if (is_string($value) && ! isValidDomainUrl($value)) {
                $fail('The :attribute must use the http or https scheme.');
            }
        };
        foreach (['github_apps', 'gitlab_apps', 'gitea_apps'] as $key) {
            foreach (self::items(data_get($bundle, $key)) as $i => $source) {
                foreach (['html_url', 'api_url'] as $field) {
                    self::check($errors, "{$key}.{$i}.{$field}", $source[$field] ?? null, ['nullable', 'string', 'url', $gitSourceUrl]);
                }
            }
        }

        // Coolify connects to a backup storage from this instance, so the endpoint gets the same check as a storage
        // made with the API: no local or private address, unless the instance allows it.
        foreach (self::items(data_get($bundle, 's3_storages')) as $i => $storage) {
            $type = BackupStorageType::tryFrom((string) ($storage['type'] ?? '')) ?? BackupStorageType::S3;
            $rules = ['endpoint' => ['required', 'string', 'max:255', new SafeWebhookUrl(schemes: $type->endpointSchemes())]];
            if ($type === BackupStorageType::S3) {
                $rules['bucket'] = ['required', new ValidS3BucketName];
            }
            // SafeWebhookUrl names the field in some messages without the :attribute placeholder, so the path is a prefix.
            foreach (Validator::make($storage, $rules)->errors()->all() as $message) {
                $errors[] = "s3_storages.{$i}: {$message}";
            }
        }

        foreach (self::items(data_get($bundle, 'ssl_certificates')) as $i => $certificate) {
            foreach (['ssl_certificate', 'ssl_private_key'] as $field) {
                if (SslHelper::isFilePath($certificate[$field] ?? null)) {
                    $errors[] = "The ssl_certificates.{$i}.{$field} must be PEM content, not a file path.";
                }
            }
            self::checkPath($errors, "ssl_certificates.{$i}.configuration_dir", $certificate['configuration_dir'] ?? null);
            self::checkPath($errors, "ssl_certificates.{$i}.mount_path", $certificate['mount_path'] ?? null);
            // Coolify makes the certificate again from these names, so they must be plain host names or IPs.
            $commonName = $certificate['common_name'] ?? null;
            if ($commonName !== null && $commonName !== '' && ! SslHelper::isValidCommonName($commonName)) {
                $errors[] = "The ssl_certificates.{$i}.common_name is not a valid certificate name.";
            } elseif (is_string($commonName) && $commonName !== '' && ! ($certificate['is_ca_certificate'] ?? false) && ! SslHelper::isValidSubjectAlternativeName('DNS:'.$commonName)) {
                // A server certificate also gets its common name as a DNS name.
                $errors[] = "The ssl_certificates.{$i}.common_name must be a valid DNS name for a server certificate.";
            }
            $alternativeNames = $certificate['subject_alternative_names'] ?? null;
            if ($alternativeNames !== null && ! (is_array($alternativeNames) && array_is_list($alternativeNames))) {
                $errors[] = "The ssl_certificates.{$i}.subject_alternative_names must be a list.";
            } else {
                foreach ((array) $alternativeNames as $n => $name) {
                    if (! SslHelper::isValidSubjectAlternativeName($name)) {
                        $errors[] = "The ssl_certificates.{$i}.subject_alternative_names.{$n} is not a valid subject alternative name.";
                    }
                }
            }
        }

        foreach (self::items(data_get($bundle, 'volume_backups')) as $i => $backup) {
            self::checkCron($errors, "volume_backups.{$i}.frequency", $backup['frequency'] ?? null);
        }

        // The scheduler evaluates these on every run for every server, so a value that it cannot evaluate stops it.
        foreach (['docker_cleanup_frequency', 'server_disk_usage_check_frequency', 'patch_check_frequency'] as $field) {
            self::checkCron($errors, "server.settings.{$field}", data_get($bundle, "server.settings.{$field}"));
        }

        // Coolify hashes the basic auth password with these costs itself, so they get the limits of the API.
        $hashCostRules = Arr::only(sharedDataApplications(), ['http_basic_auth_bcrypt_cost', 'http_basic_auth_argon2id_memory_cost', 'http_basic_auth_argon2id_time_cost']);

        foreach (self::items(data_get($bundle, 'projects')) as $p => $project) {
            foreach (self::items($project['environments'] ?? null) as $e => $environment) {
                $at = "projects.{$p}.environments.{$e}";

                foreach (self::items($environment['applications'] ?? null) as $a => $application) {
                    self::checkCompose($errors, "{$at}.applications.{$a}", $application);
                    self::checkApplicationValues($errors, "{$at}.applications.{$a}", $application);
                    self::checkDomains($errors, "{$at}.applications.{$a}.fqdn", data_get($application, 'attributes.fqdn'));
                    self::checkComposeDomains($errors, "{$at}.applications.{$a}.docker_compose_domains", data_get($application, 'attributes.docker_compose_domains'));
                    self::checkStorages($errors, "{$at}.applications.{$a}", $application);
                    self::checkScheduledTasks($errors, "{$at}.applications.{$a}", $application);
                    foreach ($hashCostRules as $field => $rules) {
                        self::check($errors, "{$at}.applications.{$a}.attributes.{$field}", data_get($application, "attributes.{$field}"), ['nullable', ...explode('|', $rules)]);
                    }
                    foreach (self::items($application['previews'] ?? null) as $r => $preview) {
                        self::checkDomains($errors, "{$at}.applications.{$a}.previews.{$r}.fqdn", $preview['fqdn'] ?? null);
                        self::checkComposeDomains($errors, "{$at}.applications.{$a}.previews.{$r}.docker_compose_domains", $preview['docker_compose_domains'] ?? null);
                        self::checkStorages($errors, "{$at}.applications.{$a}.previews.{$r}", $preview);
                    }
                    foreach (self::items($application['databases'] ?? null) as $d => $applicationDatabase) {
                        self::checkServiceName($errors, "{$at}.applications.{$a}.databases.{$d}.name", $applicationDatabase);
                        self::checkStorages($errors, "{$at}.applications.{$a}.databases.{$d}", $applicationDatabase);
                        self::checkScheduledBackups($errors, "{$at}.applications.{$a}.databases.{$d}", $applicationDatabase);
                    }
                }

                foreach (self::items($environment['databases'] ?? null) as $d => $database) {
                    $options = data_get($database, 'attributes.custom_docker_run_options');
                    $optionErrors = [];
                    self::check($optionErrors, "{$at}.databases.{$d}.attributes.custom_docker_run_options", $options, ValidationPatterns::shellSafeCommandRules(2000));
                    foreach ($optionErrors as $message) {
                        $errors[] = $message.' Change it on the source instance, then export the server again.';
                    }
                    self::checkDatabasePorts($errors, "{$at}.databases.{$d}", (array) ($database['attributes'] ?? []));
                    self::checkStorages($errors, "{$at}.databases.{$d}", $database);
                    self::checkScheduledBackups($errors, "{$at}.databases.{$d}", $database);
                }

                foreach (self::items($environment['services'] ?? null) as $s => $service) {
                    self::checkCompose($errors, "{$at}.services.{$s}", $service);
                    self::checkScheduledTasks($errors, "{$at}.services.{$s}", $service);
                    foreach (self::items($service['applications'] ?? null) as $a => $serviceApplication) {
                        self::checkServiceName($errors, "{$at}.services.{$s}.applications.{$a}.name", $serviceApplication);
                        self::checkDomains($errors, "{$at}.services.{$s}.applications.{$a}.fqdn", data_get($serviceApplication, 'attributes.fqdn', $serviceApplication['fqdn'] ?? null));
                        self::checkStorages($errors, "{$at}.services.{$s}.applications.{$a}", $serviceApplication);
                    }
                    foreach (self::items($service['databases'] ?? null) as $d => $serviceDatabase) {
                        self::checkServiceName($errors, "{$at}.services.{$s}.databases.{$d}.name", $serviceDatabase);
                        self::checkStorages($errors, "{$at}.services.{$s}.databases.{$d}", $serviceDatabase);
                        self::checkScheduledBackups($errors, "{$at}.services.{$s}.databases.{$d}", $serviceDatabase);
                    }
                }
            }
        }

        return $errors;
    }

    /**
     * Checks every id in the bundle and counts the items of every list key in MAX_ITEMS.
     *
     * @param  list<string>  $errors
     * @param  array<string, int>  $counts
     */
    private static function walk(array $node, string $path, array &$errors, array &$counts): void
    {
        foreach ($node as $key => $value) {
            $at = $path === '' ? (string) $key : "{$path}.{$key}";

            if (is_string($key)) {
                if ($key === 'uuid' || str_ends_with($key, '_uuid')) {
                    self::checkId($errors, $at, $value);
                } elseif (str_ends_with($key, '_uuids')) {
                    foreach (is_array($value) ? $value : [$value] as $i => $id) {
                        self::checkId($errors, "{$at}.{$i}", $id);
                    }

                    continue;
                }

                if (isset(self::MAX_ITEMS[$key]) && is_array($value)) {
                    $counts[$key] = ($counts[$key] ?? 0) + (array_is_list($value)
                        ? count($value)
                        : array_sum(array_map(fn ($list) => is_array($list) ? count($list) : 0, $value)));
                }
            }

            if (is_array($value)) {
                self::walk($value, $at, $errors, $counts);
            }
        }
    }

    /**
     * @param  list<string>  $errors
     */
    private static function checkId(array &$errors, string $at, mixed $value): void
    {
        if ($value === null || $value === '') {
            return;
        }

        if (! is_string($value) || preg_match(self::ID_PATTERN, $value) !== 1) {
            $errors[] = "{$at} is not a valid id. An id may only contain letters, digits, hyphens, and underscores (at most 64 characters).";
        }
    }

    /**
     * @return array<int|string, array<string, mixed>>
     */
    private static function items(mixed $value): array
    {
        return is_array($value) ? array_filter($value, 'is_array') : [];
    }

    /**
     * @param  list<string>  $errors
     * @param  array<int, mixed>  $rules
     */
    private static function check(array &$errors, string $at, mixed $value, array $rules): void
    {
        $validator = Validator::make(['value' => $value], ['value' => $rules], [], ['value' => $at]);
        foreach ($validator->errors()->all() as $message) {
            $errors[] = $message;
        }
    }

    /**
     * The name of a service application or database starts its container name, which Coolify writes into
     * Compose files, commands, and proxy configurations. The importer takes the flat name when the attributes have none.
     *
     * @param  list<string>  $errors
     * @param  array<string, mixed>  $item
     */
    private static function checkServiceName(array &$errors, string $at, array $item): void
    {
        $name = data_get($item, 'attributes.name') ?: ($item['name'] ?? null);
        self::check($errors, $at, $name, ['nullable', 'string', 'max:255', 'regex:'.ValidationPatterns::CONTAINER_NAME_PATTERN]);
    }

    /**
     * The same check as a Compose file that a user saves or that Coolify reads from a repository.
     *
     * @param  list<string>  $errors
     * @param  array<string, mixed>  $resource
     */
    private static function checkCompose(array &$errors, string $at, array $resource): void
    {
        foreach (['docker_compose_raw', 'docker_compose'] as $field) {
            $compose = data_get($resource, "attributes.{$field}");
            if ($compose === null || $compose === '') {
                continue;
            }
            if (! is_string($compose)) {
                $errors[] = "{$at}.attributes.{$field} must be a string.";

                continue;
            }

            try {
                validateDockerComposeForInjection($compose);
            } catch (Throwable $e) {
                $errors[] = "{$at}.attributes.{$field}: {$e->getMessage()}";
            }
        }
    }

    /**
     * Checks the application values that Coolify writes into commands with the rules of the application API.
     * The install, build, and start commands are not checked: applications from before that rule still have
     * other commands, and Coolify escapes them.
     *
     * @param  list<string>  $errors
     * @param  array<string, mixed>  $application
     */
    private static function checkApplicationValues(array &$errors, string $at, array $application): void
    {
        $apiRules = sharedDataApplications();
        foreach ([
            'git_branch', 'git_commit_sha', 'docker_registry_image_name', 'docker_registry_image_tag',
            'dockerfile_location', 'dockerfile_target_build', 'docker_compose_location',
            'docker_compose_custom_start_command', 'docker_compose_custom_build_command', 'custom_docker_run_options',
            'pre_deployment_command_container', 'post_deployment_command_container',
        ] as $field) {
            self::check($errors, "{$at}.attributes.{$field}", data_get($application, "attributes.{$field}"), ['bail', 'nullable', ...$apiRules[$field]]);
        }

        foreach (['base_directory', 'publish_directory'] as $field) {
            $directory = data_get($application, "attributes.{$field}");
            // Older applications can have a directory without the leading slash.
            self::check($errors, "{$at}.attributes.{$field}", is_string($directory) ? '/'.ltrim($directory, '/') : $directory, ['bail', ...$apiRules[$field]]);
        }

        foreach ([
            'custom_internal_name' => ValidationPatterns::containerNameRules(),
            'custom_container_name_prefix' => ValidationPatterns::containerNameRules(ApplicationSetting::MAX_CONTAINER_NAME_PREFIX_LENGTH),
        ] as $field => $rules) {
            self::check($errors, "{$at}.settings.{$field}", data_get($application, "settings.{$field}"), ['bail', 'nullable', ...$rules]);
        }

        foreach (self::items($application['previews'] ?? null) as $i => $preview) {
            self::check($errors, "{$at}.previews.{$i}.docker_registry_image_tag", $preview['docker_registry_image_tag'] ?? null, ['bail', ...$apiRules['docker_registry_image_tag']]);
        }
    }

    /**
     * @param  list<string>  $errors
     */
    private static function checkDomains(array &$errors, string $at, mixed $value): void
    {
        foreach (ValidationPatterns::validateApplicationDomains($value) as $message) {
            $errors[] = "{$at}: {$message}";
        }
    }

    /**
     * @param  list<string>  $errors
     */
    private static function checkComposeDomains(array &$errors, string $at, mixed $value): void
    {
        if (is_string($value)) {
            $value = json_decode($value, true);
        }
        if (! is_array($value)) {
            return;
        }

        foreach ($value as $service => $config) {
            self::checkDomains($errors, "{$at}.{$service}.domain", data_get($config, 'domain'));
        }
    }

    /**
     * @param  list<string>  $errors
     */
    private static function checkPath(array &$errors, string $at, mixed $value): void
    {
        if ($value === null || $value === '') {
            return;
        }
        if (! is_string($value)) {
            $errors[] = "{$at} must be a string.";

            return;
        }

        try {
            validateShellSafePath($value, $at);
        } catch (Throwable $e) {
            $errors[] = $e->getMessage();
        }
    }

    /**
     * @param  list<string>  $errors
     */
    private static function checkCron(array &$errors, string $at, mixed $value): void
    {
        if ($value === null) {
            return;
        }

        try {
            $valid = is_string($value) && validate_cron_expression($value);
        } catch (Throwable) {
            $valid = false;
        }
        if (! $valid) {
            $errors[] = "{$at} is not a valid cron expression or frequency.";
        }
    }

    /**
     * @param  list<string>  $errors
     * @param  array<string, mixed>  $resource
     */
    private static function checkStorages(array &$errors, string $at, array $resource): void
    {
        foreach (self::items($resource['persistent_storages'] ?? null) as $i => $volume) {
            self::checkPath($errors, "{$at}.persistent_storages.{$i}.mount_path", $volume['mount_path'] ?? null);
            self::checkPath($errors, "{$at}.persistent_storages.{$i}.host_path", $volume['host_path'] ?? null);
        }
        foreach (self::items($resource['file_storages'] ?? null) as $i => $storage) {
            self::checkPath($errors, "{$at}.file_storages.{$i}.fs_path", $storage['fs_path'] ?? null);
            self::checkPath($errors, "{$at}.file_storages.{$i}.mount_path", $storage['mount_path'] ?? null);
        }
    }

    /**
     * The same checks as the scheduled task API.
     *
     * @param  list<string>  $errors
     * @param  array<string, mixed>  $resource
     */
    private static function checkScheduledTasks(array &$errors, string $at, array $resource): void
    {
        foreach (self::items($resource['scheduled_tasks'] ?? null) as $i => $task) {
            self::check($errors, "{$at}.scheduled_tasks.{$i}.command", $task['command'] ?? null, ['required', 'string']);
            self::check($errors, "{$at}.scheduled_tasks.{$i}.container", $task['container'] ?? null, ['nullable', ...ValidationPatterns::containerNameRules()]);
            self::checkCron($errors, "{$at}.scheduled_tasks.{$i}.frequency", $task['frequency'] ?? '');
            self::check($errors, "{$at}.scheduled_tasks.{$i}.disabled_reason", $task['disabled_reason'] ?? null, ['nullable', 'string', 'max:1000']);
        }
    }

    /**
     * @param  list<string>  $errors
     * @param  array<string, mixed>  $database
     */
    private static function checkScheduledBackups(array &$errors, string $at, array $database): void
    {
        foreach (self::items($database['scheduled_backups'] ?? null) as $i => $backup) {
            self::checkCron($errors, "{$at}.scheduled_backups.{$i}.frequency", $backup['frequency'] ?? null);
            self::checkPath($errors, "{$at}.scheduled_backups.{$i}.databases_to_backup", $backup['databases_to_backup'] ?? null);
        }
    }

    /**
     * Checks the port values of a database. Older databases were saved before the UI checked them
     * (March 2026), so this accepts any public port in 1-65535, spaces around mappings, empty entries,
     * and container-only ports. It refuses values that are not ports, because they reach the compose file.
     *
     * @param  list<string>  $errors
     * @param  array<string, mixed>  $attributes
     */
    private static function checkDatabasePorts(array &$errors, string $at, array $attributes): void
    {
        if (array_key_exists('public_port', $attributes)) {
            self::check($errors, "{$at}.public_port", $attributes['public_port'], ['nullable', 'integer', 'between:1,65535']);
        }

        if (! array_key_exists('ports_mappings', $attributes) || $attributes['ports_mappings'] === null) {
            return;
        }
        $mappings = $attributes['ports_mappings'];
        if (! is_string($mappings)) {
            $errors[] = "{$at}.ports_mappings must be a string.";

            return;
        }
        foreach (explode(',', $mappings) as $mapping) {
            $mapping = trim($mapping, " \t");
            if ($mapping === '' || preg_match('/^\d+(?:-\d+)?(?:\/(?:tcp|udp|sctp))?$/', $mapping) === 1 || preg_match(ValidationPatterns::PORT_MAPPINGS_PATTERN, $mapping) === 1) {
                continue;
            }
            $errors[] = "{$at}.ports_mappings must be a comma-separated list of port mappings (e.g. 5432:5432,127.0.0.1:8080:80/udp).";

            return;
        }
    }
}

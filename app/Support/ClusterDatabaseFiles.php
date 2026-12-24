<?php

namespace App\Support;

use App\Actions\Node\DispatchWorkloadDeployment;
use App\Actions\Node\UpdateNodeWorkloadFiles;
use App\Enums\NodeDatabaseType;
use App\Models\NodeWorkload;
use App\Models\User;
use Illuminate\Support\Facades\Gate;
use Illuminate\Validation\ValidationException;
use RuntimeException;

/**
 * The custom configuration and the init scripts of a cluster database on its General page, for both UIs: Livewire
 * Project\ClusterApplication\DatabaseConfiguration and Sections\ClusterDatabaseGeneralSection (Svelte).
 *
 * They can hold credentials, so only a user with the Read secrets level sees and saves them. Each init script is addressed
 * by the hash of its saved file name, never by its position. A save throws a ValidationException with the name of the form
 * field, and answers the text of the success toast.
 */
final class ClusterDatabaseFiles
{
    /**
     * @return array{databaseConfig: string, initScripts: array<string, array{filename: string, content: string}>}
     */
    public static function values(NodeWorkload $workload, ?User $user): array
    {
        if ($user?->can('viewSensitive', $workload) !== true) {
            return ['databaseConfig' => '', 'initScripts' => []];
        }

        return [
            'databaseConfig' => (string) $workload->database_config,
            'initScripts' => collect($workload->database_init_scripts ?? [])
                ->mapWithKeys(fn (array $script): array => [self::key($script['filename']) => $script])
                ->all(),
        ];
    }

    /**
     * @return array{type: NodeDatabaseType, configPath: ?string, configHelper: string, supported: bool, canViewContent: bool}
     */
    public static function viewData(NodeWorkload $workload, ?User $user): array
    {
        $type = $workload->database_type;

        return [
            'type' => $type,
            'configPath' => $type->configPath(),
            'configHelper' => "Mounted at {$type->configPath()}. ".match ($type) {
                NodeDatabaseType::POSTGRESQL => "PostgreSQL starts with -c config_file, so the file replaces the default configuration. Keep listen_addresses = '*'.",
                NodeDatabaseType::MONGODB => 'MongoDB starts with --config.',
                NodeDatabaseType::REDIS, NodeDatabaseType::KEYDB => 'The server reads the file first. Coolify still sets the password and no longer forces appendonly yes.',
                default => 'The server reads it with its other configuration files.',
            }.' Redeploy the database to apply a change. At most 1 MiB.',
            'supported' => ClusterGeneral::everyNodeSupports($workload, DispatchWorkloadDeployment::FILES_CAPABILITY),
            'canViewContent' => $user?->can('viewSensitive', $workload) === true,
        ];
    }

    public static function saveConfig(NodeWorkload $workload, string $config, User $user): string
    {
        Gate::forUser($user)->authorize('viewSensitive', $workload);
        self::store($workload, ['database_config' => $config], 'databaseConfig', $user);

        return 'Configuration saved. Redeploy the database to apply it.';
    }

    public static function addInitScript(NodeWorkload $workload, string $filename, string $content, User $user): string
    {
        Gate::forUser($user)->authorize('viewSensitive', $workload);
        $scripts = [...self::savedScripts($workload), ['filename' => trim($filename), 'content' => $content]];
        self::store($workload, ['database_init_scripts' => $scripts], 'newScriptFilename', $user);

        return 'Init script added. It runs when PostgreSQL creates a new data directory.';
    }

    public static function saveInitScript(NodeWorkload $workload, string $key, string $filename, string $content, User $user): string
    {
        Gate::forUser($user)->authorize('viewSensitive', $workload);
        $saved = self::savedScripts($workload);
        if (! collect($saved)->contains(fn (array $script): bool => self::key($script['filename']) === $key)) {
            throw new RuntimeException('This init script does not exist anymore. Reload the page.');
        }
        $scripts = array_map(fn (array $script): array => self::key($script['filename']) === $key
            ? ['filename' => trim($filename), 'content' => $content]
            : $script, $saved);
        self::store($workload, ['database_init_scripts' => $scripts], "initScripts.{$key}.filename", $user);

        return 'Init script saved.';
    }

    public static function removeInitScript(NodeWorkload $workload, string $key, User $user): string
    {
        $scripts = array_values(array_filter(self::savedScripts($workload), fn (array $script): bool => self::key($script['filename']) !== $key));
        self::store($workload, ['database_init_scripts' => $scripts], 'newScriptFilename', $user);

        return 'Init script removed.';
    }

    /**
     * UpdateNodeWorkloadFiles authorizes `update`.
     *
     * @param  array<string, mixed>  $input
     */
    private static function store(NodeWorkload $workload, array $input, string $errorField, User $user): void
    {
        try {
            UpdateNodeWorkloadFiles::run($workload, $input, $user);
        } catch (ValidationException $exception) {
            throw ValidationException::withMessages([$errorField => collect($exception->errors())->flatten()->first()]);
        }
    }

    /** @return list<array{filename: string, content: string}> */
    private static function savedScripts(NodeWorkload $workload): array
    {
        return $workload->fresh()?->database_init_scripts ?? [];
    }

    private static function key(string $filename): string
    {
        return md5($filename);
    }
}

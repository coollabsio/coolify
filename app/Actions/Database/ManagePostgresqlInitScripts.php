<?php

namespace App\Actions\Database;

use App\Models\Server;
use App\Models\StandalonePostgresql;
use Exception;

/**
 * The initialization scripts of a PostgreSQL database (Livewire Postgresql\General and InitScript, and the Svelte
 * database General section). Each method returns the new list of scripts; the caller stores it in init_scripts.
 * A rename or a delete removes the old file from docker-entrypoint-initdb.d on the server.
 *
 * Every failure throws an Exception whose message is shown to the user as an error toast.
 */
class ManagePostgresqlInitScripts
{
    /**
     * Livewire General::save_init_script(): updates (or renames) the script that had $originalFilename.
     *
     * @param  array<int, array<string, mixed>>|null  $scripts
     * @param  array<string, mixed>  $script
     * @return list<array<string, mixed>>
     *
     * @throws Exception
     */
    public static function save(StandalonePostgresql $database, Server $server, ?array $scripts, array $script, string $originalFilename): array
    {
        $initScripts = collect($scripts ?? []);

        $existingScript = $initScripts->firstWhere('filename', $script['filename']);
        $oldScript = $initScripts->firstWhere('filename', $originalFilename);

        if ($existingScript && $script['filename'] !== $originalFilename) {
            throw new Exception('A script with this filename already exists.');
        }

        $configuration_dir = database_configuration_dir().'/'.$database->uuid;

        // Only an unchanged filename of an existing script skips validation, so legacy rows stay editable.
        if (! $oldScript || $oldScript['filename'] !== $script['filename']) {
            validateFilenameSafe((string) data_get($script, 'filename'), 'init script filename');
        }

        if ($oldScript && $oldScript['filename'] !== $script['filename']) {
            // Old filename may be a legacy value written before this validation existed.
            // basename() scopes the rm to the initdb.d directory; escapeshellarg() contains
            // any remaining shell-metachars. No validator — don't block cleanup of legacy rows.
            $old_filename = basename($oldScript['filename']);
            $old_file_path = "$configuration_dir/docker-entrypoint-initdb.d/{$old_filename}";
            $escapedOldPath = escapeshellarg($old_file_path);
            instant_remote_process(["rm -f {$escapedOldPath}"], $server);
        }

        $index = $initScripts->search(fn ($item) => $item['filename'] === $originalFilename);

        if ($index !== false) {
            $script['index'] = $oldScript['index'];
            $initScripts[$index] = $script;
        } else {
            $initScripts->push($script);
        }

        return self::reindex($initScripts->all());
    }

    /**
     * Livewire General::delete_init_script(): null when no script has that filename (nothing changes).
     *
     * @param  array<int, array<string, mixed>>|null  $scripts
     * @return list<array<string, mixed>>|null
     *
     * @throws Exception
     */
    public static function delete(StandalonePostgresql $database, Server $server, ?array $scripts, string $filename): ?array
    {
        $collection = collect($scripts);
        if (! $collection->firstWhere('filename', $filename)) {
            return null;
        }

        // Allow deletion of legacy rows with unsafe filenames so operators can clean up.
        // basename() scopes the rm to the initdb.d directory; escapeshellarg() keeps the
        // shell invocation safe regardless of the stored value.
        $file_path = database_configuration_dir().'/'.$database->uuid.'/docker-entrypoint-initdb.d/'.basename($filename);
        instant_remote_process(['rm -f '.escapeshellarg($file_path)], $server);

        return self::reindex($collection->filter(fn ($s) => $s['filename'] !== $filename)->all());
    }

    /**
     * Livewire General::save_new_init_script() after its required-field validation.
     *
     * @param  array<int, array<string, mixed>>|null  $scripts
     * @return list<array<string, mixed>>
     *
     * @throws Exception
     */
    public static function add(?array $scripts, string $filename, string $content): array
    {
        // Validate filename to prevent path traversal and command injection
        validateFilenameSafe($filename, 'init script filename');

        if (collect($scripts)->firstWhere('filename', $filename)) {
            throw new Exception('Filename already exists.');
        }
        $scripts ??= [];

        return array_merge($scripts, [
            [
                'index' => count($scripts),
                'filename' => $filename,
                'content' => $content,
            ],
        ]);
    }

    /**
     * @param  array<int, array<string, mixed>>  $scripts
     * @return list<array<string, mixed>>
     */
    private static function reindex(array $scripts): array
    {
        return collect($scripts)->values()
            ->map(function ($item, $index) {
                $item['index'] = $index;

                return $item;
            })
            ->all();
    }
}

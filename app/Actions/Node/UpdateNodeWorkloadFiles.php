<?php

namespace App\Actions\Node;

use App\Models\NodeWorkload;
use App\Models\User;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the file mounts of a cluster application or database, and the v4 custom configuration and
 * init scripts of a cluster database. Sentinel writes them on the host and bind-mounts each file
 * (workload.files.v1). Host paths and directories are never mounted (decision 0007). The checks
 * mirror Sentinel, so a deploy does not fail on a file that Coolify saved. The next deploy applies them.
 */
class UpdateNodeWorkloadFiles
{
    use AsAction;

    public const KEYS = ['file_mounts', 'database_config', 'database_init_scripts'];

    /** The limits of Sentinel for all files of one container, the Compose files of a stack service included. */
    public const MAX_FILES = 64;

    public const MAX_FILE_BYTES = 1024 * 1024;

    public const MAX_TOTAL_BYTES = 4 * 1024 * 1024;

    /** Sentinel refuses a file at or below these paths. */
    private const FORBIDDEN_PREFIXES = ['/proc', '/sys', '/dev', '/run/secrets'];

    /**
     * @param  array{file_mounts?: list<array{path: string, content: string, mode?: string}>, database_config?: ?string, database_init_scripts?: list<array{filename: string, content: string}>}  $input
     *
     * @throws ValidationException With the key of KEYS that failed.
     */
    public function handle(NodeWorkload $workload, array $input, User $user): NodeWorkload
    {
        Gate::forUser($user)->authorize('update', $workload);
        $input = collect($input)->only(self::KEYS)->all();
        Validator::make($input, [
            'file_mounts' => ['sometimes', 'array', 'list'],
            'file_mounts.*' => ['array:path,content,mode'],
            'file_mounts.*.path' => ['required', 'string', 'max:4096'],
            'file_mounts.*.content' => ['present', 'string', 'max:'.self::MAX_FILE_BYTES],
            'file_mounts.*.mode' => ['sometimes', 'nullable', 'string', 'regex:/\\A0?[0-7]{3}\\z/'],
            'database_config' => ['sometimes', 'nullable', 'string', 'max:'.self::MAX_FILE_BYTES],
            'database_init_scripts' => ['sometimes', 'array', 'list'],
            'database_init_scripts.*' => ['array:filename,content'],
            'database_init_scripts.*.filename' => ['required', 'string', 'regex:/\\A(?!\\.{1,2}\\z)[A-Za-z0-9_.-]{1,255}\\z/', 'distinct'],
            'database_init_scripts.*.content' => ['required', 'string', 'max:'.self::MAX_FILE_BYTES],
        ], [
            'file_mounts.*.mode.regex' => 'The mode is 3 or 4 octal digits, like 0644.',
            'database_init_scripts.*.filename.regex' => 'A file name has 1 to 255 letters, digits, _, . or -.',
            'database_init_scripts.*.filename.distinct' => 'Two init scripts have the same file name.',
        ])->validate();
        if (isset($input['file_mounts'])) {
            $input['file_mounts'] = array_map(fn (array $mount): array => [
                'path' => trim($mount['path']),
                'content' => $mount['content'],
                'mode' => filled($mount['mode'] ?? null) ? str_pad($mount['mode'], 4, '0', STR_PAD_LEFT) : '',
            ], $input['file_mounts']);
        }
        if (array_key_exists('database_config', $input) && blank($input['database_config'])) {
            $input['database_config'] = null;
        }
        if ($workload->isDatabase() && $workload->database_type->configPath() === null && filled($input['database_config'] ?? null)) {
            throw ValidationException::withMessages(['database_config' => "{$workload->database_type->label()} has no custom configuration file."]);
        }
        if (filled($input['database_init_scripts'] ?? null) && ! ($workload->isDatabase() && $workload->database_type->supportsInitScripts())) {
            throw ValidationException::withMessages(['database_init_scripts' => 'Only a PostgreSQL database runs init scripts.']);
        }

        $workload = DB::transaction(function () use ($workload, $input): NodeWorkload {
            $locked = NodeWorkload::query()->lockForUpdate()->findOrFail($workload->id);
            $locked->fill($input);
            $error = self::problem($locked);
            if ($error !== null) {
                throw ValidationException::withMessages([array_key_first($input) ?? 'file_mounts' => $error]);
            }
            $locked->save();

            return $locked;
        });

        return $workload->refresh();
    }

    /** The first reason why Sentinel would refuse the files of the workload, or null. */
    public static function problem(NodeWorkload $workload): ?string
    {
        $files = $workload->workloadFiles();
        if ($files === []) {
            return null;
        }
        $configuration = $workload->revisions()->latest('id')->first()?->configuration ?? [];
        $composeFiles = $configuration['files'] ?? [];
        $reserved = ! $workload->isDatabase() && $workload->clusterCaCertificate() !== null ? 1 : 0;
        if (count($files) + count($composeFiles) + $reserved > self::MAX_FILES) {
            return 'A container can have at most '.self::MAX_FILES.' files'.($composeFiles === [] ? '' : ', with the '.count($composeFiles).' files of the Compose file').($reserved === 0 ? '' : ' and the CA certificate of the cluster').'.';
        }
        $total = 0;
        foreach ([...$composeFiles, ...$files] as $file) {
            $total += strlen((string) base64_decode($file['content_base64'], true));
        }
        if ($total > self::MAX_TOTAL_BYTES) {
            return 'The files of a container can have at most 4 MiB together.';
        }
        $volumes = array_column($workload->volumeMounts(), 'container_path');
        $taken = array_column($composeFiles, 'path');
        foreach ($files as $file) {
            $path = $file['path'];
            $content = (string) base64_decode($file['content_base64'], true);
            if (strlen($content) > self::MAX_FILE_BYTES) {
                return "The file {$path} is larger than 1 MiB.";
            }
            if (str_contains($content, "\0")) {
                return "The file {$path} contains a null byte.";
            }
            if (! self::validPath($path)) {
                return "The path {$path} is invalid. Use an absolute path to a file without .., //, a comma, or a trailing /, and not below /proc, /sys, /dev, or /run/secrets.";
            }
            foreach ($volumes as $volume) {
                if ($path === $volume || str_starts_with($path, rtrim($volume, '/').'/') || str_starts_with($volume, $path.'/')) {
                    return "The file {$path} conflicts with the volume at {$volume}.";
                }
            }
            foreach ($taken as $other) {
                if ($path === $other || str_starts_with($path, $other.'/') || str_starts_with($other, $path.'/')) {
                    return $path === $other ? "The path {$path} is used twice." : "The file {$path} conflicts with the file {$other}.";
                }
            }
            $taken[] = $path;
        }

        return null;
    }

    /** The path rules of Sentinel for a file (crates/control/src/files.rs `valid_path`). */
    public static function validPath(string $path): bool
    {
        if (strlen($path) > 4096 || ! str_starts_with($path, '/') || $path === '/' || str_ends_with($path, '/')
            || preg_match('/[,\\p{Cc}]/u', $path) !== 0) {
            return false;
        }
        foreach (explode('/', substr($path, 1)) as $component) {
            if ($component === '' || $component === '.' || $component === '..') {
                return false;
            }
        }
        foreach (self::FORBIDDEN_PREFIXES as $prefix) {
            if ($path === $prefix || str_starts_with($path, $prefix.'/')) {
                return false;
            }
        }

        return true;
    }
}

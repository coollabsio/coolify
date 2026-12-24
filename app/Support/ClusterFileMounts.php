<?php

namespace App\Support;

use App\Actions\Node\DispatchWorkloadDeployment;
use App\Actions\Node\EditStackServiceVolumes;
use App\Actions\Node\UpdateNodeWorkloadFiles;
use App\Models\NodeCluster;
use App\Models\NodeWorkload;
use App\Models\User;
use Illuminate\Support\Facades\Gate;
use Illuminate\Validation\ValidationException;

/**
 * The file mounts of the Persistent Storage page of a cluster application, stack service, or database, for both UIs:
 * Livewire Project\ClusterApplication\FileMounts and Sections\ClusterStorageSection (Svelte). UpdateNodeWorkloadFiles
 * validates and saves them. A service of a stack also lists the `content:` files of its Compose file. On a stack
 * without Git, a new file goes into the Compose file, and EditStackServiceVolumes changes those files.
 * Each row is addressed by the hash of its source and saved path, never by its position.
 *
 * The caller authorizes `update` for each change, and also `viewSensitive` to add and save.
 */
final class ClusterFileMounts
{
    /**
     * The content is empty for a user who cannot view it.
     *
     * @return array<string, array{path: string, content: string, mode: string, compose: bool}> Keyed by key().
     */
    public static function rows(NodeWorkload $workload): array
    {
        $canViewContent = Gate::allows('viewSensitive', $workload);
        $composeFiles = collect(EditStackServiceVolumes::files($workload))
            ->mapWithKeys(fn (array $file): array => [self::key($file['path'], true) => [
                'path' => $file['path'],
                'content' => $canViewContent ? $file['content'] : '',
                'mode' => '',
                'compose' => true,
            ]]);

        return $composeFiles->merge(collect($workload->file_mounts ?? [])
            ->mapWithKeys(fn (array $mount): array => [self::key($mount['path']) => [
                'path' => $mount['path'],
                'content' => $canViewContent ? $mount['content'] : '',
                'mode' => $mount['mode'] ?? '',
                'compose' => false,
            ]]))
            ->all();
    }

    /** A service of a stack without Git: new files go into the Compose file. */
    public static function writesCompose(NodeWorkload $workload): bool
    {
        return $workload->node_stack_id !== null && $workload->stack?->hasGitSource() === false;
    }

    /**
     * What the Files tab shows next to the rows.
     *
     * @return array{supported: bool, canViewContent: bool, composeFromGit: bool}
     */
    public static function state(NodeWorkload $workload): array
    {
        $nodes = NodeCluster::query()->whereKey($workload->clusterIds())->with('nodes')->get()->flatMap->nodes;

        return [
            'supported' => $nodes->isNotEmpty() && $nodes->every(fn ($node): bool => $node->supportsCapability(DispatchWorkloadDeployment::FILES_CAPABILITY) === true),
            'canViewContent' => Gate::allows('viewSensitive', $workload),
            'composeFromGit' => $workload->node_stack_id !== null && ! self::writesCompose($workload),
        ];
    }

    /**
     * @return string The success message.
     *
     * @throws ValidationException for `path` and `content`.
     */
    public static function add(NodeWorkload $workload, string $path, string $content, string $mode, User $user): string
    {
        if (self::writesCompose($workload)) {
            self::storeInCompose($workload, fn () => EditStackServiceVolumes::saveFile($workload, null, $path, $content, $user));

            return 'File added to the Compose file. Deploy the stack to mount it.';
        }
        self::store($workload, [...self::savedMounts($workload), ['path' => $path, 'content' => $content, 'mode' => $mode]], $user);

        return 'File mount added. Redeploy to mount it.';
    }

    /**
     * @return string|null The success message, or null when the file does not exist anymore.
     *
     * @throws ValidationException for `path` and `content`.
     */
    public static function save(NodeWorkload $workload, string $key, string $path, string $content, string $mode, User $user): ?string
    {
        $composeFile = self::composeFile($workload, $key);
        if ($composeFile !== null) {
            self::storeInCompose($workload, fn () => EditStackServiceVolumes::saveFile($workload, $composeFile['path'], $path, $content, $user));

            return 'File saved in the Compose file. Deploy the stack to apply it.';
        }
        $savedMounts = self::savedMounts($workload);
        if (! collect($savedMounts)->contains(fn (array $mount): bool => self::key($mount['path']) === $key)) {
            return null;
        }
        self::store($workload, array_map(fn (array $mount): array => self::key($mount['path']) === $key
            ? ['path' => $path, 'content' => $content, 'mode' => $mode]
            : $mount, $savedMounts), $user);

        return 'File mount saved. Redeploy to apply it.';
    }

    /**
     * @return string The success message.
     *
     * @throws ValidationException for `path`.
     */
    public static function remove(NodeWorkload $workload, string $key, User $user): string
    {
        $composeFile = self::composeFile($workload, $key);
        if ($composeFile !== null) {
            self::storeInCompose($workload, fn () => EditStackServiceVolumes::removeFile($workload, $composeFile['path'], $user));

            return 'File removed from the Compose file. The next deployment of the stack no longer mounts it.';
        }
        self::store($workload, array_values(array_filter(self::savedMounts($workload), fn (array $mount): bool => self::key($mount['path']) !== $key)), $user);

        return 'File mount removed. The next deployment no longer mounts it.';
    }

    /** @param list<array{path: string, content: string, mode: string}> $mounts */
    private static function store(NodeWorkload $workload, array $mounts, User $user): void
    {
        try {
            UpdateNodeWorkloadFiles::run($workload, ['file_mounts' => $mounts], $user);
        } catch (ValidationException $exception) {
            throw ValidationException::withMessages(['path' => collect($exception->errors())->flatten()->first()]);
        }
        $workload->refresh();
    }

    private static function storeInCompose(NodeWorkload $workload, callable $change): void
    {
        try {
            $change();
        } catch (ValidationException $exception) {
            throw ValidationException::withMessages(collect($exception->errors())
                ->mapWithKeys(fn (array $messages, string $field): array => [$field === 'content' ? 'content' : 'path' => $messages[0]])
                ->all());
        }
        $workload->refresh();
    }

    /** @return list<array{path: string, content: string, mode: string}> */
    private static function savedMounts(NodeWorkload $workload): array
    {
        return $workload->fresh()?->file_mounts ?? [];
    }

    /** @return array{path: string, content: string}|null */
    private static function composeFile(NodeWorkload $workload, string $key): ?array
    {
        return collect(EditStackServiceVolumes::files($workload))->first(fn (array $file): bool => self::key($file['path'], true) === $key);
    }

    private static function key(string $path, bool $compose = false): string
    {
        return md5(($compose ? 'compose:' : '').$path);
    }
}

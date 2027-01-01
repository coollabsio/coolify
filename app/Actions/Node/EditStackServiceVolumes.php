<?php

namespace App\Actions\Node;

use App\Models\NodeStack;
use App\Models\NodeVolume;
use App\Models\NodeWorkload;
use App\Models\User;
use App\Services\NodeStack\NodeStackCompose;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use RuntimeException;
use Symfony\Component\Yaml\Yaml;

/**
 * Adds, changes, or removes a volume or a file (a `content:` mount) of a service of a stack
 * through its Compose file, so the file stays the only definition of the stack. Only a stack
 * without Git: a stack from Git changes its file in the repository. The save is the same as a
 * save of the Compose file by the user.
 */
class EditStackServiceVolumes
{
    /**
     * @throws ValidationException `newVolumeName` or `newVolumeMountPath`.
     * @throws RuntimeException When the stack has a Git source, or the Compose file cannot be applied.
     */
    public static function add(NodeWorkload $service, string $name, string $mountPath, User $user): void
    {
        [$stack, $yaml, $serviceName] = self::load($service);
        $path = CreateNodeVolume::normalizeMountPath($mountPath);
        if ($path === null) {
            throw ValidationException::withMessages(['newVolumeMountPath' => CreateNodeVolume::MOUNT_PATH_ERROR]);
        }
        $source = Str::slug($name);
        if ($source === '') {
            throw ValidationException::withMessages(['newVolumeName' => 'Use at least one letter or number.']);
        }
        foreach (NodeStackCompose::mounts($yaml['services'][$serviceName]) as $mount) {
            if (CreateNodeVolume::normalizeMountPath($mount['target']) === $path) {
                throw ValidationException::withMessages(['newVolumeMountPath' => "The service already mounts {$path}."]);
            }
        }
        if (self::sourceInUse($yaml, $source)) {
            throw ValidationException::withMessages(['newVolumeName' => "The Compose file has a volume {$source} already. Choose another name."]);
        }

        $yaml['services'][$serviceName]['volumes'] = [...(array) ($yaml['services'][$serviceName]['volumes'] ?? []), "{$source}:{$path}"];
        $volumes = is_array($yaml['volumes'] ?? null) ? $yaml['volumes'] : [];
        $volumes[$source] = null;
        $yaml['volumes'] = $volumes;

        self::save($stack, $yaml, $user);
    }

    /**
     * Removes the volume from the service in the database and its mount from the Compose file.
     *
     * @return 'deleted'|'detached'
     *
     * @throws RuntimeException When the stack has a Git source, or the Compose file cannot be applied.
     */
    public static function remove(NodeWorkload $service, NodeVolume $volume, User $user): string
    {
        [$stack, $yaml, $serviceName] = self::load($service);
        $path = $volume->isStackVolume()
            ? $volume->mounts()->where('node_workload_id', $service->id)->value('mount_path')
            : $volume->mount_path;

        $removedSources = [];
        $mounts = (array) ($yaml['services'][$serviceName]['volumes'] ?? []);
        foreach ($mounts as $index => $entry) {
            $mount = NodeStackCompose::mounts(['volumes' => [$entry]])[0] ?? null;
            if ($mount !== null && in_array($mount['kind'], ['named', 'relative'], true) && CreateNodeVolume::normalizeMountPath($mount['target']) === $path) {
                unset($mounts[$index]);
                $removedSources[] = $mount['source'];
            }
        }
        $yaml['services'][$serviceName]['volumes'] = array_values($mounts);
        if ($yaml['services'][$serviceName]['volumes'] === []) {
            unset($yaml['services'][$serviceName]['volumes']);
        }
        foreach (array_filter($removedSources) as $source) {
            if (is_array($yaml['volumes'] ?? null) && array_key_exists($source, $yaml['volumes']) && ! self::sourceInUse(['services' => $yaml['services']], $source)) {
                unset($yaml['volumes'][$source]);
            }
        }
        if (($yaml['volumes'] ?? null) === []) {
            unset($yaml['volumes']);
        }

        return DB::transaction(function () use ($stack, $service, $volume, $user, $yaml, $removedSources): string {
            $outcome = RemoveNodeVolume::run($volume, $service);
            if ($removedSources !== []) {
                self::save($stack, $yaml, $user);
            }

            return $outcome;
        });
    }

    /**
     * The files of the service in the Compose file, also of a stack from Git.
     *
     * @return list<array{path: string, content: string}>
     */
    public static function files(NodeWorkload $service): array
    {
        $stack = $service->stack;
        if ($stack === null || $service->stack_service === null || blank($stack->compose_raw)) {
            return [];
        }
        try {
            $yaml = NodeStackCompose::parse((string) $stack->compose_raw);
        } catch (RuntimeException) {
            return [];
        }
        $files = [];
        foreach (NodeStackCompose::mounts(is_array($yaml['services'][$service->stack_service] ?? null) ? $yaml['services'][$service->stack_service] : []) as $mount) {
            if ($mount['kind'] === 'content') {
                $files[] = ['path' => (string) CreateNodeVolume::normalizeMountPath($mount['target']), 'content' => (string) $mount['content']];
            }
        }

        return $files;
    }

    /**
     * Adds a file, or changes the file at $previousPath when it is set.
     *
     * @throws ValidationException `path` or `content`.
     * @throws RuntimeException When the stack has a Git source, or the Compose file cannot be applied.
     */
    public static function saveFile(NodeWorkload $service, ?string $previousPath, string $path, string $content, User $user): void
    {
        [$stack, $yaml, $serviceName] = self::load($service);
        $path = trim($path);
        if (! UpdateNodeWorkloadFiles::validPath($path)) {
            throw ValidationException::withMessages(['path' => "The path {$path} is invalid. Use an absolute path to a file without .., //, a comma, or a trailing /, and not below /proc, /sys, /dev, or /run/secrets."]);
        }
        if (strlen($content) > UpdateNodeWorkloadFiles::MAX_FILE_BYTES || str_contains($content, "\0")) {
            throw ValidationException::withMessages(['content' => 'The content can have at most 1 MiB and no null byte.']);
        }
        $entries = (array) ($yaml['services'][$serviceName]['volumes'] ?? []);
        $index = null;
        foreach ($entries as $position => $entry) {
            $mount = NodeStackCompose::mounts(['volumes' => [$entry]])[0] ?? null;
            $target = $mount === null ? null : CreateNodeVolume::normalizeMountPath($mount['target']);
            if ($previousPath !== null && $mount !== null && $mount['kind'] === 'content' && $target === $previousPath) {
                $index = $position;
            } elseif ($target === $path) {
                throw ValidationException::withMessages(['path' => "The service already mounts {$path}."]);
            }
        }
        if ($previousPath !== null && $index === null) {
            throw new RuntimeException("The Compose file has no file {$previousPath} for this service anymore. Reload the page.");
        }
        $entry = ['type' => 'bind', 'source' => './'.(trim(Str::slug(str_replace('/', '-', $path)), '-') ?: 'file'), 'target' => $path, 'content' => $content];
        if ($index === null) {
            $entries[] = $entry;
        } else {
            $entries[$index] = [...$entries[$index], 'target' => $path, 'content' => $content];
        }
        $yaml['services'][$serviceName]['volumes'] = array_values($entries);

        self::save($stack, $yaml, $user);
    }

    /**
     * @throws RuntimeException When the stack has a Git source, or the Compose file cannot be applied.
     */
    public static function removeFile(NodeWorkload $service, string $path, User $user): void
    {
        [$stack, $yaml, $serviceName] = self::load($service);
        $entries = array_values(array_filter(
            (array) ($yaml['services'][$serviceName]['volumes'] ?? []),
            function (mixed $entry) use ($path): bool {
                $mount = NodeStackCompose::mounts(['volumes' => [$entry]])[0] ?? null;

                return ! ($mount !== null && $mount['kind'] === 'content' && CreateNodeVolume::normalizeMountPath($mount['target']) === $path);
            },
        ));
        if ($entries === []) {
            unset($yaml['services'][$serviceName]['volumes']);
        } else {
            $yaml['services'][$serviceName]['volumes'] = $entries;
        }

        self::save($stack, $yaml, $user);
    }

    /** @param array<string, mixed> $yaml */
    private static function save(NodeStack $stack, array $yaml, User $user): void
    {
        SyncNodeStackCompose::make()->edit($stack, Yaml::dump($yaml, 10, 2, Yaml::DUMP_MULTI_LINE_LITERAL_BLOCK), $user);
    }

    /**
     * @return array{NodeStack, array<string, mixed>, string}
     */
    private static function load(NodeWorkload $service): array
    {
        $stack = $service->stack;
        if ($stack === null || $service->stack_service === null) {
            throw new RuntimeException('This application is not a service of a stack.');
        }
        if ($stack->hasGitSource()) {
            throw new RuntimeException('This stack reads its Compose file from Git at each deploy. Change the volumes in the file in the repository.');
        }
        $yaml = NodeStackCompose::parse((string) $stack->compose_raw);
        $serviceName = (string) $service->stack_service;
        if (! is_array($yaml['services'][$serviceName] ?? null)) {
            throw new RuntimeException("The Compose file has no service {$serviceName}.");
        }

        return [$stack, $yaml, $serviceName];
    }

    /** @param array<string, mixed> $yaml */
    private static function sourceInUse(array $yaml, string $source): bool
    {
        if (is_array($yaml['volumes'] ?? null) && array_key_exists($source, $yaml['volumes'])) {
            return true;
        }
        foreach ($yaml['services'] ?? [] as $service) {
            foreach (NodeStackCompose::mounts(is_array($service) ? $service : []) as $mount) {
                if ($mount['kind'] === 'named' && $mount['source'] === $source) {
                    return true;
                }
            }
        }

        return false;
    }
}

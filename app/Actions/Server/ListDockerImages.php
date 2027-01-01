<?php

namespace App\Actions\Server;

use App\Models\Server;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Reads the Docker images of a server over SSH, with the containers that use each image and the disk usage of all
 * images (the "Images" page: Livewire\Server\DockerImages and Web\Server\ServerDockerImagesController). Read only.
 */
class ListDockerImages
{
    use AsAction;

    /**
     * @return array{images: list<array{id: string, short_id: string, repository: string, tag: string, dangling: bool, reference: string, size: mixed, size_bytes: int, created: mixed, created_at: int, containers: list<string>}>, usage: array{size: mixed, reclaimable: mixed}|null}
     */
    public function handle(Server $server): array
    {
        $containersByImage = $this->containersByImage($server);
        $images = format_docker_command_output_to_json(
            instant_remote_process([remoteCommandWithTimeout("docker image ls --no-trunc --format '{{json .}}'", 30)], $server, false, timeout: 45)
        )
            ->map(fn (array $image) => $this->summarize($image, $containersByImage))
            // Newest first, like Docker, which returns images of the same second in a random order.
            ->sortBy([['created_at', 'desc'], ['reference', 'asc']])
            ->values()
            ->all();

        return ['images' => $images, 'usage' => $this->diskUsage($server)];
    }

    /**
     * Map every image ID to the containers using it. Containers are inspected instead of
     * read from `docker ps --format {{.Image}}`, because that column shows whatever
     * reference the container was started with, which may be a tag that has since moved.
     *
     * @return array<string, array<int, string>>
     */
    private function containersByImage(Server $server): array
    {
        $output = instant_remote_process(
            [remoteCommandWithTimeout("docker ps -a --no-trunc --format '{{.ID}}'", 30).' | xargs -r '.remoteCommandWithTimeout("docker container inspect --format '{{.Image}}#{{.Name}}'", 30).' 2>/dev/null || true'],
            $server,
            false,
            timeout: 45,
        );

        return str($output ?? '')->explode("\n")
            ->map(fn ($line) => explode('#', trim($line), 2))
            ->filter(fn ($parts) => count($parts) === 2 && $parts[0] !== '')
            ->groupBy(fn ($parts) => $parts[0])
            ->map(fn ($rows) => $rows->map(fn ($parts) => ltrim($parts[1], '/'))->sort()->values()->all())
            ->all();
    }

    /**
     * Total and reclaimable image size as reported by Docker itself, so shared layers
     * are not counted twice the way summing the per-image sizes would.
     */
    private function diskUsage(Server $server): ?array
    {
        $row = format_docker_command_output_to_json(
            instant_remote_process([remoteCommandWithTimeout("docker system df --format '{{json .}}'", 30)], $server, false, timeout: 45)
        )->firstWhere('Type', 'Images');

        if (! $row) {
            return null;
        }

        return [
            'size' => data_get($row, 'Size'),
            'reclaimable' => data_get($row, 'Reclaimable'),
        ];
    }

    private function summarize(array $image, array $containersByImage): array
    {
        $repository = (string) data_get($image, 'Repository');
        $tag = (string) data_get($image, 'Tag');
        $id = (string) data_get($image, 'ID');
        $isDangling = $repository === '<none>' || $tag === '<none>';

        return [
            'id' => $id,
            'short_id' => str($id)->after('sha256:')->limit(12, '')->value(),
            'repository' => $repository,
            'tag' => $tag,
            'dangling' => $isDangling,
            // Remove the tag when there is one: an image ID with several tags cannot be
            // removed by ID, Docker refuses with "image is referenced in multiple repositories".
            'reference' => $isDangling ? $id : "{$repository}:{$tag}",
            'size' => data_get($image, 'Size'),
            'size_bytes' => $this->sizeToBytes((string) data_get($image, 'Size')),
            'created' => data_get($image, 'CreatedSince'),
            // Docker prints "2024-05-01 10:00:00 +0000 UTC"; the trailing zone name breaks strtotime().
            'created_at' => strtotime(str((string) data_get($image, 'CreatedAt'))->replaceMatches('/ [A-Z]+$/', '')->value()) ?: 0,
            'containers' => $containersByImage[$id] ?? [],
        ];
    }

    /**
     * Docker prints sizes with decimal units, for example "512kB", "52.5MB" or "1.2GB".
     */
    private function sizeToBytes(string $size): int
    {
        if (! preg_match('/^([\d.]+)\s*([kKMGTP]?)B$/', trim($size), $matches)) {
            return 0;
        }
        $exponent = strpos('KMGTP', strtoupper($matches[2]));

        return (int) round((float) $matches[1] * 1000 ** ($matches[2] === '' ? 0 : $exponent + 1));
    }
}

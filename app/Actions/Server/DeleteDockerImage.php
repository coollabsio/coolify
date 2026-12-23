<?php

namespace App\Actions\Server;

use App\Models\Server;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Deletes an unused Docker image of a server (the "Images" page: Livewire\Server\DockerImages::delete() and
 * Web\Server\ServerDockerImagesController::delete()). The caller authorizes `update` on the server.
 */
class DeleteDockerImage
{
    use AsAction;

    /**
     * @param  list<array<string, mixed>>  $images  the images read from the server (ListDockerImages); only one of them can be deleted
     *
     * @throws \RuntimeException when the image is unknown or a container uses it
     */
    public function handle(Server $server, array $images, string $reference): void
    {
        $image = collect($images)->firstWhere('reference', $reference);
        if (! $image) {
            throw new \RuntimeException('Unknown image, refresh the page and try again.');
        }
        if ($image['containers'] !== []) {
            throw new \RuntimeException('This image is used by '.implode(', ', $image['containers']).'. Remove those containers first.');
        }
        instant_remote_process(['docker image rm '.escapeshellarg($reference)], $server);
        auditLog('ui.server.docker_image_deleted', [
            'team_id' => $server->team_id,
            'server_uuid' => $server->uuid,
            'server_name' => $server->name,
            'image' => $reference,
        ]);
    }
}

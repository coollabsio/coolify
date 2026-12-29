<?php

namespace App\Actions\Server;

use App\Models\Server;
use Lorisleiva\Actions\Concerns\AsAction;
use RuntimeException;
use Spatie\Activitylog\Models\Activity;

class UpdateCloudflared
{
    use AsAction;

    /**
     * Sets the cloudflared image of this Coolify version in the existing Compose file, pulls it, and recreates the container.
     *
     * Coolify usually reaches the server through this tunnel, so the recreate runs detached on the
     * server: the SSH session ends before the old connector stops, and the tunnel reconnects after it.
     * The outer `sh -c` lets a non-root user run it with sudo on a server without bash (see isSingleSudoShellScript()).
     */
    public function handle(Server $server): Activity
    {
        $directory = $this->findConfigurationDirectory($server);
        $image = ConfigureCloudflared::IMAGE;

        return remote_process([
            "cd {$directory}",
            "sed -i \"s#^    image: .*#    image: '{$image}'#\" docker-compose.yml",
            'echo Pulling Cloudflare Tunnel image.',
            'docker compose pull',
            'echo Recreating the Cloudflare Tunnel container in the background. SSH through the tunnel reconnects in a few seconds.',
            "sh -c 'nohup setsid sh -c \"sleep 2; docker compose up -d --force-recreate --remove-orphans\" > /dev/null 2>&1 < /dev/null &'",
        ], $server);
    }

    /**
     * Older Coolify versions wrote the Compose file to /tmp, which some systems clear on reboot.
     */
    private function findConfigurationDirectory(Server $server): string
    {
        $directory = instant_remote_process([
            'for dir in '.ConfigureCloudflared::DIRECTORY.' /tmp/cloudflared; do if [ -f "$dir/docker-compose.yml" ]; then echo "$dir"; break; fi; done',
        ], $server, false);

        if (blank($directory)) {
            throw new RuntimeException('The cloudflared configuration was not found on the server. Configure the tunnel again with the automated setup.');
        }

        return trim($directory);
    }
}

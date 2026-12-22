<?php

namespace App\Actions\Server\NewServer;

use App\Jobs\ValidateNewCloudServerJob;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use App\Rules\ValidCloudInitYaml;
use App\Rules\ValidHostname;
use App\Services\DigitalOceanService;
use Illuminate\Support\Facades\DB;
use Illuminate\Validation\Rule;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Buys a DigitalOcean Droplet and adds it to Coolify (Livewire\Server\New\ByDigitalOcean and the Svelte page
 * Web\Server\ServerCreateController). The caller validates the input with rules(), authorizes `create` on Server
 * (and on CloudInitScript when savesCloudInitScript()), and checks the server limit of the team.
 */
class ProvisionDigitalOceanServer
{
    use AsAction;
    use PreparesNewServer;

    /**
     * The rules of the server form (step 2). The token is chosen before.
     *
     * @return array<string, mixed>
     */
    public static function rules(int $teamId): array
    {
        return [
            'server_name' => ['required', 'string', 'max:253', new ValidHostname],
            'selected_region' => 'required|string',
            'selected_image' => 'required',
            'selected_size' => 'required|string',
            'private_key_id' => 'required|integer|exists:private_keys,id,team_id,'.$teamId,
            'selectedDigitalOceanSshKeyIds' => 'nullable|array',
            'selectedDigitalOceanSshKeyIds.*' => 'integer',
            'enable_ipv6' => 'required|boolean',
            'monitoring' => 'required|boolean',
            'show_cloud_init_script' => 'boolean',
            'cloud_init_script' => ['nullable', 'string', new ValidCloudInitYaml],
            'save_cloud_init_script' => 'boolean',
            'cloud_init_script_name' => 'nullable|string|max:255',
            'selected_cloud_init_script_id' => ['nullable', 'integer', Rule::exists('cloud_init_scripts', 'id')->where('team_id', $teamId)],
        ];
    }

    /**
     * The regions, sizes, images, and SSH keys of the DigitalOcean account.
     *
     * @return array{regions: array, sizes: array, images: array, sshKeys: array}
     */
    public static function providerData(string $token): array
    {
        $digitalOceanService = new DigitalOceanService($token);

        return [
            'regions' => $digitalOceanService->getRegions(),
            'sizes' => $digitalOceanService->getSizes(),
            'images' => collect($digitalOceanService->getImages())
                ->sortBy(fn (array $image) => ($image['distribution'] ?? '').' '.($image['name'] ?? ''))
                ->values()
                ->toArray(),
            'sshKeys' => $digitalOceanService->getSshKeys(),
        ];
    }

    /**
     * The message of "Unable to load DigitalOcean".
     */
    public static function providerDataError(\Throwable $e): string
    {
        return self::providerApiErrorMessage('DigitalOcean', $e, 'message');
    }

    /**
     * @param  array<string, mixed>  $input  validated with rules()
     */
    public function handle(array $input, int $tokenId, string $apiToken, int $teamId, bool $scanImages): Server
    {
        $digitalOceanService = null;
        $dropletId = null;
        $server = null;

        try {
            $this->saveCloudInitScript($input, $teamId);

            $digitalOceanService = new DigitalOceanService($apiToken);
            $droplet = $this->createDigitalOceanDroplet($digitalOceanService, $input);
            $dropletId = (int) $droplet['id'];

            // Persist the server immediately so the droplet is always tracked
            // in Coolify, even if waiting for the public IP fails below.
            $server = DB::transaction(function () use ($input, $tokenId, $teamId, $scanImages, $dropletId, $droplet): Server {
                $server = Team::createServerWithinLimit($teamId, [
                    'name' => strtolower(trim($input['server_name'])),
                    'ip' => Server::PLACEHOLDER_IP,
                    'user' => 'root',
                    'port' => 22,
                    'team_id' => $teamId,
                    'private_key_id' => $input['private_key_id'],
                    'cloud_provider_token_id' => $tokenId,
                    'digitalocean_droplet_id' => $dropletId,
                    'digitalocean_droplet_status' => $droplet['status'] ?? null,
                ]);

                $this->prepareProxyAndImageScanning($server, $scanImages);

                return $server;
            });

            try {
                $droplet = $digitalOceanService->waitForPublicIp($droplet, true, $input['enable_ipv6']);
                $ipAddress = $digitalOceanService->getPublicIpAddress($droplet, true, $input['enable_ipv6']);
                if ($ipAddress) {
                    $server->update([
                        'ip' => $ipAddress,
                        'digitalocean_droplet_status' => $droplet['status'] ?? $server->digitalocean_droplet_status,
                    ]);
                }
            } catch (\Throwable $e) {
                // Non-fatal: the server page polling backfills the IP later.
                report($e);
            }

            ValidateNewCloudServerJob::dispatch($server);
            $this->finishBoarding($teamId);

            return $server;
        } catch (\Throwable $e) {
            $this->deleteUntrackedDroplet($digitalOceanService, $dropletId, $server);

            throw $e;
        }
    }

    /**
     * Create the droplet on DigitalOcean and return the raw droplet payload.
     * The public IP may not be assigned yet at this point.
     *
     * @param  array<string, mixed>  $input
     */
    private function createDigitalOceanDroplet(DigitalOceanService $digitalOceanService, array $input): array
    {
        $privateKey = PrivateKey::ownedByCurrentTeam()->findOrFail($input['private_key_id']);
        $md5Fingerprint = PrivateKey::generateMd5Fingerprint($privateKey->private_key);

        $sshKeyId = null;
        foreach ($digitalOceanService->getSshKeys() as $key) {
            if (($key['fingerprint'] ?? null) === $md5Fingerprint) {
                $sshKeyId = (int) $key['id'];
                break;
            }
        }

        if (! $sshKeyId) {
            $uploadedKey = $digitalOceanService->uploadSshKey($privateKey->name, $privateKey->getPublicKey());
            $sshKeyId = (int) $uploadedKey['id'];
        }

        $sshKeys = array_values(array_unique(array_merge(
            [$sshKeyId],
            $input['selectedDigitalOceanSshKeyIds'] ?? []
        )));

        $params = [
            'name' => strtolower(trim($input['server_name'])),
            'region' => $input['selected_region'],
            'size' => $input['selected_size'],
            'image' => $input['selected_image'],
            'ssh_keys' => $sshKeys,
            'ipv6' => $input['enable_ipv6'],
            'monitoring' => $input['monitoring'],
        ];

        if (! empty($input['cloud_init_script'] ?? null)) {
            $params['user_data'] = $input['cloud_init_script'];
        }

        return $digitalOceanService->createDroplet($params);
    }

    private function deleteUntrackedDroplet(?DigitalOceanService $digitalOceanService, ?int $dropletId, ?Server $server): void
    {
        if (! $digitalOceanService || ! $dropletId || $server) {
            return;
        }

        try {
            $digitalOceanService->deleteDroplet($dropletId);
        } catch (\Throwable $e) {
            report($e);
        }
    }
}

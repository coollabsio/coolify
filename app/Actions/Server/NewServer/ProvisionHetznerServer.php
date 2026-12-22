<?php

namespace App\Actions\Server\NewServer;

use App\Exceptions\CloudProviderApiException;
use App\Jobs\ValidateNewCloudServerJob;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use App\Rules\ValidCloudInitYaml;
use App\Rules\ValidHostname;
use App\Services\HetznerService;
use Illuminate\Validation\Rule;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Buys a Hetzner server and adds it to Coolify (Livewire\Server\New\ByHetzner and the Svelte page
 * Web\Server\ServerCreateController). The caller validates the input with rules(), authorizes `create` on Server
 * (and on CloudInitScript when savesCloudInitScript()), and checks the server limit of the team.
 */
class ProvisionHetznerServer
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
            'selected_location' => 'required|string',
            'selected_image' => 'required|integer',
            'selected_server_type' => 'required|string',
            'private_key_id' => 'required|integer|exists:private_keys,id,team_id,'.$teamId,
            'selectedHetznerSshKeyIds' => 'nullable|array',
            'selectedHetznerSshKeyIds.*' => 'integer',
            'selectedHetznerFirewallIds' => 'nullable|array',
            'selectedHetznerFirewallIds.*' => 'integer',
            'selectedHetznerNetworkIds' => 'nullable|array',
            'selectedHetznerNetworkIds.*' => 'integer',
            'enable_ipv4' => 'required|boolean',
            'enable_ipv6' => 'required|boolean',
            'enable_backups' => 'required|boolean',
            'show_cloud_init_script' => 'boolean',
            'cloud_init_script' => ['nullable', 'string', new ValidCloudInitYaml],
            'save_cloud_init_script' => 'boolean',
            'cloud_init_script_name' => 'nullable|string|max:255',
            'selected_cloud_init_script_id' => ['nullable', 'integer', Rule::exists('cloud_init_scripts', 'id')->where('team_id', $teamId)],
        ];
    }

    /**
     * The locations, server types, system images, SSH keys, firewalls, and networks of the Hetzner account.
     *
     * @return array{locations: array, serverTypes: array, images: array, sshKeys: array, firewalls: array, networks: array}
     */
    public static function providerData(string $token): array
    {
        $hetznerService = new HetznerService($token);

        $locations = $hetznerService->getLocations();
        $serverTypes = $hetznerService->getServerTypes(includeOutOfStock: true);

        // System images that are not deprecated, sorted by name.
        $images = collect($hetznerService->getImages())
            ->filter(function ($image) {
                if (! isset($image['type']) || $image['type'] !== 'system') {
                    return false;
                }

                if (isset($image['deprecated']) && $image['deprecated'] === true) {
                    return false;
                }

                return true;
            })
            ->sortBy('name')
            ->values()
            ->toArray();

        return [
            'locations' => $locations,
            'serverTypes' => $serverTypes,
            'images' => $images,
            'sshKeys' => $hetznerService->getSshKeys(),
            'firewalls' => collect($hetznerService->getFirewalls())->sortBy('name')->values()->toArray(),
            'networks' => collect($hetznerService->getNetworks())->sortBy('name')->values()->toArray(),
        ];
    }

    /**
     * The message of "Unable to load Hetzner".
     */
    public static function providerDataError(\Throwable $e): string
    {
        return $e instanceof CloudProviderApiException
            ? $e->getMessage()
            : 'Hetzner API error: '.$e->getMessage();
    }

    /**
     * @param  array<string, mixed>  $serverType  a server type of the Hetzner API
     */
    public static function isServerTypeOutOfStock(array $serverType, ?string $location): bool
    {
        $typeLocation = collect($serverType['locations'] ?? [])->firstWhere('name', $location);

        return ($typeLocation['available'] ?? true) === false;
    }

    /**
     * @param  array<string, mixed>  $input  validated with rules()
     *
     * @throws ValidationException with the key `server` when the team has no free server (the Hetzner server is deleted again)
     */
    public function handle(array $input, int $tokenId, string $apiToken, int $teamId, bool $scanImages): Server
    {
        $hetznerService = null;
        $hetznerServer = null;
        $server = null;

        try {
            $this->saveCloudInitScript($input, $teamId);

            $hetznerService = new HetznerService($apiToken);

            $hetznerServer = $this->createHetznerServer($hetznerService, $input);

            // Prefer IPv4, fall back to IPv6.
            $ipAddress = null;
            if ($input['enable_ipv4'] && isset($hetznerServer['public_net']['ipv4']['ip'])) {
                $ipAddress = $hetznerServer['public_net']['ipv4']['ip'];
            } elseif ($input['enable_ipv6'] && isset($hetznerServer['public_net']['ipv6']['ip'])) {
                $ipAddress = hetznerServerIpv6($hetznerServer['public_net']['ipv6']['ip']);
            }

            // Create server in Coolify database immediately so the Hetzner
            // server is always tracked, even when no IP is assigned yet —
            // the server page polling backfills the placeholder IP later.
            $server = Team::createServerWithinLimit($teamId, [
                'name' => $input['server_name'],
                'ip' => $ipAddress ?? Server::PLACEHOLDER_IP,
                'user' => 'root',
                'port' => 22,
                'team_id' => $teamId,
                'private_key_id' => $input['private_key_id'],
                'cloud_provider_token_id' => $tokenId,
                'hetzner_server_id' => $hetznerServer['id'],
                'hetzner_server_status' => $hetznerServer['status'] ?? null,
            ]);

            $this->prepareProxyAndImageScanning($server, $scanImages);

            if ($input['enable_backups']) {
                try {
                    $hetznerService->enableServerBackup((int) $hetznerServer['id']);
                } catch (\Throwable $e) {
                    report($e);
                }
            }

            ValidateNewCloudServerJob::dispatch($server);
            $this->finishBoarding($teamId);

            return $server;
        } catch (ValidationException $e) {
            if (isset($e->errors()['server'])) {
                $this->deleteUntrackedHetznerServer($hetznerService, $hetznerServer['id'] ?? null);
            }

            throw $e;
        } catch (\Throwable $e) {
            if (! $server) {
                $this->deleteUntrackedHetznerServer($hetznerService, $hetznerServer['id'] ?? null);
            }

            throw $e;
        }
    }

    /**
     * @param  array<string, mixed>  $input
     */
    private function createHetznerServer(HetznerService $hetznerService, array $input): array
    {
        // Get the private key and extract public key
        $privateKey = PrivateKey::ownedByCurrentTeam()->findOrFail($input['private_key_id']);

        $publicKey = $privateKey->getPublicKey();
        $md5Fingerprint = PrivateKey::generateMd5Fingerprint($privateKey->private_key);

        // Check if SSH key already exists on Hetzner by comparing MD5 fingerprints
        $existingKey = null;
        foreach ($hetznerService->getSshKeys() as $key) {
            if ($key['fingerprint'] === $md5Fingerprint) {
                $existingKey = $key;
                break;
            }
        }

        // Upload SSH key if it doesn't exist
        if ($existingKey) {
            $sshKeyId = $existingKey['id'];
        } else {
            $uploadedKey = $hetznerService->uploadSshKey($privateKey->name, $publicKey);
            $sshKeyId = $uploadedKey['id'];
        }

        // Normalize server name to lowercase for RFC 1123 compliance
        $normalizedServerName = strtolower(trim($input['server_name']));

        // The Coolify key and the Hetzner keys that the user selected, without duplicates.
        $sshKeys = array_values(array_unique(array_merge([$sshKeyId], $input['selectedHetznerSshKeyIds'] ?? [])));

        $params = [
            'name' => $normalizedServerName,
            'server_type' => $input['selected_server_type'],
            'image' => $input['selected_image'],
            'location' => $input['selected_location'],
            'start_after_create' => true,
            'ssh_keys' => $sshKeys,
            'public_net' => [
                'enable_ipv4' => $input['enable_ipv4'],
                'enable_ipv6' => $input['enable_ipv6'],
            ],
        ];

        $firewallIds = array_values(array_unique($input['selectedHetznerFirewallIds'] ?? []));
        if ($firewallIds !== []) {
            $params['firewalls'] = array_map(function (int $firewallId): array {
                return ['firewall' => $firewallId];
            }, $firewallIds);
        }

        $networkIds = array_values(array_unique($input['selectedHetznerNetworkIds'] ?? []));
        if ($networkIds !== []) {
            $params['networks'] = $networkIds;
        }

        if (! empty($input['cloud_init_script'] ?? null)) {
            $params['user_data'] = $input['cloud_init_script'];
        }

        return $hetznerService->createServer($params);
    }

    private function deleteUntrackedHetznerServer(?HetznerService $hetznerService, ?int $hetznerServerId): void
    {
        if (! $hetznerService || ! $hetznerServerId) {
            return;
        }

        try {
            $hetznerService->deleteServer($hetznerServerId);
        } catch (\Throwable $e) {
            report($e);
        }
    }
}

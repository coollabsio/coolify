<?php

namespace App\Actions\Server\NewServer;

use App\Jobs\ValidateNewCloudServerJob;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use App\Rules\ValidCloudInitYaml;
use App\Rules\ValidHostname;
use App\Services\VultrService;
use Illuminate\Support\Facades\DB;
use Illuminate\Validation\Rule;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Buys a Vultr instance and adds it to Coolify (Livewire\Server\New\ByVultr and the Svelte page
 * Web\Server\ServerCreateController). The caller validates the input with rules() and publicNetworkError(),
 * authorizes `create` on Server (and on CloudInitScript when savesCloudInitScript()), and checks the server limit.
 */
class ProvisionVultrServer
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
            'selected_plan' => 'required|string',
            'selected_os_id' => 'required|integer',
            'private_key_id' => 'required|integer|exists:private_keys,id,team_id,'.$teamId,
            'selectedVultrSshKeyIds' => 'nullable|array',
            'selectedVultrSshKeyIds.*' => 'string',
            'enable_ipv6' => 'required|boolean',
            'disable_public_ipv4' => 'required|boolean',
            'cloud_init_script' => ['nullable', 'string', new ValidCloudInitYaml],
            'save_cloud_init_script' => 'boolean',
            'cloud_init_script_name' => 'nullable|string|max:255',
            'selected_cloud_init_script_id' => ['nullable', 'integer', Rule::exists('cloud_init_scripts', 'id')->where('team_id', $teamId)],
        ];
    }

    /**
     * The error of the `enable_ipv6` field when the instance would have no public IP, else null.
     */
    public static function publicNetworkError(bool $disablePublicIpv4, bool $enableIpv6): ?string
    {
        if (! $disablePublicIpv4 || $enableIpv6) {
            return null;
        }

        return 'Enable IPv6 when disabling public IPv4.';
    }

    /**
     * The regions, plans, operating systems, and SSH keys of the Vultr account.
     *
     * @return array{regions: array, plans: array, operatingSystems: array, sshKeys: array}
     */
    public static function providerData(string $token): array
    {
        $vultrService = new VultrService($token);

        return [
            'regions' => collect($vultrService->getRegions())->sortBy('id')->values()->toArray(),
            'plans' => collect($vultrService->getPlans())->sortBy('monthly_cost')->values()->toArray(),
            'operatingSystems' => collect($vultrService->getOperatingSystems())->sortBy('name')->values()->toArray(),
            'sshKeys' => $vultrService->getSshKeys(),
        ];
    }

    /**
     * The message of "Unable to load Vultr".
     */
    public static function providerDataError(\Throwable $e): string
    {
        return self::providerApiErrorMessage('Vultr', $e, 'error');
    }

    /**
     * @param  array<string, mixed>  $input  validated with rules()
     */
    public function handle(array $input, int $tokenId, string $apiToken, int $teamId, bool $scanImages): Server
    {
        $vultrService = null;
        $vultrInstanceId = null;
        $server = null;

        try {
            $this->saveCloudInitScript($input, $teamId);

            $vultrService = new VultrService($apiToken);
            $vultrInstance = $this->createVultrServer($vultrService, $input);
            $vultrInstanceId = (string) $vultrInstance['id'];
            $ipAddress = $vultrService->getPublicIp($vultrInstance, $input['disable_public_ipv4'], $input['enable_ipv6']) ?? Server::PLACEHOLDER_IP;

            $server = DB::transaction(function () use ($input, $tokenId, $teamId, $scanImages, $ipAddress, $vultrInstanceId, $vultrInstance): Server {
                $server = Team::createServerWithinLimit($teamId, [
                    'name' => strtolower(trim($input['server_name'])),
                    'ip' => $ipAddress,
                    'user' => 'root',
                    'port' => 22,
                    'team_id' => $teamId,
                    'private_key_id' => $input['private_key_id'],
                    'cloud_provider_token_id' => $tokenId,
                    'vultr_instance_id' => $vultrInstanceId,
                    'vultr_instance_status' => $vultrInstance['status'] ?? null,
                ]);

                $this->prepareProxyAndImageScanning($server, $scanImages);

                return $server;
            });

            try {
                $vultrInstance = $vultrService->waitForPublicIp($vultrInstance, $input['disable_public_ipv4'], $input['enable_ipv6']);
                $assignedIpAddress = $vultrService->getPublicIp($vultrInstance, $input['disable_public_ipv4'], $input['enable_ipv6']);
                if ($assignedIpAddress && $assignedIpAddress !== $server->ip) {
                    $server->update([
                        'ip' => $assignedIpAddress,
                        'vultr_instance_status' => $vultrInstance['status'] ?? $server->vultr_instance_status,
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
            $this->deleteUntrackedInstance($vultrService, $vultrInstanceId, $server);

            throw $e;
        }
    }

    /**
     * @param  array<string, mixed>  $input
     */
    private function createVultrServer(VultrService $vultrService, array $input): array
    {
        $privateKey = PrivateKey::ownedByCurrentTeam()->findOrFail($input['private_key_id']);
        $publicKey = $privateKey->getPublicKey();
        $existingKey = $this->findMatchingSshKey($vultrService->getSshKeys(), $publicKey);

        if ($existingKey) {
            $sshKeyId = $existingKey['id'];
        } else {
            $uploadedKey = $vultrService->uploadSshKey($privateKey->name, $publicKey);
            $sshKeyId = $uploadedKey['id'];
        }

        $sshKeys = array_values(array_unique(array_merge([$sshKeyId], $input['selectedVultrSshKeyIds'] ?? [])));
        $normalizedServerName = strtolower(trim($input['server_name']));

        $params = [
            'region' => $input['selected_region'],
            'plan' => $input['selected_plan'],
            'os_id' => $input['selected_os_id'],
            'label' => $normalizedServerName,
            'hostname' => $normalizedServerName,
            'sshkey_id' => $sshKeys,
            'enable_ipv6' => $input['enable_ipv6'],
            'disable_public_ipv4' => $input['disable_public_ipv4'],
        ];

        if (! empty($input['cloud_init_script'] ?? null)) {
            $params['user_data'] = $input['cloud_init_script'];
        }

        return $vultrService->createInstance($params);
    }

    private function deleteUntrackedInstance(?VultrService $vultrService, ?string $vultrInstanceId, ?Server $server): void
    {
        if (! $vultrService || ! $vultrInstanceId || $server) {
            return;
        }

        try {
            $vultrService->deleteInstance($vultrInstanceId);
        } catch (\Throwable $e) {
            report($e);
        }
    }

    private function findMatchingSshKey(array $sshKeys, string $publicKey): ?array
    {
        $normalizedPublicKey = $this->normalizePublicKey($publicKey);

        foreach ($sshKeys as $sshKey) {
            if ($this->normalizePublicKey($sshKey['ssh_key'] ?? '') === $normalizedPublicKey) {
                return $sshKey;
            }
        }

        return null;
    }

    private function normalizePublicKey(string $publicKey): string
    {
        $parts = preg_split('/\s+/', trim($publicKey));

        return implode(' ', array_slice($parts ?: [], 0, 2));
    }
}

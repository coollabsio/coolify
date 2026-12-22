<?php

namespace App\Actions\Server\NewServer;

use App\Jobs\ValidateNewCloudServerJob;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Rules\ValidHostname;
use App\Services\HostingerService;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Buys a Hostinger VPS and adds it to Coolify (Livewire\Server\New\ByHostinger and the Svelte page
 * Web\Server\ServerCreateController). The caller validates the input with rules(), authorizes `create` on Server,
 * and checks the server limit of the team.
 */
class ProvisionHostingerServer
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
            'selected_data_center_id' => 'required|integer',
            'selected_template_id' => 'required|integer',
            'selected_price_id' => 'required|string',
            'private_key_id' => 'required|integer|exists:private_keys,id,team_id,'.$teamId,
            'enable_backups' => 'required|boolean',
            'selected_public_key_ids' => 'array',
            'selected_public_key_ids.*' => 'integer',
            'selected_post_install_script_id' => 'nullable|integer',
        ];
    }

    /**
     * The data centers, templates, catalog, SSH keys, and post-install scripts of the Hostinger account. Some
     * tokens cannot read the SSH keys and scripts, so those lists are empty after an error.
     *
     * @return array{dataCenters: array, templates: array, catalogItems: array, publicKeys: array, postInstallScripts: array}
     */
    public static function providerData(string $token): array
    {
        $hostingerService = new HostingerService($token);

        return [
            'dataCenters' => $hostingerService->getDataCenters(),
            'templates' => collect($hostingerService->getTemplates())->sortBy('name')->values()->toArray(),
            'catalogItems' => $hostingerService->getCatalogItems(),
            'publicKeys' => self::optionalProviderData(fn () => $hostingerService->getPublicKeys()),
            'postInstallScripts' => self::optionalProviderData(fn () => $hostingerService->getPostInstallScripts()),
        ];
    }

    /**
     * Plain operating system templates.
     *
     * @param  array<int, array<string, mixed>>  $templates
     * @return array<int, array<string, mixed>>
     */
    public static function osTemplates(array $templates): array
    {
        return collect($templates)
            ->reject(fn (array $template): bool => self::templateIncludesApplication($template))
            ->values()
            ->all();
    }

    /**
     * Operating system templates that also install an application or control panel.
     *
     * @param  array<int, array<string, mixed>>  $templates
     * @return array<int, array<string, mixed>>
     */
    public static function appTemplates(array $templates): array
    {
        return collect($templates)
            ->filter(fn (array $template): bool => self::templateIncludesApplication($template))
            ->values()
            ->all();
    }

    /**
     * The id of the template that the form selects first (Ubuntu 24.04 LTS), or null.
     *
     * @param  array<int, array<string, mixed>>  $templates
     */
    public static function defaultTemplateId(array $templates): ?int
    {
        $defaultTemplate = collect(self::osTemplates($templates))->firstWhere('name', 'Ubuntu 24.04 LTS');

        return $defaultTemplate ? (int) $defaultTemplate['id'] : null;
    }

    /**
     * Each price of each catalog item, sorted by plan size, then by billing period.
     *
     * @param  array<int, array<string, mixed>>  $catalogItems
     * @return array<int, array<string, mixed>>
     */
    public static function priceOptions(array $catalogItems): array
    {
        return collect($catalogItems)
            ->flatMap(function (array $item): array {
                $planSize = self::planSize($item);

                return collect($item['prices'] ?? [])
                    ->map(fn (array $price): array => array_merge($price, [
                        'plan_name' => $item['name'] ?? $item['id'] ?? 'VPS',
                        'plan_size' => $planSize,
                    ]))
                    ->all();
            })
            ->sort(fn (array $a, array $b): int => [$a['plan_size'], self::periodInMonths($a)] <=> [$b['plan_size'], self::periodInMonths($b)])
            ->values()
            ->toArray();
    }

    /**
     * @param  array<string, mixed>  $price  an entry of priceOptions()
     */
    public static function priceLabel(array $price): string
    {
        $currency = strtoupper($price['currency'] ?? 'USD');
        $firstPeriodPrice = (int) ($price['first_period_price'] ?? $price['price'] ?? 0);
        $renewalPrice = (int) ($price['price'] ?? $firstPeriodPrice);
        $period = (int) ($price['period'] ?? 1);
        $periodUnit = $price['period_unit'] ?? 'month';
        $periodLabel = $period.' '.str($periodUnit)->plural($period);

        return sprintf(
            '%s — %s %.2f for %s, then %s %.2f',
            $price['plan_name'] ?? 'VPS',
            $currency,
            $firstPeriodPrice / 100,
            $periodLabel,
            $currency,
            $renewalPrice / 100
        );
    }

    /**
     * @param  array<string, mixed>  $input  validated with rules()
     *
     * @throws ValidationException when a selection is no longer offered by Hostinger (nothing is bought)
     * @throws HostingerPurchaseNotSaved when the VPS was bought, but Coolify could not save it
     */
    public function handle(array $input, int $tokenId, string $apiToken, int $teamId, bool $scanImages): Server
    {
        $virtualMachineId = null;

        try {
            $privateKey = PrivateKey::ownedByCurrentTeam()->findOrFail($input['private_key_id']);
            $hostingerService = new HostingerService($apiToken);

            $errors = $this->selectionErrors($hostingerService, $input);
            if ($errors !== []) {
                throw ValidationException::withMessages($errors);
            }

            $normalizedServerName = strtolower(trim($input['server_name']));
            $setup = [
                'data_center_id' => $input['selected_data_center_id'],
                'template_id' => $input['selected_template_id'],
                'hostname' => $normalizedServerName,
                'enable_backups' => $input['enable_backups'],
                'public_key' => [
                    'name' => $privateKey->name,
                    'key' => $privateKey->getPublicKey(),
                ],
            ];
            if ($input['selected_post_install_script_id'] ?? null) {
                $setup['post_install_script_id'] = $input['selected_post_install_script_id'];
            }

            $virtualMachine = $hostingerService->purchaseVirtualMachine([
                'item_id' => $input['selected_price_id'],
                'setup' => $setup,
            ]);
            $virtualMachineId = (int) $virtualMachine['id'];

            $server = Server::create([
                'name' => $normalizedServerName,
                'ip' => Server::PLACEHOLDER_IP,
                'user' => 'root',
                'port' => 22,
                'team_id' => $teamId,
                'private_key_id' => $privateKey->id,
                'cloud_provider_token_id' => $tokenId,
                'hostinger_virtual_machine_id' => $virtualMachine['id'],
                'hostinger_virtual_machine_status' => $virtualMachine['state'] ?? null,
            ]);

            $this->prepareProxyAndImageScanning($server, $scanImages);

            try {
                if ($input['selected_public_key_ids'] ?? []) {
                    $hostingerService->attachPublicKeys((int) $virtualMachine['id'], $input['selected_public_key_ids']);
                }
                $virtualMachine = $hostingerService->waitForPublicIp($virtualMachine);
                $ipAddress = $hostingerService->getPublicIpAddress($virtualMachine);
                if ($ipAddress) {
                    $server->update([
                        'ip' => $ipAddress,
                        'hostinger_virtual_machine_status' => $virtualMachine['state'] ?? $server->hostinger_virtual_machine_status,
                    ]);
                }
            } catch (\Throwable $e) {
                report($e);
            }

            ValidateNewCloudServerJob::dispatch($server);
            $this->finishBoarding($teamId);

            return $server;
        } catch (\Throwable $e) {
            if ($virtualMachineId) {
                logger()->warning('Hostinger VPS was purchased but could not be saved in Coolify', [
                    'team_id' => $teamId,
                    'hostinger_virtual_machine_id' => $virtualMachineId,
                ]);

                throw new HostingerPurchaseNotSaved($virtualMachineId, $e);
            }

            throw $e;
        }
    }

    /**
     * The field errors of the selections that Hostinger no longer offers.
     *
     * @param  array<string, mixed>  $input
     * @return array<string, string>
     */
    private function selectionErrors(HostingerService $hostingerService, array $input): array
    {
        $selectedPublicKeyIds = $input['selected_public_key_ids'] ?? [];
        $selectedPostInstallScriptId = $input['selected_post_install_script_id'] ?? null;
        $priceIds = collect($hostingerService->getCatalogItems())
            ->flatMap(fn (array $item) => collect($item['prices'] ?? [])->pluck('id'));
        $dataCenterIds = collect($hostingerService->getDataCenters())->pluck('id')->map(fn ($id) => (int) $id);
        $templateIds = collect($hostingerService->getTemplates())->pluck('id')->map(fn ($id) => (int) $id);
        $publicKeyIds = collect($selectedPublicKeyIds ? $hostingerService->getPublicKeys() : [])->pluck('id')->map(fn ($id) => (int) $id);
        $postInstallScriptIds = collect($selectedPostInstallScriptId ? $hostingerService->getPostInstallScripts() : [])->pluck('id')->map(fn ($id) => (int) $id);

        $errors = [];
        if (! $priceIds->contains($input['selected_price_id'])) {
            $errors['selected_price_id'] = 'The selected Hostinger plan or billing period is no longer available.';
        }

        if (! $dataCenterIds->contains($input['selected_data_center_id'])) {
            $errors['selected_data_center_id'] = 'The selected Hostinger data center is no longer available.';
        }

        if (! $templateIds->contains($input['selected_template_id'])) {
            $errors['selected_template_id'] = 'The selected Hostinger operating system is no longer available.';
        }

        if (collect($selectedPublicKeyIds)->contains(fn ($id) => ! $publicKeyIds->contains((int) $id))) {
            $errors['selected_public_key_ids'] = 'One or more selected Hostinger SSH keys are no longer available.';
        }

        if ($selectedPostInstallScriptId && ! $postInstallScriptIds->contains($selectedPostInstallScriptId)) {
            $errors['selected_post_install_script_id'] = 'The selected Hostinger post-install script is no longer available.';
        }

        return $errors;
    }

    private static function templateIncludesApplication(array $template): bool
    {
        return str_contains((string) ($template['name'] ?? ''), ' with ');
    }

    /**
     * The plan size from the KVM plan id (hostingercom-vps-kvm4 is 4), falling back to its CPU count.
     */
    private static function planSize(array $item): int
    {
        if (preg_match('/-vps-kvm(\d+)$/', (string) ($item['id'] ?? ''), $matches) === 1) {
            return (int) $matches[1];
        }

        return (int) ($item['metadata']['cpus'] ?? 0);
    }

    private static function periodInMonths(array $price): float
    {
        $period = (int) ($price['period'] ?? 0);

        return match ($price['period_unit'] ?? 'month') {
            'day' => $period / 30,
            'week' => $period * 7 / 30,
            'year' => $period * 12,
            'none' => PHP_INT_MAX,
            default => $period,
        };
    }

    /**
     * Load an optional Hostinger list. Some tokens cannot read these lists, so a failure must not block the form.
     */
    private static function optionalProviderData(callable $callback): array
    {
        try {
            return $callback();
        } catch (\Throwable $e) {
            report($e);

            return [];
        }
    }
}

<script lang="ts">
    // livewire/server/new/by-vultr.blade.php, step 2 (Livewire\Server\New\ByVultr): the server form of a token.
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import AccountSshKeys from './AccountSshKeys.svelte';
    import BuyButton from './BuyButton.svelte';
    import CloudInitFields from './CloudInitFields.svelte';
    import { extraSshKeysText, numberFormat, text } from './format';
    import ImageScanningSection from './ImageScanningSection.svelte';
    import OptionsSummary from './OptionsSummary.svelte';
    import PrivateKeyField from './PrivateKeyField.svelte';
    import { ProviderForm } from './providerForm.svelte';
    import ProviderLoader from './ProviderLoader.svelte';
    import type { ApiRecord, ProviderFormProps } from './types';

    let props: ProviderFormProps = $props();
    const { form, teamId, selectAnotherTokenUrl } = $derived(props);

    let regions = $state<ApiRecord[]>([]);
    let plans = $state<ApiRecord[]>([]);
    let operatingSystems = $state<ApiRecord[]>([]);
    let sshKeys = $state<ApiRecord[]>([]);

    let region = $state<ListboxValue>(null);
    let plan = $state<ListboxValue>(null);
    let osId = $state<ListboxValue>(null);
    let enableIpv6 = $state(true);
    let disablePublicIpv4 = $state(false);

    // wire:init="loadVultrData"
    const server = new ProviderForm(() => props, (data: Record<string, ApiRecord[]>) => {
        ({ regions, plans, operatingSystems, sshKeys } = data);
    }, 'Vultr API error: Something went wrong.');

    // getAvailablePlansProperty()
    const availablePlans = $derived(region
        ? plans.filter((entry) => !(entry.locations ?? []).length || (entry.locations ?? []).includes(region))
        : plans);

    // getSelectedServerPriceProperty()
    const selectedServerPrice = $derived.by(() => {
        const monthlyCost = plan ? plans.find((entry) => entry.id === plan)?.monthly_cost : undefined;
        return monthlyCost === undefined || monthlyCost === null ? null : `$${numberFormat(monthlyCost, 2)}`;
    });

    // getAdvancedVultrOptionsSummaryProperty()
    const summary = $derived.by(() => {
        const items = extraSshKeysText(server.sshKeyIds);
        if (!enableIpv6) {
            items.push('IPv6 disabled');
        }
        if (disablePublicIpv4) {
            items.push('Public IPv4 disabled');
        }
        if (server.cloudInit.cloud_init_script) {
            items.push('cloud-init');
        }
        return items;
    });

    const regionOptions = $derived(regions.map((entry) => ({ value: entry.id, label: `${entry.city ?? entry.id} · ${entry.country ?? entry.id}` })));
    const planOptions = $derived(availablePlans.map((entry) => {
        const ram = entry.ram === undefined || entry.ram === null ? '?' : numberFormat(entry.ram / 1024, 1);
        const label = `${entry.id} · ${text(entry.vcpu_count)} vCPU · ${ram} GB RAM · ${text(entry.disk)} GB`;
        const hasCost = entry.monthly_cost !== undefined && entry.monthly_cost !== null;
        return { value: entry.id, label: hasCost ? `${label} · $${numberFormat(entry.monthly_cost, 2)}/mo` : label };
    }));
    const osOptions = $derived(operatingSystems.map((entry) => ({ value: entry.id, label: entry.name })));

    // updatedSelectedRegion()
    function regionChanged(): void {
        plan = null;
        server.syncAll();
    }

    function submit(event: SubmitEvent): Promise<void> {
        const { show_cloud_init_script: _hidden, ...cloudInitFields } = server.cloudInit;
        return server.submit(event, {
            selected_region: region,
            selected_plan: plan,
            selected_os_id: osId,
            selectedVultrSshKeyIds: server.sshKeyIds,
            enable_ipv6: enableIpv6,
            disable_public_ipv4: disablePublicIpv4,
            ...cloudInitFields,
        });
    }
</script>

<ProviderLoader providerLabel="Vultr" loadingDescription="Fetching regions, plans, operating systems, and account resources."
    loading={server.loading} error={server.loadError} {selectAnotherTokenUrl}>
    <form onsubmit={submit} class="flex flex-col gap-6">
        <SettingsSection title="Vultr server"
            description="Choose the region, plan, operating system, and Coolify SSH key.">
            {#snippet actions()}
                <BuyButton price={selectedServerPrice} disabled={!server.privateKeyId} />
            {/snippet}

            <div class="grid gap-4 lg:grid-cols-2">
                <div class="lg:col-span-2">
                    <Input id="server_name" label="Server name" bind:value={server.name} dirty={server.name !== server.synced.name}
                        error={server.errors.server_name} helper="A friendly name shown in Coolify." />
                </div>
                <Listbox id="selected_region" label="Region" required bind:value={region} onchange={regionChanged}
                    error={server.errors.selected_region} placeholder="Select a region" options={regionOptions} />
                <Listbox id="selected_plan" label="Plan" required bind:value={plan} onchange={server.syncAll}
                    disabled={!region} error={server.errors.selected_plan} placeholder="Select a plan"
                    options={planOptions} />
                <Listbox id="selected_os_id" label="Operating system" required bind:value={osId}
                    error={server.errors.selected_os_id} placeholder="Select an operating system" options={osOptions} />
                <PrivateKeyField bind:privateKeys={server.privateKeys} bind:value={server.privateKeyId} error={server.errors.private_key_id} {teamId} urls={form.urls}
                    helper="This key is added to the Vultr server automatically." />
            </div>
        </SettingsSection>

        <SettingsSection title="Advanced options"
            description="Provider SSH keys, networking, and cloud-init.">
            <OptionsSummary items={summary} />

            <div class="flex flex-col gap-4">
                <AccountSshKeys id="selectedVultrSshKeyIds" providerLabel="Vultr" bind:value={server.sshKeyIds} error={server.errors.selectedVultrSshKeyIds}
                    keys={sshKeys.map((sshKey) => ({ value: sshKey.id, label: sshKey.name }))} />

                <div class="grid justify-items-start gap-3 lg:grid-cols-2">
                    <Checkbox id="enable_ipv6" label="Enable IPv6" bind:checked={enableIpv6} />
                    <Checkbox id="disable_public_ipv4" label="Disable public IPv4" bind:checked={disablePublicIpv4} />
                </div>

                <CloudInitFields bind:state={server.cloudInit} scripts={form.cloudInitScripts} scriptUrl={form.urls.cloudInitScript} {teamId}
                    alwaysShown clearsNameWhenUnsaved={false} errors={server.errors} synced={server.synced.cloudInit} onlive={server.syncAll} />
            </div>
        </SettingsSection>
        <ImageScanningSection bind:value={server.scanImages} />
    </form>
</ProviderLoader>

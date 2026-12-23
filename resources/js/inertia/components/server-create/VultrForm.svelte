<script lang="ts">
    // livewire/server/new/by-vultr.blade.php, step 2 (Livewire\Server\New\ByVultr): the server form of a token.
    import { onMount } from 'svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { requestCreate, withTeam } from './api';
    import CloudInitFields, { emptyCloudInit, type CloudInitState } from './CloudInitFields.svelte';
    import { numberFormat, plural, text } from './format';
    import ImageScanningSection from './ImageScanningSection.svelte';
    import OptionsSummary from './OptionsSummary.svelte';
    import PrivateKeyField from './PrivateKeyField.svelte';
    import ProviderLoader from './ProviderLoader.svelte';
    import type { ApiRecord, ProviderFormProps } from './types';

    let { form, teamId, selectAnotherTokenUrl }: ProviderFormProps = $props();

    let loading = $state(true);
    let loadError = $state<string | null>(null);
    let regions = $state<ApiRecord[]>([]);
    let plans = $state<ApiRecord[]>([]);
    let operatingSystems = $state<ApiRecord[]>([]);
    let sshKeys = $state<ApiRecord[]>([]);

    // svelte-ignore state_referenced_locally
    let privateKeys = $state(form.privateKeys);
    // svelte-ignore state_referenced_locally
    let serverName = $state(form.serverName);
    let region = $state<ListboxValue>(null);
    let plan = $state<ListboxValue>(null);
    let osId = $state<ListboxValue>(null);
    // svelte-ignore state_referenced_locally
    let privateKeyId = $state<ListboxValue>(privateKeys[0]?.value ?? null);
    let sshKeyIds = $state<ListboxValue>([]);
    let enableIpv6 = $state(true);
    let disablePublicIpv4 = $state(false);
    let cloudInit = $state<CloudInitState>(emptyCloudInit());
    // svelte-ignore state_referenced_locally
    let scanImages = $state<ListboxValue>(form.scanImages);
    let errors = $state<Record<string, string>>({});
    let submitting = $state(false);
    // The values that Livewire last received, for wire:dirty.
    // svelte-ignore state_referenced_locally
    let synced = $state({ serverName: form.serverName, cloudInit: emptyCloudInit() });

    function syncAll(): void {
        synced = { serverName, cloudInit: { ...cloudInit } };
    }

    // wire:init="loadVultrData"
    // Once per mounted form: a reload of the page props must not load the lists again.
    onMount(() => {
        requestCreate<{ data?: ApiRecord; error?: string }>(withTeam(form.urls.data, teamId)).then((answer) => {
            if (answer?.data) {
                ({ regions, plans, operatingSystems, sshKeys } = answer.data as Record<string, ApiRecord[]>);
            } else {
                loadError = answer?.error ?? 'Vultr API error: Something went wrong.';
            }
            loading = false;
        });
    });

    // getAvailablePlansProperty()
    const availablePlans = $derived(region
        ? plans.filter((entry) => !(entry.locations ?? []).length || (entry.locations ?? []).includes(region))
        : plans);

    // getSelectedServerPriceProperty()
    const selectedServerPrice = $derived.by(() => {
        const monthlyCost = plan ? plans.find((entry) => entry.id === plan)?.monthly_cost : undefined;
        return monthlyCost === undefined || monthlyCost === null ? null : `$${numberFormat(monthlyCost, 2)}`;
    });

    const count = (value: ListboxValue): number => (Array.isArray(value) ? value.length : 0);
    // getAdvancedVultrOptionsSummaryProperty()
    const summary = $derived.by(() => {
        const items: string[] = [];
        if (count(sshKeyIds) > 0) {
            items.push(`${count(sshKeyIds)} extra SSH ${plural('key', count(sshKeyIds))}`);
        }
        if (!enableIpv6) {
            items.push('IPv6 disabled');
        }
        if (disablePublicIpv4) {
            items.push('Public IPv4 disabled');
        }
        if (cloudInit.cloud_init_script) {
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
        syncAll();
    }

    async function submit(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        if (submitting) {
            return;
        }
        submitting = true;
        const { show_cloud_init_script: _hidden, ...cloudInitFields } = cloudInit;
        const answer = await requestCreate(form.urls.store, {
            data: {
                teamId,
                server_name: serverName,
                selected_region: region,
                selected_plan: plan,
                selected_os_id: osId,
                private_key_id: privateKeyId,
                selectedVultrSshKeyIds: sshKeyIds,
                enable_ipv6: enableIpv6,
                disable_public_ipv4: disablePublicIpv4,
                ...cloudInitFields,
                scan_images: scanImages,
            },
        });
        submitting = false;
        if (answer) {
            syncAll();
            errors = answer.errors ?? {};
        }
    }
</script>

<ProviderLoader providerLabel="Vultr" loadingDescription="Fetching regions, plans, operating systems, and account resources."
    {loading} error={loadError} {selectAnotherTokenUrl}>
    <form onsubmit={submit} class="flex flex-col gap-6">
        <SettingsSection title="Vultr server"
            description="Choose the region, plan, operating system, and Coolify SSH key.">
            {#snippet actions()}
                <button type="submit"
                    class="button button-highlighted"
                    disabled={!privateKeyId}>
                    Buy and create
                    {#if selectedServerPrice}
                        <span class="opacity-70">· {selectedServerPrice}/mo</span>
                    {/if}
                </button>
            {/snippet}

            <div class="grid gap-4 lg:grid-cols-2">
                <div class="lg:col-span-2">
                    <Input id="server_name" label="Server name" bind:value={serverName} dirty={serverName !== synced.serverName}
                        error={errors.server_name} helper="A friendly name shown in Coolify." />
                </div>
                <Listbox id="selected_region" label="Region" required bind:value={region} onchange={regionChanged}
                    error={errors.selected_region} placeholder="Select a region" options={regionOptions} />
                <Listbox id="selected_plan" label="Plan" required bind:value={plan} onchange={syncAll}
                    disabled={!region} error={errors.selected_plan} placeholder="Select a plan"
                    options={planOptions} />
                <Listbox id="selected_os_id" label="Operating system" required bind:value={osId}
                    error={errors.selected_os_id} placeholder="Select an operating system" options={osOptions} />
                <PrivateKeyField bind:privateKeys bind:value={privateKeyId} error={errors.private_key_id} {teamId} urls={form.urls}
                    helper="This key is added to the Vultr server automatically." />
            </div>
        </SettingsSection>

        <SettingsSection title="Advanced options"
            description="Provider SSH keys, networking, and cloud-init.">
            <OptionsSummary items={summary} />

            <div class="flex flex-col gap-4">
                <Listbox label="Extra SSH keys" id="selectedVultrSshKeyIds" bind:value={sshKeyIds} error={errors.selectedVultrSshKeyIds}
                    helper="Existing keys from the Vultr account." multiple searchable
                    disabled={sshKeys.length === 0} searchPlaceholder="Search SSH keys…"
                    placeholder={sshKeys.length ? 'Select SSH keys' : 'No account keys found'}
                    options={sshKeys.map((sshKey) => ({ value: sshKey.id, label: sshKey.name }))} />

                <div class="grid justify-items-start gap-3 lg:grid-cols-2">
                    <Checkbox id="enable_ipv6" label="Enable IPv6" bind:checked={enableIpv6} />
                    <Checkbox id="disable_public_ipv4" label="Disable public IPv4" bind:checked={disablePublicIpv4} />
                </div>

                <CloudInitFields bind:state={cloudInit} scripts={form.cloudInitScripts} scriptUrl={form.urls.cloudInitScript} {teamId}
                    alwaysShown clearsNameWhenUnsaved={false} {errors} synced={synced.cloudInit} onlive={syncAll} />
            </div>
        </SettingsSection>
        <ImageScanningSection bind:value={scanImages} />
    </form>
</ProviderLoader>

<script lang="ts">
    // livewire/server/new/by-hetzner.blade.php, step 2 (Livewire\Server\New\ByHetzner): the server form of a token.
    import { onMount } from 'svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { requestCreate, withTeam } from './api';
    import CloudInitFields, { emptyCloudInit, hasCloudInit, type CloudInitState } from './CloudInitFields.svelte';
    import { numberFormat, plural, text } from './format';
    import ImageScanningSection from './ImageScanningSection.svelte';
    import OptionsSummary from './OptionsSummary.svelte';
    import PrivateKeyField from './PrivateKeyField.svelte';
    import ProviderLoader from './ProviderLoader.svelte';
    import type { ApiRecord, ProviderFormProps } from './types';

    let { form, teamId, selectAnotherTokenUrl }: ProviderFormProps = $props();

    let loading = $state(true);
    let loadError = $state<string | null>(null);
    let locations = $state<ApiRecord[]>([]);
    let serverTypes = $state<ApiRecord[]>([]);
    let images = $state<ApiRecord[]>([]);
    let sshKeys = $state<ApiRecord[]>([]);
    let firewalls = $state<ApiRecord[]>([]);
    let networks = $state<ApiRecord[]>([]);

    // svelte-ignore state_referenced_locally
    let privateKeys = $state(form.privateKeys);
    // svelte-ignore state_referenced_locally
    let serverName = $state(form.serverName);
    let location = $state<ListboxValue>(null);
    let serverType = $state<ListboxValue>(null);
    let image = $state<ListboxValue>(null);
    // svelte-ignore state_referenced_locally
    let privateKeyId = $state<ListboxValue>(privateKeys[0]?.value ?? null);
    let sshKeyIds = $state<ListboxValue>([]);
    let firewallIds = $state<ListboxValue>([]);
    let networkIds = $state<ListboxValue>([]);
    let enableIpv4 = $state(true);
    let enableIpv6 = $state(true);
    let enableBackups = $state(false);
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

    // wire:init="loadHetznerData"
    // Once per mounted form: a reload of the page props must not load the lists again.
    onMount(() => {
        requestCreate<{ data?: ApiRecord; error?: string }>(withTeam(form.urls.data, teamId)).then((answer) => {
            if (answer?.data) {
                ({ locations, serverTypes, images, sshKeys, firewalls, networks } = answer.data as Record<string, ApiRecord[]>);
            } else {
                loadError = answer?.error ?? 'Hetzner API error: Something went wrong.';
            }
            loading = false;
        });
    });

    // getCpuVendorInfo() is not shown; isServerTypeOutOfStock()
    function outOfStock(type: ApiRecord): boolean {
        const typeLocation = (type.locations ?? []).find((entry: ApiRecord) => entry.name === location);
        return (typeLocation?.available ?? true) === false;
    }

    // getAvailableServerTypesProperty()
    const availableServerTypes = $derived.by(() => {
        if (!location) {
            return [];
        }
        return serverTypes
            .filter((type) => Array.isArray(type.locations) && type.locations.some((entry: ApiRecord) => entry.name === location))
            .map((type): ApiRecord => ({ ...type, out_of_stock: outOfStock(type) }))
            .sort((a, b) => Number(a.out_of_stock) - Number(b.out_of_stock));
    });

    // getAvailableImagesProperty()
    const availableImages = $derived.by(() => {
        if (!serverType) {
            return images;
        }
        const type = serverTypes.find((entry) => entry.name === serverType);
        if (!type || type.architecture === undefined || type.architecture === null) {
            return images;
        }
        return images.filter((entry) => (entry.architecture ?? null) === type.architecture);
    });

    const isAttachable = (network: ApiRecord, zone?: string): boolean =>
        (network.subnets ?? []).some((subnet: ApiRecord) => ['cloud', 'server'].includes(subnet.type ?? null) && (zone === undefined || (subnet.network_zone ?? null) === zone));

    // getAvailableNetworksProperty()
    const availableNetworks = $derived.by(() => {
        const attachable = networks.filter((network) => isAttachable(network));
        if (!location) {
            return attachable;
        }
        const zone = locations.find((entry) => entry.name === location)?.network_zone;
        if (!zone) {
            return attachable;
        }
        return attachable.filter((network) => isAttachable(network, zone));
    });

    const selectedServerTypeRecord = $derived(serverType ? serverTypes.find((entry) => entry.name === serverType) : undefined);
    // getSelectedServerPriceProperty()
    const selectedServerPrice = $derived.by(() => {
        const gross = selectedServerTypeRecord?.prices?.[0]?.price_monthly?.gross;
        return gross === undefined || gross === null ? null : `€${numberFormat(gross, 2)}`;
    });

    const count = (value: ListboxValue): number => (Array.isArray(value) ? value.length : 0);
    // getAdvancedHetznerOptionsSummaryProperty()
    const summary = $derived.by(() => {
        const items: string[] = [];
        if (count(sshKeyIds) > 0) {
            items.push(`${count(sshKeyIds)} extra SSH ${plural('key', count(sshKeyIds))}`);
        }
        if (count(firewallIds) > 0) {
            items.push(`${count(firewallIds)} ${plural('firewall', count(firewallIds))}`);
        }
        if (count(networkIds) > 0) {
            items.push(`${count(networkIds)} private ${plural('network', count(networkIds))}`);
        }
        if (enableBackups) {
            items.push('Backups on');
        }
        if (!enableIpv4 || !enableIpv6) {
            items.push([enableIpv4 ? 'IPv4' : null, enableIpv6 ? 'IPv6' : null].filter(Boolean).join(' + ') || 'No public IP');
        }
        if (hasCloudInit(cloudInit)) {
            items.push('Cloud-init');
        }
        return items;
    });

    const locationOptions = $derived(locations.map((entry) => ({ value: entry.name, label: `${entry.city} · ${entry.country}` })));
    const serverTypeOptions = $derived(availableServerTypes.map((type) => {
        const price = type.prices?.[0]?.price_monthly?.gross;
        let label = `${type.description ?? type.name} · ${text(type.cores)} vCPU · ${text(type.memory)} GB RAM · ${text(type.disk)} GB`;
        label = price ? `${label} · €${numberFormat(price, 2)}/mo` : label;
        return { value: type.name, label: type.out_of_stock ? `${label} · Out of stock` : label, disabled: type.out_of_stock };
    }));
    const imageOptions = $derived(availableImages.map((entry) => ({
        value: entry.id,
        label: `${entry.description ?? entry.name}${entry.architecture !== undefined && entry.architecture !== null ? ` · ${entry.architecture}` : ''}`,
    })));

    // updatedSelectedLocation()
    function locationChanged(): void {
        serverType = null;
        image = null;
        const available = new Set(availableNetworks.map((network) => network.id));
        networkIds = (Array.isArray(networkIds) ? networkIds : []).filter((id) => available.has(id));
        syncAll();
    }

    // updatedSelectedServerType()
    function serverTypeChanged(): void {
        image = null;
        syncAll();
    }

    async function submit(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        if (submitting) {
            return;
        }
        submitting = true;
        const answer = await requestCreate(form.urls.store, {
            data: {
                teamId,
                server_name: serverName,
                selected_location: location,
                selected_server_type: serverType,
                selected_image: image,
                private_key_id: privateKeyId,
                selectedHetznerSshKeyIds: sshKeyIds,
                selectedHetznerFirewallIds: firewallIds,
                selectedHetznerNetworkIds: networkIds,
                enable_ipv4: enableIpv4,
                enable_ipv6: enableIpv6,
                enable_backups: enableBackups,
                ...cloudInit,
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

<ProviderLoader providerLabel="Hetzner" loadingDescription="Fetching locations, server types, images, and account resources."
    {loading} error={loadError} {selectAnotherTokenUrl}>
    <form onsubmit={submit} class="flex flex-col gap-6">
        <SettingsSection title="Hetzner server"
            description="Choose the location, hardware, operating system, and Coolify SSH key.">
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
                <Listbox id="selected_location" label="Location" required bind:value={location} onchange={locationChanged}
                    error={errors.selected_location} placeholder="Select a location" options={locationOptions} />
                <Listbox id="selected_server_type" label="Server type" required bind:value={serverType} onchange={serverTypeChanged}
                    disabled={!location} error={errors.selected_server_type} placeholder="Select a server type"
                    options={serverTypeOptions} />
                <Listbox id="selected_image" label="Image" required bind:value={image}
                    disabled={!serverType} error={errors.selected_image} placeholder="Select an image"
                    options={imageOptions} />
                <PrivateKeyField bind:privateKeys bind:value={privateKeyId} error={errors.private_key_id} {teamId} urls={form.urls}
                    helper="This key is added to the Hetzner server automatically." />
            </div>
        </SettingsSection>

        <SettingsSection title="Advanced options"
            description="Provider SSH keys, networking, backups, and cloud-init.">
            <OptionsSummary items={summary} />

            <div class="flex flex-col gap-4">
                <Listbox label="Extra SSH keys" id="selectedHetznerSshKeyIds" bind:value={sshKeyIds} error={errors.selectedHetznerSshKeyIds}
                    helper="Existing keys from the Hetzner account." multiple searchable
                    disabled={sshKeys.length === 0} searchPlaceholder="Search SSH keys…"
                    placeholder={sshKeys.length ? 'Select SSH keys' : 'No account keys found'}
                    options={sshKeys.map((sshKey) => ({ value: sshKey.id, label: sshKey.name }))} />

                <div class="grid gap-4 lg:grid-cols-2">
                    <Listbox label="Firewalls" id="selectedHetznerFirewallIds" bind:value={firewallIds} error={errors.selectedHetznerFirewallIds}
                        multiple searchable disabled={firewalls.length === 0}
                        searchPlaceholder="Search firewalls…"
                        placeholder={firewalls.length ? 'Select firewalls' : 'No firewalls found'}
                        options={firewalls.map((firewall) => ({ value: firewall.id, label: firewall.name }))} />
                    <Listbox label="Private networks" id="selectedHetznerNetworkIds" bind:value={networkIds} error={errors.selectedHetznerNetworkIds}
                        multiple searchable disabled={availableNetworks.length === 0}
                        searchPlaceholder="Search networks…"
                        placeholder={availableNetworks.length ? 'Select networks' : 'No compatible networks'}
                        options={availableNetworks.map((network) => ({ value: network.id, label: network.name, description: network.ip_range }))} />
                </div>

                <div class="grid justify-items-start gap-3 lg:grid-cols-3">
                    <Checkbox id="enable_ipv4" label="Enable IPv4" bind:checked={enableIpv4} />
                    <Checkbox id="enable_ipv6" label="Enable IPv6" bind:checked={enableIpv6} />
                    <Checkbox id="enable_backups" label="Enable Hetzner backups" bind:checked={enableBackups}
                        helper="Adds 20% to the provider server price." />
                </div>

                <CloudInitFields bind:state={cloudInit} scripts={form.cloudInitScripts} scriptUrl={form.urls.cloudInitScript} {teamId}
                    {errors} synced={synced.cloudInit} onlive={syncAll} />
            </div>
        </SettingsSection>
        <ImageScanningSection bind:value={scanImages} />
    </form>
</ProviderLoader>

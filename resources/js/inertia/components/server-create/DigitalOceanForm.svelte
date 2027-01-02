<script lang="ts">
    // livewire/server/new/by-digital-ocean.blade.php, step 2 (Livewire\Server\New\ByDigitalOcean): the Droplet form of a token.
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import AccountSshKeys from './AccountSshKeys.svelte';
    import BuyButton from './BuyButton.svelte';
    import CloudInitFields, { hasCloudInit } from './CloudInitFields.svelte';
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
    let sizes = $state<ApiRecord[]>([]);
    let images = $state<ApiRecord[]>([]);
    let sshKeys = $state<ApiRecord[]>([]);

    let region = $state<ListboxValue>(null);
    let size = $state<ListboxValue>(null);
    let image = $state<ListboxValue>(null);
    let enableIpv6 = $state(true);
    let monitoring = $state(true);

    // wire:init="loadDigitalOceanData"
    const server = new ProviderForm(() => props, (data: Record<string, ApiRecord[]>) => {
        ({ regions, sizes, images, sshKeys } = data);
    }, 'DigitalOcean API error: Something went wrong.');

    const inRegion = (entry: ApiRecord): boolean => (entry.regions ?? []).includes(region);
    // getAvailableSizesProperty(), getAvailableImagesProperty()
    const availableSizes = $derived(region ? sizes.filter(inRegion) : sizes);
    const availableImages = $derived(region ? images.filter(inRegion) : images);

    // getSelectedDropletPriceProperty()
    const selectedDropletPrice = $derived.by(() => {
        const priceMonthly = size ? sizes.find((entry) => entry.slug === size)?.price_monthly : undefined;
        return priceMonthly === undefined || priceMonthly === null ? null : `$${numberFormat(priceMonthly, 2)}`;
    });

    // getAdvancedDigitalOceanOptionsSummaryProperty()
    const summary = $derived.by(() => {
        const items = extraSshKeysText(server.sshKeyIds);
        if (!enableIpv6) {
            items.push('IPv4 only');
        }
        if (!monitoring) {
            items.push('Monitoring off');
        }
        if (hasCloudInit(server.cloudInit)) {
            items.push('Cloud-init');
        }
        return items;
    });

    const isSet = (value: unknown): boolean => value !== undefined && value !== null;
    const regionOptions = $derived(regions.map((entry) => ({ value: entry.slug, label: entry.name ?? entry.slug })));
    const sizeOptions = $derived(availableSizes.map((entry) => {
        const label = `${entry.slug} · ${text(entry.memory)} MB RAM · ${text(entry.vcpus)} vCPU${isSet(entry.disk) ? ` · ${entry.disk} GB` : ''}`;
        return { value: entry.slug, label: isSet(entry.price_monthly) ? `${label} · $${numberFormat(entry.price_monthly, 2)}/mo` : label };
    }));
    const imageOptions = $derived(availableImages.map((entry) => ({
        value: entry.slug ?? entry.id,
        label: `${entry.distribution ?? ''} ${entry.name ?? entry.slug ?? entry.id}`.trim(),
    })));

    // updatedSelectedRegion()
    function regionChanged(): void {
        size = null;
        image = null;
        server.syncAll();
    }

    // updatedSelectedSize()
    function sizeChanged(): void {
        image = null;
        server.syncAll();
    }

    function submit(event: SubmitEvent): Promise<void> {
        return server.submit(event, {
            selected_region: region,
            selected_size: size,
            selected_image: image,
            selectedDigitalOceanSshKeyIds: server.sshKeyIds,
            enable_ipv6: enableIpv6,
            monitoring,
            ...server.cloudInit,
        });
    }
</script>

<ProviderLoader providerLabel="DigitalOcean" loadingDescription="Fetching regions, sizes, images, and account resources."
    loading={server.loading} error={server.loadError} {selectAnotherTokenUrl}>
    <form onsubmit={submit} class="flex flex-col gap-6">
        <SettingsSection title="DigitalOcean Droplet"
            description="Choose the region, size, image, and Coolify SSH key.">
            {#snippet actions()}
                <BuyButton price={selectedDropletPrice} disabled={!server.privateKeyId} />
            {/snippet}

            <div class="grid gap-4 lg:grid-cols-2">
                <div class="lg:col-span-2">
                    <Input id="server_name" label="Server name" bind:value={server.name} dirty={server.name !== server.synced.name}
                        error={server.errors.server_name} helper="A friendly name shown in Coolify." />
                </div>
                <Listbox id="selected_region" label="Region" required bind:value={region} onchange={regionChanged}
                    error={server.errors.selected_region} placeholder="Select a region" options={regionOptions} />
                <Listbox id="selected_size" label="Size" required bind:value={size} onchange={sizeChanged}
                    disabled={!region} error={server.errors.selected_size} placeholder="Select a size"
                    options={sizeOptions} />
                <Listbox id="selected_image" label="Image" required bind:value={image}
                    disabled={!size} error={server.errors.selected_image} placeholder="Select an image"
                    options={imageOptions} />
                <PrivateKeyField bind:privateKeys={server.privateKeys} bind:value={server.privateKeyId} error={server.errors.private_key_id} {teamId} urls={form.urls}
                    helper="This key is added to the Droplet automatically." />
            </div>
        </SettingsSection>

        <SettingsSection title="Advanced options"
            description="Provider SSH keys, networking, monitoring, and cloud-init.">
            <OptionsSummary items={summary} />

            <div class="flex flex-col gap-4">
                <AccountSshKeys id="selectedDigitalOceanSshKeyIds" providerLabel="DigitalOcean" bind:value={server.sshKeyIds} error={server.errors.selectedDigitalOceanSshKeyIds}
                    keys={sshKeys.map((sshKey) => ({ value: sshKey.id, label: sshKey.name ?? sshKey.fingerprint }))} />

                <div class="grid justify-items-start gap-3 lg:grid-cols-2">
                    <Checkbox id="enable_ipv6" label="Enable IPv6" bind:checked={enableIpv6} />
                    <Checkbox id="monitoring" label="Enable DigitalOcean monitoring" bind:checked={monitoring} />
                </div>

                <CloudInitFields bind:state={server.cloudInit} scripts={form.cloudInitScripts} scriptUrl={form.urls.cloudInitScript} {teamId}
                    errors={server.errors} synced={server.synced.cloudInit} onlive={server.syncAll} />
            </div>
        </SettingsSection>
        <ImageScanningSection bind:value={server.scanImages} />
    </form>
</ProviderLoader>

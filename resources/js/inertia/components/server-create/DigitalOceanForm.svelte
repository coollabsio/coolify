<script lang="ts">
    // livewire/server/new/by-digital-ocean.blade.php, step 2 (Livewire\Server\New\ByDigitalOcean): the Droplet form of a token.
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
    let regions = $state<ApiRecord[]>([]);
    let sizes = $state<ApiRecord[]>([]);
    let images = $state<ApiRecord[]>([]);
    let sshKeys = $state<ApiRecord[]>([]);

    // svelte-ignore state_referenced_locally
    let privateKeys = $state(form.privateKeys);
    // svelte-ignore state_referenced_locally
    let serverName = $state(form.serverName);
    let region = $state<ListboxValue>(null);
    let size = $state<ListboxValue>(null);
    let image = $state<ListboxValue>(null);
    // svelte-ignore state_referenced_locally
    let privateKeyId = $state<ListboxValue>(privateKeys[0]?.value ?? null);
    let sshKeyIds = $state<ListboxValue>([]);
    let enableIpv6 = $state(true);
    let monitoring = $state(true);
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

    // wire:init="loadDigitalOceanData"
    // Once per mounted form: a reload of the page props must not load the lists again.
    onMount(() => {
        requestCreate<{ data?: ApiRecord; error?: string }>(withTeam(form.urls.data, teamId)).then((answer) => {
            if (answer?.data) {
                ({ regions, sizes, images, sshKeys } = answer.data as Record<string, ApiRecord[]>);
            } else {
                loadError = answer?.error ?? 'DigitalOcean API error: Something went wrong.';
            }
            loading = false;
        });
    });

    const inRegion = (entry: ApiRecord): boolean => (entry.regions ?? []).includes(region);
    // getAvailableSizesProperty(), getAvailableImagesProperty()
    const availableSizes = $derived(region ? sizes.filter(inRegion) : sizes);
    const availableImages = $derived(region ? images.filter(inRegion) : images);

    // getSelectedDropletPriceProperty()
    const selectedDropletPrice = $derived.by(() => {
        const priceMonthly = size ? sizes.find((entry) => entry.slug === size)?.price_monthly : undefined;
        return priceMonthly === undefined || priceMonthly === null ? null : `$${numberFormat(priceMonthly, 2)}`;
    });

    const count = (value: ListboxValue): number => (Array.isArray(value) ? value.length : 0);
    // getAdvancedDigitalOceanOptionsSummaryProperty()
    const summary = $derived.by(() => {
        const items: string[] = [];
        if (count(sshKeyIds) > 0) {
            items.push(`${count(sshKeyIds)} extra SSH ${plural('key', count(sshKeyIds))}`);
        }
        if (!enableIpv6) {
            items.push('IPv4 only');
        }
        if (!monitoring) {
            items.push('Monitoring off');
        }
        if (hasCloudInit(cloudInit)) {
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
        syncAll();
    }

    // updatedSelectedSize()
    function sizeChanged(): void {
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
                selected_region: region,
                selected_size: size,
                selected_image: image,
                private_key_id: privateKeyId,
                selectedDigitalOceanSshKeyIds: sshKeyIds,
                enable_ipv6: enableIpv6,
                monitoring,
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

<ProviderLoader providerLabel="DigitalOcean" loadingDescription="Fetching regions, sizes, images, and account resources."
    {loading} error={loadError} {selectAnotherTokenUrl}>
    <form onsubmit={submit} class="flex flex-col gap-6">
        <SettingsSection title="DigitalOcean Droplet"
            description="Choose the region, size, image, and Coolify SSH key.">
            {#snippet actions()}
                <button type="submit"
                    class="button button-highlighted"
                    disabled={!privateKeyId}>
                    Buy and create
                    {#if selectedDropletPrice}
                        <span class="opacity-70">· {selectedDropletPrice}/mo</span>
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
                <Listbox id="selected_size" label="Size" required bind:value={size} onchange={sizeChanged}
                    disabled={!region} error={errors.selected_size} placeholder="Select a size"
                    options={sizeOptions} />
                <Listbox id="selected_image" label="Image" required bind:value={image}
                    disabled={!size} error={errors.selected_image} placeholder="Select an image"
                    options={imageOptions} />
                <PrivateKeyField bind:privateKeys bind:value={privateKeyId} error={errors.private_key_id} {teamId} urls={form.urls}
                    helper="This key is added to the Droplet automatically." />
            </div>
        </SettingsSection>

        <SettingsSection title="Advanced options"
            description="Provider SSH keys, networking, monitoring, and cloud-init.">
            <OptionsSummary items={summary} />

            <div class="flex flex-col gap-4">
                <Listbox label="Extra SSH keys" id="selectedDigitalOceanSshKeyIds" bind:value={sshKeyIds} error={errors.selectedDigitalOceanSshKeyIds}
                    helper="Existing keys from the DigitalOcean account." multiple searchable
                    disabled={sshKeys.length === 0} searchPlaceholder="Search SSH keys…"
                    placeholder={sshKeys.length ? 'Select SSH keys' : 'No account keys found'}
                    options={sshKeys.map((sshKey) => ({ value: sshKey.id, label: sshKey.name ?? sshKey.fingerprint }))} />

                <div class="grid justify-items-start gap-3 lg:grid-cols-2">
                    <Checkbox id="enable_ipv6" label="Enable IPv6" bind:checked={enableIpv6} />
                    <Checkbox id="monitoring" label="Enable DigitalOcean monitoring" bind:checked={monitoring} />
                </div>

                <CloudInitFields bind:state={cloudInit} scripts={form.cloudInitScripts} scriptUrl={form.urls.cloudInitScript} {teamId}
                    {errors} synced={synced.cloudInit} onlive={syncAll} />
            </div>
        </SettingsSection>
        <ImageScanningSection bind:value={scanImages} />
    </form>
</ProviderLoader>

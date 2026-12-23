<script lang="ts">
    // livewire/server/new/by-hostinger.blade.php, step 2 (Livewire\Server\New\ByHostinger): the VPS purchase form of a token.
    import { onMount } from 'svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxOption, type ListboxValue } from '@/components/ui/Listbox.svelte';
    import LoadingOnButton from '@/components/ui/LoadingOnButton.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { requestCreate, withTeam } from './api';
    import ImageScanningSection from './ImageScanningSection.svelte';
    import PrivateKeyField from './PrivateKeyField.svelte';
    import ProviderLoader from './ProviderLoader.svelte';
    import type { ApiRecord, ProviderFormProps } from './types';

    type HostingerData = {
        dataCenters: ApiRecord[];
        osTemplates: ApiRecord[];
        appTemplates: ApiRecord[];
        defaultTemplateId: number | null;
        prices: ListboxOption[];
        publicKeys: ApiRecord[];
        postInstallScripts: ApiRecord[];
    };

    let { form, teamId, selectAnotherTokenUrl }: ProviderFormProps = $props();

    let loading = $state(true);
    let loadError = $state<string | null>(null);
    let data = $state<HostingerData>({ dataCenters: [], osTemplates: [], appTemplates: [], defaultTemplateId: null, prices: [], publicKeys: [], postInstallScripts: [] });

    // svelte-ignore state_referenced_locally
    let privateKeys = $state(form.privateKeys);
    // svelte-ignore state_referenced_locally
    let serverName = $state(form.serverName);
    let dataCenterId = $state<ListboxValue>(null);
    let priceId = $state<ListboxValue>(null);
    let osTemplateId = $state<ListboxValue>(null);
    let appTemplateId = $state<ListboxValue>(null);
    let templateId = $state<ListboxValue>(null);
    // svelte-ignore state_referenced_locally
    let privateKeyId = $state<ListboxValue>(privateKeys[0]?.value ?? null);
    let enableBackups = $state(false);
    let publicKeyIds = $state<ListboxValue>([]);
    let postInstallScriptId = $state<ListboxValue>(null);
    // svelte-ignore state_referenced_locally
    let scanImages = $state<ListboxValue>(form.scanImages);
    let errors = $state<Record<string, string>>({});
    let submitting = $state(false);
    // The value that Livewire last received, for wire:dirty.
    // svelte-ignore state_referenced_locally
    let syncedServerName = $state(form.serverName);

    // wire:init="loadHostingerData", then selectDefaultTemplate().
    // Once per mounted form: a reload of the page props must not load the lists again.
    onMount(() => {
        requestCreate<{ data?: HostingerData; error?: string }>(withTeam(form.urls.data, teamId)).then((answer) => {
            if (answer?.data) {
                data = answer.data;
                if (templateId === null && data.defaultTemplateId !== null) {
                    osTemplateId = templateId = data.defaultTemplateId;
                }
            } else {
                loadError = answer?.error ?? 'Something went wrong.';
            }
            loading = false;
        });
    });

    const isBlank = (value: ListboxValue): boolean => value === null || value === '';

    // updatedSelectedOsTemplateId()
    function osTemplateChanged(): void {
        if (!isBlank(osTemplateId)) {
            appTemplateId = null;
        }
        templateId = !isBlank(osTemplateId) ? osTemplateId : appTemplateId;
        syncedServerName = serverName;
    }

    // updatedSelectedAppTemplateId()
    function appTemplateChanged(): void {
        if (!isBlank(appTemplateId)) {
            osTemplateId = null;
        }
        templateId = !isBlank(appTemplateId) ? appTemplateId : osTemplateId;
        syncedServerName = serverName;
    }

    const dataCenterOptions = $derived(data.dataCenters.map((entry) => ({
        value: entry.id,
        label: `${entry.city ?? entry.name ?? entry.id}${entry.location ? ` · ${String(entry.location).toUpperCase()}` : ''}`,
    })));
    const templateOption = (template: ApiRecord): ListboxOption => ({ value: template.id, label: template.name ?? template.description ?? template.id });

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
                selected_data_center_id: dataCenterId,
                selected_template_id: templateId,
                selected_price_id: priceId,
                private_key_id: privateKeyId,
                enable_backups: enableBackups,
                selected_public_key_ids: publicKeyIds,
                selected_post_install_script_id: postInstallScriptId,
                scan_images: scanImages,
            },
        });
        submitting = false;
        if (answer) {
            syncedServerName = serverName;
            errors = answer.errors ?? {};
        }
    }
</script>

<ProviderLoader providerLabel="Hostinger" loadingDescription="Fetching data centers, plans, billing periods, and operating systems."
    spinner {loading} error={loadError} {selectAnotherTokenUrl}>
    <form onsubmit={submit} class="flex flex-col gap-6">
        <SettingsSection title="Hostinger server"
            description="Choose the data center, plan, operating system, and Coolify SSH key.">
            {#snippet actions()}
                <button type="submit" class="button button-highlighted"
                    disabled={submitting || !privateKeyId}>
                    Buy and create
                    {#if submitting}
                        <LoadingOnButton />
                    {/if}
                </button>
            {/snippet}

            <div class="grid gap-4 lg:grid-cols-2">
                <div class="lg:col-span-2">
                    <Input id="server_name" label="Server name" bind:value={serverName} dirty={serverName !== syncedServerName}
                        error={errors.server_name} helper="A friendly name shown in Coolify and used as the VPS hostname." />
                </div>
                <Listbox id="selected_data_center_id" label="Data center" required bind:value={dataCenterId}
                    onchange={() => { syncedServerName = serverName; }} error={errors.selected_data_center_id}
                    placeholder="Select a data center" options={dataCenterOptions} />
                <Listbox id="selected_price_id" label="Plan and billing period" required bind:value={priceId}
                    onchange={() => { syncedServerName = serverName; }} disabled={isBlank(dataCenterId)} error={errors.selected_price_id}
                    placeholder="Select a plan" options={data.prices} />
                <Listbox id="selected_os_template_id" label="Operating system" required bind:value={osTemplateId} onchange={osTemplateChanged}
                    disabled={isBlank(priceId)} error={errors.selected_os_template_id ?? errors.selected_template_id}
                    placeholder="Select an operating system" options={data.osTemplates.map(templateOption)} />
                <Listbox id="selected_app_template_id" label="Operating system with application" bind:value={appTemplateId} onchange={appTemplateChanged}
                    disabled={isBlank(priceId)} error={errors.selected_app_template_id}
                    placeholder="Or select an operating system with an application" options={data.appTemplates.map(templateOption)}
                    helper="Replaces the operating system selected above. Applications and panels, such as another Coolify or CyberPanel, can conflict with the Coolify proxy on ports 80 and 443." />
                <PrivateKeyField bind:privateKeys bind:value={privateKeyId} error={errors.private_key_id} {teamId} urls={form.urls}
                    helper="This key is added to the Hostinger VPS automatically." />
            </div>
        </SettingsSection>

        <SettingsSection title="Advanced options"
            description="Provider backups, account SSH keys, and post-install automation.">
            <div class="flex flex-col gap-4">
                <div class="-mx-2.5 grid justify-items-start gap-3 lg:grid-cols-2">
                    <Checkbox id="enable_backups" label="Enable weekly Hostinger backups (extra cost)" bind:checked={enableBackups}
                        helper="Hostinger charges extra for backups. Check the price in hPanel before you enable them." />
                </div>
                <Listbox label="Extra SSH keys" id="selected_public_key_ids" bind:value={publicKeyIds} error={errors.selected_public_key_ids}
                    helper="Existing keys from the Hostinger account." multiple searchable
                    disabled={data.publicKeys.length === 0} searchPlaceholder="Search SSH keys…"
                    placeholder={data.publicKeys.length ? 'Select SSH keys' : 'No account keys found'}
                    options={data.publicKeys.map((publicKey) => ({ value: publicKey.id, label: publicKey.name }))} />
                {#if data.postInstallScripts.length}
                    <Listbox id="selected_post_install_script_id" bind:value={postInstallScriptId} error={errors.selected_post_install_script_id}
                        label="Hostinger post-install script"
                        placeholder="No post-install script" options={data.postInstallScripts.map((script) => ({ value: script.id, label: script.name }))}
                        helper="Hostinger runs this as /post_install after setup and writes output to /post_install.log." />
                {/if}
                <Callout type="warning" title="This purchase is billed by Hostinger">
                    The VPS is purchased with your Hostinger account's default payment method. Review the
                    selected plan and billing period before continuing.
                </Callout>
            </div>
        </SettingsSection>
        <ImageScanningSection bind:value={scanImages} />
    </form>
</ProviderLoader>

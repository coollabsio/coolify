<script lang="ts">
    // livewire/server/new/by-hostinger.blade.php, step 2 (Livewire\Server\New\ByHostinger): the VPS purchase form of a token.
    import Callout from '@/components/ui/Callout.svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxOption, type ListboxValue } from '@/components/ui/Listbox.svelte';
    import LoadingOnButton from '@/components/ui/LoadingOnButton.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import AccountSshKeys from './AccountSshKeys.svelte';
    import ImageScanningSection from './ImageScanningSection.svelte';
    import PrivateKeyField from './PrivateKeyField.svelte';
    import { ProviderForm } from './providerForm.svelte';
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

    let props: ProviderFormProps = $props();
    const { form, teamId, selectAnotherTokenUrl } = $derived(props);

    let data = $state<HostingerData>({ dataCenters: [], osTemplates: [], appTemplates: [], defaultTemplateId: null, prices: [], publicKeys: [], postInstallScripts: [] });

    let dataCenterId = $state<ListboxValue>(null);
    let priceId = $state<ListboxValue>(null);
    let osTemplateId = $state<ListboxValue>(null);
    let appTemplateId = $state<ListboxValue>(null);
    let templateId = $state<ListboxValue>(null);
    let enableBackups = $state(false);
    let postInstallScriptId = $state<ListboxValue>(null);

    // wire:init="loadHostingerData", then selectDefaultTemplate().
    const server = new ProviderForm(() => props, (answer: HostingerData) => {
        data = answer;
        if (templateId === null && data.defaultTemplateId !== null) {
            osTemplateId = templateId = data.defaultTemplateId;
        }
    }, 'Something went wrong.');

    const isBlank = (value: ListboxValue): boolean => value === null || value === '';

    // updatedSelectedOsTemplateId()
    function osTemplateChanged(): void {
        if (!isBlank(osTemplateId)) {
            appTemplateId = null;
        }
        templateId = !isBlank(osTemplateId) ? osTemplateId : appTemplateId;
        server.syncAll();
    }

    // updatedSelectedAppTemplateId()
    function appTemplateChanged(): void {
        if (!isBlank(appTemplateId)) {
            osTemplateId = null;
        }
        templateId = !isBlank(appTemplateId) ? appTemplateId : osTemplateId;
        server.syncAll();
    }

    const dataCenterOptions = $derived(data.dataCenters.map((entry) => ({
        value: entry.id,
        label: `${entry.city ?? entry.name ?? entry.id}${entry.location ? ` · ${String(entry.location).toUpperCase()}` : ''}`,
    })));
    const templateOption = (template: ApiRecord): ListboxOption => ({ value: template.id, label: template.name ?? template.description ?? template.id });

    function submit(event: SubmitEvent): Promise<void> {
        return server.submit(event, {
            selected_data_center_id: dataCenterId,
            selected_template_id: templateId,
            selected_price_id: priceId,
            enable_backups: enableBackups,
            selected_public_key_ids: server.sshKeyIds,
            selected_post_install_script_id: postInstallScriptId,
        });
    }
</script>

<ProviderLoader providerLabel="Hostinger" loadingDescription="Fetching data centers, plans, billing periods, and operating systems."
    spinner loading={server.loading} error={server.loadError} {selectAnotherTokenUrl}>
    <form onsubmit={submit} class="flex flex-col gap-6">
        <SettingsSection title="Hostinger server"
            description="Choose the data center, plan, operating system, and Coolify SSH key.">
            {#snippet actions()}
                <button type="submit" class="button button-highlighted"
                    disabled={server.submitting || !server.privateKeyId}>
                    Buy and create
                    {#if server.submitting}
                        <LoadingOnButton />
                    {/if}
                </button>
            {/snippet}

            <div class="grid gap-4 lg:grid-cols-2">
                <div class="lg:col-span-2">
                    <Input id="server_name" label="Server name" bind:value={server.name} dirty={server.name !== server.synced.name}
                        error={server.errors.server_name} helper="A friendly name shown in Coolify and used as the VPS hostname." />
                </div>
                <Listbox id="selected_data_center_id" label="Data center" required bind:value={dataCenterId}
                    onchange={server.syncAll} error={server.errors.selected_data_center_id}
                    placeholder="Select a data center" options={dataCenterOptions} />
                <Listbox id="selected_price_id" label="Plan and billing period" required bind:value={priceId}
                    onchange={server.syncAll} disabled={isBlank(dataCenterId)} error={server.errors.selected_price_id}
                    placeholder="Select a plan" options={data.prices} />
                <Listbox id="selected_os_template_id" label="Operating system" required bind:value={osTemplateId} onchange={osTemplateChanged}
                    disabled={isBlank(priceId)} error={server.errors.selected_os_template_id ?? server.errors.selected_template_id}
                    placeholder="Select an operating system" options={data.osTemplates.map(templateOption)} />
                <Listbox id="selected_app_template_id" label="Operating system with application" bind:value={appTemplateId} onchange={appTemplateChanged}
                    disabled={isBlank(priceId)} error={server.errors.selected_app_template_id}
                    placeholder="Or select an operating system with an application" options={data.appTemplates.map(templateOption)}
                    helper="Replaces the operating system selected above. Applications and panels, such as another Coolify or CyberPanel, can conflict with the Coolify proxy on ports 80 and 443." />
                <PrivateKeyField bind:privateKeys={server.privateKeys} bind:value={server.privateKeyId} error={server.errors.private_key_id} {teamId} urls={form.urls}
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
                <AccountSshKeys id="selected_public_key_ids" providerLabel="Hostinger" bind:value={server.sshKeyIds} error={server.errors.selected_public_key_ids}
                    keys={data.publicKeys.map((publicKey) => ({ value: publicKey.id, label: publicKey.name }))} />
                {#if data.postInstallScripts.length}
                    <Listbox id="selected_post_install_script_id" bind:value={postInstallScriptId} error={server.errors.selected_post_install_script_id}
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
        <ImageScanningSection bind:value={server.scanImages} />
    </form>
</ProviderLoader>

<script lang="ts">
    // livewire/server/proxy/dynamic-configurations.blade.php (Livewire\Server\Proxy\DynamicConfigurations): the files
    // in the dynamic folder of the proxy, read over SSH after the page loads, with the Add and Edit dialogs
    // (NewDynamicConfiguration) and the Delete button (DynamicConfigurationNavbar).
    import DynamicConfigurationForm from '@/components/server-proxy/DynamicConfigurationForm.svelte';
    import { postAction, succeeded } from '@/components/server-proxy/action';
    import { listenTeamEvent } from '@/components/server/api';
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import type { ServerLayoutData } from '@/components/server/types';
    import { page } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import Button from '@/components/ui/Button.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import SettingsSections from '@/components/ui/skeleton/SettingsSections.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';

    type DynamicFile = { key: string; name: string; content: string | null; managed: boolean };

    let { serverLayout, isFunctional, canUpdate, isTraefik, urls }: {
        serverLayout: ServerLayoutData;
        isFunctional: boolean;
        canUpdate: boolean;
        isTraefik: boolean;
        urls: { list: string; save: string; delete: string };
    } = $props();

    let files = $state<DynamicFile[]>([]);
    // initLoadDynamicConfigurations (skeleton) and loadDynamicConfigurations (the "Reloading" line).
    let initialLoading = $state(false);
    let reloading = $state(false);
    let addOpen = $state(false);
    // A new Add form after each save, like the Livewire component that the list re-renders.
    let addFormKey = $state(0);
    let editOpen = $state<Record<string, boolean>>({});

    const teamId = $derived((page.props.auth as { team?: { id: number } | null } | undefined)?.team?.id);

    async function load(initial = false): Promise<void> {
        if (initial) {
            initialLoading = true;
        } else {
            reloading = true;
        }
        const answer = await postAction<{ files: DynamicFile[] | null }>(urls.list);
        initialLoading = false;
        reloading = false;
        if (answer?.files) {
            files = answer.files;
        }
    }

    // x-init="$wire.initLoadDynamicConfigurations": once, when the page opens.
    $effect(() => {
        if (untrack(() => isFunctional)) {
            untrack(() => load(true));
        }
    });

    // Livewire: ProxyStatusChangedUI => loadDynamicConfigurations.
    $effect(() => listenTeamEvent(teamId, 'ProxyStatusChangedUI', () => load()));

    async function remove(file: DynamicFile): Promise<void> {
        reloading = true;
        const answer = await postAction(urls.delete, { fileName: file.key });
        reloading = false;
        if (succeeded(answer)) {
            load();
        }
    }
</script>

<ServerLayout {serverLayout} activeMenu="proxy" activeSubMenu="dynamic-confs">
    <div class="application-settings-form flex w-full flex-col gap-6">
        {#if isFunctional}
            <div class="flex flex-wrap items-center justify-end gap-3 px-1">
                <div class="flex items-center gap-2">
                    <Button loading={reloading && !initialLoading} onclick={() => load()}>
                        <Reicon name="refresh" class="size-3.5" />
                        Reload
                    </Button>
                    {#if canUpdate}
                        <ModalInput buttonTitle="+ Add" title="New Dynamic Configuration" bind:open={addOpen}>
                            {#key addFormKey}
                                <DynamicConfigurationForm url={urls.save} {canUpdate} {isTraefik}
                                    onsaved={() => { addOpen = false; addFormKey += 1; load(); }} />
                            {/key}
                        </ModalInput>
                    {/if}
                </div>
            </div>

            {#if initialLoading}
                <SettingsSections label="Loading dynamic configurations" />
            {/if}
            {#if reloading && !initialLoading}
                <Loading compact text="Reloading dynamic configurations..." class="justify-start! px-1" />
            {/if}

            {#if files.length > 0}
                {#each files as file (file.key)}
                    <SettingsSection title={file.name}>
                        {#snippet actions()}
                            {#if file.managed}
                                <StatusBadge status="Managed" type="neutral" />
                            {:else}
                                <div class="flex items-center gap-2">
                                    {#if canUpdate}
                                        <ModalInput buttonTitle="Edit" title="Edit Configuration"
                                            bind:open={() => editOpen[file.key] ?? false, (value) => (editOpen[file.key] = value)}>
                                            <DynamicConfigurationForm url={urls.save} {canUpdate} {isTraefik} fileName={file.name}
                                                value={file.content ?? ''} newFile={false}
                                                onsaved={() => { editOpen[file.key] = false; load(); }} />
                                        </ModalInput>
                                        <Button isError onclick={() => remove(file)}>Delete</Button>
                                    {/if}
                                </div>
                            {/if}
                        {/snippet}
                        {#if canUpdate}
                            <Textarea disabled value={file.content ?? ''} rows={8} />
                        {:else}
                            <p class="text-xs text-neutral-500 dark:text-fg-dim">
                                You do not have permission to view the contents of this configuration.
                            </p>
                        {/if}
                    </SettingsSection>
                {/each}
            {:else if !initialLoading && !reloading}
                <SettingsSection title="Dynamic configurations">
                    <Empty size="sm" title="No dynamic configurations" description="Add a configuration file to extend the proxy at runtime."
                        iconName="file-content" />
                </SettingsSection>
            {/if}
        {:else}
            <SettingsSection title="Dynamic configurations" helper="Manage additional runtime proxy configuration.">
                <Empty size="sm" title="Server validation required" description="Validate this server before loading proxy configuration."
                    iconName="file-content" />
            </SettingsSection>
        {/if}
    </div>
</ServerLayout>

<script lang="ts">
    // Sections\ClusterStackGeneralSection: livewire/project/cluster-stack/partials/general.blade.php. The name and the
    // Compose file keep the text of the user until the user saves it: a poll replaces only the rest of the page.
    import type { ComponentProps } from 'svelte';
    import ClusterGitOptions from '@/components/cluster-git-options/ClusterGitOptions.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';
    import RowAction from '@/components/ui/table/RowAction.svelte';
    import RowActions from '@/components/ui/table/RowActions.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import { openPage } from '@/lib/shell.svelte';
    import { sectionRequest, type SectionResource } from '../section';

    type StackService = {
        uuid: string;
        service: string;
        title: string;
        isDatabase: boolean;
        image: string | null;
        build: string | null;
        placementLabels: string;
        running: boolean;
        status: string;
        statusType: StatusBadgeType;
        waitsFor: string;
        hasDomains: boolean;
        href: string;
        domainsHref: string;
        backupsHref: string;
    };

    let { sectionProps }: {
        resource: SectionResource;
        sectionProps: {
            canUpdate: boolean;
            canDeploy: boolean;
            name: string;
            /** Null for a user who may not change the stack. */
            composeRaw: string | null;
            git: {
                repository: string;
                branch: string | null;
                path: string;
                commit: string | null;
                options: ComponentProps<typeof ClusterGitOptions>['form'];
            } | null;
            composeChanges: { commit: string | null; summary: string; keptVolumes: string } | null;
            /** Null hides the setting. */
            isFailoverEnabled: boolean | null;
            services: StackService[];
            urls: { name: string; compose: string; gitOptions: string; failover: string; restartService: string };
        };
    } = $props();

    // A change of the stack also changes the heading and its links.
    const reload = ['sectionProps', 'layout'];
    const git = $derived(sectionProps.git);
    const changes = $derived(sectionProps.composeChanges);

    // svelte-ignore state_referenced_locally
    let name = $state(sectionProps.name);
    // svelte-ignore state_referenced_locally
    let sentName = $state(sectionProps.name);
    let nameError = $state<string | undefined>();
    // svelte-ignore state_referenced_locally
    let composeRaw = $state(sectionProps.composeRaw ?? '');
    let composeError = $state<string | undefined>();
    let savingCompose = $state(false);
    // svelte-ignore state_referenced_locally
    let failover = $state(String(sectionProps.isFailoverEnabled));

    async function saveName(): Promise<void> {
        if (name === sentName) {
            return;
        }
        sentName = name;
        nameError = (await sectionRequest(sectionProps.urls.name, { name }, { reload })).errors.name;
    }

    async function saveCompose(): Promise<void> {
        savingCompose = true;
        const { errors, body } = await sectionRequest<{ values?: { composeRaw: string } }>(sectionProps.urls.compose, { composeRaw }, { reload });
        composeError = errors.composeRaw;
        composeRaw = body?.values?.composeRaw ?? composeRaw;
        savingCompose = false;
    }

    async function saveFailover(): Promise<void> {
        const { ok, body } = await sectionRequest<{ failed?: boolean }>(sectionProps.urls.failover, { isFailoverEnabled: failover === 'true' });
        if (!ok || body?.failed) {
            failover = String(sectionProps.isFailoverEnabled);
        }
    }

    function openService(event: MouseEvent, service: StackService): void {
        if (!(event.target as HTMLElement).closest('button, a')) {
            openPage(service.href);
        }
    }
</script>

<form onsubmit={(event) => { event.preventDefault(); void saveName(); }} class="flex flex-col gap-6">
    <SettingsSection title="Stack details" description="Manage the identity and the Compose configuration of this stack.">
        {#snippet actions()}
            <div class="flex items-center gap-2">
                {#if sectionProps.canUpdate}
                    <ModalInput buttonTitle={git ? 'Show Compose file' : 'Edit Compose file'} title="Docker Compose" closeOutside={false} isLarge
                        footer={git ? undefined : composeFooter}>
                        {#if git}
                            <Callout type="info" title="Compose file from Git" class="mb-3">
                                This stack reads its Compose file from the repository at each deploy. Change the file in the repository.
                            </Callout>
                        {/if}
                        <div class="compose-editor-container min-h-[24rem] overflow-hidden rounded-lg border border-neutral-200 bg-white font-mono dark:border-white/[0.10] dark:bg-[#0b0b0c]"
                            style="--editor-height: clamp(24rem, calc(100dvh - 25rem), 48rem)">
                            {#if git}
                                <Textarea id="composeRaw" class="min-h-[24rem] font-mono h-(--editor-height)!" readonly value={sectionProps.composeRaw} />
                            {:else}
                                <Textarea id="composeRaw" allowTab useMonacoEditor monacoEditorLanguage="yaml" bind:value={composeRaw} error={composeError} />
                            {/if}
                        </div>
                    </ModalInput>
                {/if}
            </div>
        {/snippet}

        <div class="grid gap-4 lg:grid-cols-2">
            <Input id="name" required label="Stack name" bind:value={name} disabled={!sectionProps.canUpdate} dirty={name !== sentName} error={nameError} onblur={saveName} />
        </div>
        {#if git}
            <p class="text-xs text-neutral-500 dark:text-fg-dim">
                From <span class="font-mono">{git.repository}</span>,
                branch <span class="font-mono">{git.branch}</span>,
                <span class="font-mono">{git.path}</span>.
                {#if git.commit}
                    Commit <span class="font-mono" title={git.commit}>{git.commit.slice(0, 7)}</span>.
                {/if}
            </p>
        {/if}
        {#if changes}
            <p class="text-xs text-neutral-500 dark:text-fg-dim">
                Last Compose change{changes.commit ? ` (${changes.commit})` : ''}: {changes.summary}.
                {#if changes.keptVolumes}
                    Kept the volumes that left the file, with their data:
                    <span class="font-mono">{changes.keptVolumes}</span>.
                {/if}
            </p>
        {/if}
        {#if git}
            <ClusterGitOptions form={git.options} url={sectionProps.urls.gitOptions} canUpdate={sectionProps.canUpdate} />
        {/if}
    </SettingsSection>

    <SettingsSection id="compose-resources-section" title="Compose resources"
        description="Applications and databases defined in this stack. Each one is a cluster application with its own settings, logs, terminal, and backups." flush>
        <div class="overflow-x-auto rounded-lg">
            {#if sectionProps.services.length === 0}
                <div class="p-4">
                    <Empty title="No compose resources" description="No services are defined in this Docker Compose file." iconName="grid" />
                </div>
            {:else}
                <div class="grid min-w-[60rem] grid-cols-[minmax(14rem,1fr)_minmax(12rem,1fr)_10rem_12rem_5rem] gap-3 border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
                    <div>Resource</div>
                    <div>Image</div>
                    <div>Placement</div>
                    <div class="justify-self-start">Status</div>
                    <span class="text-right">Actions</span>
                </div>
            {/if}
            {#each sectionProps.services as service (service.uuid)}
                <!-- svelte-ignore a11y_click_events_have_key_events -->
                <div onclick={(event) => openService(event, service)} role="link" tabindex="0" aria-label="Open {service.service} settings"
                    class="grid min-h-14 min-w-[60rem] cursor-pointer grid-cols-[minmax(14rem,1fr)_minmax(12rem,1fr)_10rem_12rem_5rem] items-center gap-3 border-b border-neutral-200 px-4 py-2.5 last:border-b-0 hover:bg-neutral-50 dark:border-white/[0.07] dark:hover:bg-white/[0.025]">
                    <div class="flex min-w-0 items-center gap-3">
                        <div class="flex size-8 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-500 dark:bg-white/[0.06] dark:text-fg-dim">
                            <Reicon name={service.isDatabase ? 'database' : 'grid'} />
                        </div>
                        <div class="min-w-0">
                            <div class="truncate text-[13px] font-semibold text-black dark:text-fg">{service.title}</div>
                            {#if service.waitsFor}
                                <div class="truncate text-xs text-neutral-500 dark:text-fg-dim">Waits for {service.waitsFor}</div>
                            {/if}
                        </div>
                    </div>
                    <div class="min-w-0 truncate font-mono text-xs text-neutral-500 dark:text-fg-faint" title={service.image ?? ''}>
                        {service.build === null ? service.image : `Builds ${service.build}`}
                    </div>
                    <div class="min-w-0 truncate text-xs text-neutral-500 dark:text-fg-dim" title={service.placementLabels}>{service.placementLabels || '—'}</div>
                    <div class="flex flex-wrap items-center gap-1">
                        <StatusBadge status={service.status} type={service.statusType} />
                    </div>
                    <div class="flex items-center justify-end">
                        <RowActions label="Resource actions">
                            {#if service.hasDomains}
                                <RowAction href={service.domainsHref}>Domains</RowAction>
                            {/if}
                            <RowAction href={service.backupsHref}>Backups</RowAction>
                            {#if service.running && sectionProps.canDeploy}
                                <RowAction onclick={() => sectionRequest(sectionProps.urls.restartService, { service: service.uuid }, { reload })}>Restart</RowAction>
                            {/if}
                            <RowAction href={service.href}>Settings</RowAction>
                        </RowActions>
                    </div>
                </div>
            {/each}
        </div>
    </SettingsSection>
</form>

{#snippet composeFooter()}
    <div class="flex items-center justify-end gap-2">
        <Button isHighlighted loading={savingCompose} onclick={saveCompose}>Save changes</Button>
    </div>
{/snippet}

{#if sectionProps.isFailoverEnabled !== null}
    <SettingsSection id="cluster-stack-failover" title="Failover" helper="What Coolify does when a server of this stack goes offline.">
        <div class="w-full sm:w-1/2">
            <Listbox id="isFailoverEnabled" label="Automatic failover" disabled={!sectionProps.canUpdate} bind:value={failover} onchange={saveFailover}
                helper="When a server stays offline for the failover delay of the cluster and no other server reaches it, Coolify moves the services of this stack that have no volume data to another server. Services with volume data and databases stay until the server comes back. Choose Manual when a service must never run two times."
                options={[
                    { value: 'true', label: 'Automatic' },
                    { value: 'false', label: 'Manual' },
                ]} />
        </div>
    </SettingsSection>
{/if}

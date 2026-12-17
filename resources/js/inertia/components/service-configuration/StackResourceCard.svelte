<script lang="ts">
    // livewire/project/service/resource-card.blade.php (Livewire ResourceCard): one compose application or database of a
    // service as a grid card or a table row. A click opens its settings dialog (StackResourceSettings).
    import AppLink from '@/components/ui/AppLink.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import RowAction from '@/components/ui/table/RowAction.svelte';
    import RowActions from '@/components/ui/table/RowActions.svelte';
    import { sectionRequest } from '@/components/resource/section';
    import StackResourceSettings from './StackResourceSettings.svelte';
    import type { StackResource } from './types';

    let { resource, viewMode }: { resource: StackResource; viewMode: 'table' | 'grid' } = $props();

    let open = $state(false);
    const isApplication = $derived(resource.type === 'application');
    const hasRowActions = $derived(!!resource.backupsUrl || !!resource.domainsUrl);
    const notInComposeHelp = 'Not in the Docker Compose file. Add it back to use it again, or delete it in its settings.';

    function openSettings(event: Event): void {
        if ((event.target as HTMLElement).closest('a, button, [role=menu]')) {
            return;
        }
        open = true;
    }

    async function restart(): Promise<true> {
        await sectionRequest(resource.urls.restart, {});
        return true;
    }
</script>

{#snippet removedBadge()}
    <span class="inline-flex h-6 max-w-full items-center gap-1.5 whitespace-nowrap rounded-full border border-red-200 bg-red-50 px-2 text-xs font-medium leading-none text-red-700 dark:border-red-500/30 dark:bg-red-500/15 dark:text-red-300">
        <span class="size-1.5 shrink-0 rounded-full bg-red-500"></span>
        <span class="truncate">Not in Compose file</span>
    </span>
{/snippet}

{#snippet restartLimit()}
    {#if resource.restartLimit !== null}
        <StatusBadge status="Restart limit reached" type="warning"
            title={`Container has crashed and Coolify stopped it after ${resource.restartLimit} restart attempts.`} />
    {/if}
{/snippet}

{#snippet settingsButton()}
    <button type="button" class="icon-button" title="Resource settings" aria-label="Resource settings" onclick={() => (open = true)}>
        <Reicon name="settings" class="size-4" />
    </button>
{/snippet}

<ModalInput title={resource.name}
    subtitle={isApplication ? 'Identity, image, and public access for this compose application.' : 'Identity, image, and public access for this compose database.'}
    contentClicks={false} isLarge bind:open>
    {#snippet content()}
        <div>
            <div style:display={viewMode === 'grid' ? null : 'none'}
                class="group flex min-w-0 flex-col overflow-hidden rounded-[10px] border border-neutral-200 bg-white transition-[border-color,background-color,box-shadow] hover:border-neutral-300 hover:shadow-sm dark:border-white/[0.07] dark:bg-surface dark:hover:border-white/[0.12] dark:hover:bg-white/[0.035]">
                <div class="flex min-w-0 flex-1 items-start gap-3 p-4">
                    <div class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-500 dark:bg-white/[0.06] dark:text-fg-dim">
                        <Reicon name={isApplication ? 'grid' : 'database'} class="size-4" />
                    </div>
                    <div class="min-w-0 flex-1">
                        <div class="flex min-w-0 items-start justify-between gap-3">
                            <div class="min-w-0">
                                <div class="truncate text-sm font-semibold text-black dark:text-fg">{resource.name}</div>
                                <div class="mt-0.5 truncate font-mono text-xs text-neutral-500 dark:text-fg-faint">{resource.image ?? ''}</div>
                            </div>
                            {#if resource.isRemovedFromCompose}
                                {@render removedBadge()}
                            {:else}
                                <StatusBadge status={resource.status} type={resource.statusType} />
                            {/if}
                            {@render restartLimit()}
                        </div>

                        {#if resource.isRemovedFromCompose}
                            <p class="mt-2 text-xs leading-5 text-neutral-500 dark:text-fg-dim">
                                This resource is not in the Docker Compose file. Add it back to use it again, or delete it in its settings.
                            </p>
                        {:else if resource.configurationRequired}
                            <div class="mt-2">
                                <StatusBadge status="Configuration required" type="warning" />
                            </div>
                        {:else if resource.description}
                            <p class="mt-2 line-clamp-2 text-xs leading-5 text-neutral-500 dark:text-fg-dim">{resource.description}</p>
                        {/if}
                    </div>
                </div>

                <div class="flex items-center justify-end gap-1 border-t border-neutral-200 bg-neutral-50 px-3 py-2 dark:border-white/[0.06] dark:bg-white/[0.02]">
                    {#if resource.backupsUrl}
                        <AppLink class="icon-button" title="Service backups" aria-label="Service backups" href={resource.backupsUrl}>
                            <Reicon name="database" class="size-4" />
                        </AppLink>
                    {/if}
                    {#if resource.domainsUrl}
                        <AppLink class="icon-button" title="Manage domains" aria-label="Manage domains" href={resource.domainsUrl}>
                            <Reicon name="globe" class="size-4" />
                        </AppLink>
                    {/if}
                    {@render settingsButton()}
                    {#if resource.isRunning && resource.canRestart}
                        <ModalConfirmation title={isApplication ? 'Confirm Service Application Restart?' : 'Confirm Service Database Restart?'}
                            buttonTitle="Restart"
                            actions={isApplication
                                ? ['The selected service application will be unavailable during the restart.']
                                : ['This service database will be unavailable during the restart.']}
                            confirmWithText={false} confirmWithPassword={false}
                            step2ButtonText={isApplication ? 'Restart Service Container' : 'Restart Database'}
                            onsubmit={restart} />
                    {/if}
                </div>
            </div>

            <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
            <div style:display={viewMode === 'table' ? null : 'none'}
                onclick={openSettings} onkeydown={(event) => event.key === 'Enter' && openSettings(event)}
                role="link" tabindex="0" aria-label={`Open ${resource.name} settings`}
                class="grid min-h-14 min-w-[48rem] cursor-pointer grid-cols-[minmax(14rem,1fr)_minmax(12rem,1fr)_12rem_5rem] items-center gap-3 border-b border-neutral-200 px-4 py-2.5 last:border-b-0 hover:bg-neutral-50 focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-primary dark:border-white/[0.07] dark:hover:bg-white/[0.025]">
                <div class="flex min-w-0 items-center gap-3">
                    <div class="flex size-8 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-500 dark:bg-white/[0.06] dark:text-fg-dim">
                        <Reicon name={isApplication ? 'grid' : 'database'} class="size-4" />
                    </div>
                    <div class="min-w-0">
                        <div class="truncate text-[13px] font-semibold text-black dark:text-fg">{resource.name}</div>
                    </div>
                </div>
                <div class="truncate font-mono text-xs text-neutral-500 dark:text-fg-faint">{resource.image ?? ''}</div>
                <div class="flex flex-wrap items-center gap-1" title={resource.isRemovedFromCompose ? notInComposeHelp : undefined}>
                    {#if resource.isRemovedFromCompose}
                        {@render removedBadge()}
                    {:else}
                        <StatusBadge status={resource.status} type={resource.statusType} />
                    {/if}
                    {@render restartLimit()}
                </div>
                <div class="flex items-center justify-end">
                    {#if hasRowActions}
                        <RowActions label="Resource actions">
                            {#if resource.backupsUrl}
                                <RowAction href={resource.backupsUrl}>Backups</RowAction>
                            {/if}
                            {#if resource.domainsUrl}
                                <RowAction href={resource.domainsUrl}>Domains</RowAction>
                            {/if}
                            <RowAction onclick={() => (open = true)}>Settings</RowAction>
                        </RowActions>
                    {:else}
                        {@render settingsButton()}
                    {/if}
                </div>
            </div>
        </div>
    {/snippet}

    <StackResourceSettings {resource} />
</ModalInput>

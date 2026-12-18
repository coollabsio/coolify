<script lang="ts">
    // One preview of livewire/project/application/previews.blade.php: the heading with the Links, Logs, and Actions
    // menus, the Stop and Delete confirmations, the domains (PreviewDomains), and the Docker tag of Docker Image apps.
    import { keepSvelteUi } from '@/lib/shell.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Input from '@/components/ui/Input.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import StatusSummary from '@/components/ui/StatusSummary.svelte';
    import { configurationChangedReload, sectionRequest } from '@/components/resource/section';
    import { submitConfirmation, type ConfirmationPayload } from '@/lib/confirmation';
    import MenuButton from './MenuButton.svelte';
    import PreviewDomains from './PreviewDomains.svelte';
    import type { Preview, PreviewDeploymentsProps } from './types';

    let { preview, sectionProps }: { preview: Preview; sectionProps: PreviewDeploymentsProps } = $props();

    let stopOpen = $state(false);
    let deleteOpen = $state(false);
    let dockerTag = $state(preview.dockerTag ?? '');
    let dockerTagError = $state<string | null>(null);

    async function deploy(forceRebuild: boolean): Promise<void> {
        const result = await sectionRequest<{ redirect?: string }>(sectionProps.urls.deploy, { pullRequestId: preview.pullRequestId, forceRebuild }, { reload: [] });
        if (result.body?.redirect) {
            // The deployment page is a Livewire page: a full page load.
            window.location.assign(keepSvelteUi(result.body.redirect));
        }
    }

    function confirm(url: string, payload: ConfirmationPayload) {
        // Previews::stop() and delete() dispatch containerStatusUpdated / update_links: the heading (layout) reloads too.
        return submitConfirmation(url, payload, { only: configurationChangedReload, data: { pullRequestId: preview.pullRequestId } });
    }

    async function saveDockerTag(event?: Event): Promise<void> {
        event?.preventDefault();
        const result = await sectionRequest(sectionProps.urls.dockerTag, { previewId: preview.id, dockerTag });
        dockerTagError = result.errors.dockerTag ?? null;
    }
</script>

<section class="border-b border-neutral-200 p-4 last:border-b-0 dark:border-white/[0.07]">
    <div class="flex flex-col gap-3 lg:flex-row lg:items-start lg:justify-between">
        <div class="flex min-w-0 items-center gap-3">
            <div
                class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 font-mono text-xs font-semibold text-neutral-600 ring-1 ring-neutral-200 dark:bg-white/[0.05] dark:text-fg-dim dark:ring-white/[0.07]">
                #{preview.pullRequestId}
            </div>
            <div class="min-w-0">
                <div class="flex flex-wrap items-center gap-2">
                    <h4 class="text-sm font-semibold text-black dark:text-fg">
                        Preview #{preview.pullRequestId}
                    </h4>
                    <StatusSummary status={preview.status} title="Preview status" />
                    {#if preview.restartLimitCount !== null}
                        <StatusBadge status="Restart limit reached" type="warning"
                            title="Container has crashed and Coolify stopped it after {preview.restartLimitCount} restart attempts." />
                    {/if}
                </div>
            </div>
        </div>

        <div id="preview-header-controls-{preview.pullRequestId}" class="flex shrink-0 flex-wrap items-center gap-2 lg:justify-end">
            <MenuButton title="Preview links" panelClass="w-56! min-w-56!">
                {#snippet label()}
                    <Reicon name="external-link" class="size-3.5 opacity-70" />
                    Links
                    <Reicon name="chevron-down" class="size-3 opacity-55" />
                {/snippet}
                {#snippet children(close)}
                    {#if !preview.isStopped && preview.fqdn}
                        <a target="_blank" title="Open preview in a new tab" class="listbox-option justify-start! gap-2.5!"
                            href={preview.fqdn} onclick={close} role="menuitem">
                            <Reicon name="external-link" class="size-3.5 opacity-70" />
                            <span class="min-w-0 truncate">Open preview</span>
                        </a>
                    {/if}
                    {#if preview.pullRequestHtmlUrl}
                        <a target="_blank" title="Open pull request in a new tab" class="listbox-option justify-start! gap-2.5!"
                            href={preview.pullRequestHtmlUrl} onclick={close} role="menuitem">
                            <Reicon name="external-link" class="size-3.5 opacity-70" />
                            <span class="min-w-0 truncate">Open pull request</span>
                        </a>
                    {/if}
                {/snippet}
            </MenuButton>

            <MenuButton title="Preview logs" panelClass="w-44! min-w-44!">
                {#snippet label()}
                    <Reicon name="browser-terminal" class="size-3.5 opacity-70" />
                    Logs
                    <Reicon name="chevron-down" class="size-3 opacity-55" />
                {/snippet}
                {#snippet children(close)}
                    <AppLink class="listbox-option justify-start! gap-2.5!" href={preview.deploymentLogsUrl} onclick={close} role="menuitem">
                        <Reicon name="graph" class="size-3.5 opacity-70" />
                        Deployment logs
                    </AppLink>
                    <AppLink class="listbox-option justify-start! gap-2.5!" href={preview.runtimeLogsUrl} onclick={close} role="menuitem">
                        <Reicon name="browser-terminal" class="size-3.5 opacity-70" />
                        Runtime logs
                    </AppLink>
                {/snippet}
            </MenuButton>

            <MenuButton title="Preview actions" panelClass="w-max! min-w-52!">
                {#snippet label(open)}
                    Actions
                    <span class={['inline-flex transition-transform', open && 'rotate-180']}>
                        <Reicon name="chevron-down" class="size-3 opacity-55" />
                    </span>
                {/snippet}
                {#snippet children(close)}
                    {#if sectionProps.canDeploy}
                        <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem"
                            onclick={() => { close(); deploy(false); }}>
                            <Reicon name={preview.isStopped ? 'play-circle' : 'refresh'} class="size-3.5 shrink-0 opacity-70" />
                            {preview.isStopped ? 'Deploy' : 'Redeploy'}
                        </button>
                        <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem"
                            onclick={() => { close(); deploy(true); }}>
                            <Reicon name="refresh" class="size-3.5 shrink-0 opacity-70" />
                            {preview.isStopped ? 'Deploy (without cache)' : 'Redeploy (without cache)'}
                        </button>
                        {#if !preview.isStopped || sectionProps.canDelete}
                            <div class="my-1 border-t border-neutral-200 dark:border-white/[0.08]"></div>
                        {/if}
                        {#if !preview.isStopped}
                            <button type="button" class="listbox-option justify-start! gap-2.5! text-error! hover:text-error!" role="menuitem"
                                onclick={() => { close(); stopOpen = true; }}>
                                <Reicon name="stop" class="size-3.5 shrink-0" />
                                Stop
                            </button>
                        {/if}
                    {/if}
                    {#if sectionProps.canDelete}
                        <button type="button" class="listbox-option justify-start! gap-2.5! text-error! hover:text-error!" role="menuitem"
                            onclick={() => { close(); deleteOpen = true; }}>
                            <Reicon name="trash" class="size-3.5 shrink-0" />
                            Delete
                        </button>
                    {/if}
                {/snippet}
            </MenuButton>
        </div>

        <div class="hidden" aria-hidden="true">
            {#if !preview.isStopped && sectionProps.canDeploy}
                <ModalConfirmation title="Stop preview deployment?" buttonTitle="Stop" bind:open={stopOpen}
                    actions={['This preview deployment will be stopped.', 'All non-persistent preview data will be removed.']}
                    confirmWithText={false} confirmWithPassword={false} step2ButtonText="Stop preview deployment"
                    onsubmit={(payload) => confirm(sectionProps.urls.stop, payload)}>
                    {#snippet trigger()}<button type="button" aria-label="Stop"></button>{/snippet}
                </ModalConfirmation>
            {/if}
            {#if sectionProps.canDelete}
                <ModalConfirmation title="Delete preview deployment?" buttonTitle="Delete" isErrorButton bind:open={deleteOpen}
                    actions={['All containers for this preview deployment will be stopped and permanently deleted.']}
                    confirmationText={`${preview.fqdn ?? ''}/`}
                    confirmationLabel="Enter the preview deployment name to confirm deletion"
                    shortConfirmationLabel="Preview deployment name" confirmWithPassword={false}
                    onsubmit={(payload) => confirm(sectionProps.urls.delete, payload)}>
                    {#snippet trigger()}<button type="button" aria-label="Delete"></button>{/snippet}
                </ModalConfirmation>
            {/if}
        </div>
    </div>

    <div class="mt-4 border-t border-neutral-200 pt-4 dark:border-white/[0.07]">
        <PreviewDomains {preview} {sectionProps} />

        {#if sectionProps.buildPack === 'dockerimage'}
            <form onsubmit={saveDockerTag} class="application-settings-section-body is-flush mt-3 overflow-visible">
                <div class="data-table-header grid-cols-1"><span>Docker tag</span></div>
                <div class="p-3">
                    <Input id="previewDockerTags.{preview.id}" bind:value={dockerTag} error={dockerTagError}
                        disabled={!sectionProps.canUpdate} onchange={() => saveDockerTag()} />
                </div>
            </form>
        {/if}
    </div>
</section>

<script lang="ts">
    // One preview of livewire/project/cluster-application/previews.blade.php: the Links, Logs, and Actions menus, the Stop
    // and Delete confirmations, and the domains.
    import { untrack } from 'svelte';
    import FormInput from '@/components/cluster-general/FormInput.svelte';
    import { SavedForm } from '@/components/cluster-general/savedForm.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import { configurationChangedReload, sectionRequest } from '../../section';
    import PreviewMenu from './PreviewMenu.svelte';
    import type { ClusterPreview, ClusterPreviewsProps } from './types';

    let { preview, sectionProps }: { preview: ClusterPreview; sectionProps: ClusterPreviewsProps } = $props();

    const { canUpdate, canDeploy, urls } = $derived(sectionProps);
    const menuItem = 'listbox-option justify-start! gap-2.5!';
    let dialog = $state<'stop' | 'delete' | null>(null);

    // An edited field keeps its draft across the poll.
    const form = new SavedForm(untrack(() => ({ domains: preview.domains })));
    $effect(() => {
        const next = { domains: preview.domains };
        untrack(() => form.follow(next));
    });

    async function run(url: string): Promise<true> {
        await sectionRequest(url, { uuid: preview.uuid }, { reload: configurationChangedReload });
        return true;
    }
</script>

{#snippet empty()}{/snippet}

<section class="border-b border-neutral-200 p-4 last:border-b-0 dark:border-white/[0.07]">
    <div class="flex flex-col gap-3 lg:flex-row lg:items-start lg:justify-between">
        <div class="flex min-w-0 items-center gap-3">
            <div class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 font-mono text-xs font-semibold text-neutral-600 ring-1 ring-neutral-200 dark:bg-white/[0.05] dark:text-fg-dim dark:ring-white/[0.07]">
                #{preview.number}
            </div>
            <div class="min-w-0">
                <div class="flex flex-wrap items-center gap-2">
                    <AppLink class="text-sm font-semibold text-black hover:underline dark:text-fg" href={preview.url}>Preview #{preview.number}</AppLink>
                    <StatusBadge status={preview.status} type={preview.statusType} pulse={preview.removing} />
                    {#if preview.fromFork}
                        <span class="text-[11px] text-neutral-500 dark:text-fg-dim">fork</span>
                    {/if}
                </div>
            </div>
        </div>

        {#if !preview.removing}
            <div class="flex shrink-0 flex-wrap items-center gap-2 lg:justify-end">
                <PreviewMenu title="Preview links" panelClass="w-56! min-w-56!">
                    {#snippet label()}
                        <Reicon name="external-link" class="size-3.5 opacity-70" />
                        Links
                        <Reicon name="chevron-down" class="size-3 opacity-55" />
                    {/snippet}
                    {#snippet children(close)}
                        {#if !preview.isStopped && preview.previewUrl}
                            <a target="_blank" rel="noopener noreferrer" title="Open preview in a new tab" class={menuItem} href={preview.previewUrl} onclick={close} role="menuitem">
                                <Reicon name="external-link" class="size-3.5 opacity-70" />
                                <span class="min-w-0 truncate">Open preview</span>
                            </a>
                        {/if}
                        {#if preview.pullRequestUrl}
                            <a target="_blank" rel="noopener noreferrer" title="Open pull request in a new tab" class={menuItem} href={preview.pullRequestUrl} onclick={close} role="menuitem">
                                <Reicon name="external-link" class="size-3.5 opacity-70" />
                                <span class="min-w-0 truncate">Open pull request</span>
                            </a>
                        {/if}
                        {#if preview.isStopped && !preview.pullRequestUrl}
                            <span class="listbox-option pointer-events-none justify-start! text-neutral-500! dark:text-fg-dim!">No links</span>
                        {/if}
                    {/snippet}
                </PreviewMenu>

                <PreviewMenu title="Preview logs" panelClass="w-44! min-w-44!">
                    {#snippet label()}
                        <Reicon name="browser-terminal" class="size-3.5 opacity-70" />
                        Logs
                        <Reicon name="chevron-down" class="size-3 opacity-55" />
                    {/snippet}
                    {#snippet children(close)}
                        <AppLink class={menuItem} href={preview.deploymentLogsUrl} onclick={close} role="menuitem">
                            <Reicon name="graph" class="size-3.5 opacity-70" />
                            Deployment logs
                        </AppLink>
                        <AppLink class={menuItem} href={preview.runtimeLogsUrl} onclick={close} role="menuitem">
                            <Reicon name="browser-terminal" class="size-3.5 opacity-70" />
                            Runtime logs
                        </AppLink>
                    {/snippet}
                </PreviewMenu>

                {#if canDeploy}
                    <PreviewMenu title="Preview actions" panelClass="w-52! min-w-52!">
                        {#snippet label(open)}
                            Actions
                            <span class={['inline-flex transition-transform', open && 'rotate-180']}>
                                <Reicon name="chevron-down" class="size-3 opacity-55" />
                            </span>
                        {/snippet}
                        {#snippet children(close)}
                            <button type="button" class={menuItem} role="menuitem" onclick={() => { close(); void run(urls.redeploy); }}>
                                <Reicon name="play-circle" class="size-3.5 opacity-70" />
                                {preview.isStopped && !preview.containerPresent ? 'Deploy' : 'Redeploy'}
                            </button>
                            {#if preview.isStopped && preview.containerPresent}
                                <button type="button" class={menuItem} role="menuitem" onclick={() => { close(); void run(urls.start); }}>
                                    <Reicon name="play-circle" class="size-3.5 opacity-70" />
                                    Start
                                </button>
                            {/if}
                            <div class="my-1 border-t border-neutral-200 dark:border-white/[0.08]"></div>
                            {#if !preview.isStopped}
                                <button type="button" class="{menuItem} text-error! hover:text-error!" role="menuitem" onclick={() => { close(); dialog = 'stop'; }}>
                                    <Reicon name="stop" class="size-3.5" />
                                    Stop
                                </button>
                            {/if}
                            {#if canUpdate}
                                <button type="button" class="{menuItem} text-error! hover:text-error!" role="menuitem" onclick={() => { close(); dialog = 'delete'; }}>
                                    <Reicon name="trash" class="size-3.5" />
                                    Delete
                                </button>
                            {/if}
                        {/snippet}
                    </PreviewMenu>

                    <div class="hidden" aria-hidden="true">
                        {#if dialog === 'stop'}
                            <ModalConfirmation title="Stop preview deployment?" trigger={empty} bind:open={() => dialog !== null, (open) => { if (!open) dialog = null; }}
                                actions={['This preview deployment will be stopped.', 'Its container is stopped. Its volumes are kept.']}
                                confirmWithText={false} confirmWithPassword={false} step2ButtonText="Stop preview deployment" onsubmit={() => run(urls.stop)} />
                        {:else if dialog === 'delete'}
                            <ModalConfirmation title="Delete preview deployment?" trigger={empty} bind:open={() => dialog !== null, (open) => { if (!open) dialog = null; }}
                                actions={['All containers, volumes, and domains of this preview deployment will be stopped and permanently deleted.']}
                                confirmationText="{sectionProps.name}-pr-{preview.number}" confirmationLabel="Enter the preview deployment name to confirm deletion"
                                shortConfirmationLabel="Preview deployment name" confirmWithPassword={false} onsubmit={() => run(urls.delete)} />
                        {/if}
                    </div>
                {/if}
            </div>
        {/if}
    </div>

    <form onsubmit={(event) => { event.preventDefault(); void form.save(urls.domains, { uuid: preview.uuid }); }}
        class="mt-4 flex flex-col gap-2 border-t border-neutral-200 pt-4 sm:flex-row sm:items-end dark:border-white/[0.07]">
        <div class="min-w-0 flex-1">
            <FormInput {form} id="domains" label="Domains" disabled={!canUpdate || preview.removing}
                helper="Separate domains with a comma. A domain without a port keeps the container port of the domain it replaces. The next deploy of the pull request keeps these domains." />
        </div>
        {#if canUpdate && !preview.removing}
            <Button type="submit" loading={form.saving}>Save</Button>
        {/if}
    </form>
</section>

<script lang="ts">
    // livewire/project/shared/configuration-checker.blade.php: the missing required variables of a service (popup),
    // and the "Changes pending" warning of the top bar (components/configuration-warning.blade.php) with the diff dialog.
    import AppLink from '@/components/ui/AppLink.svelte';
    import PopupSmall from '@/components/ui/PopupSmall.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import { teleport } from '@/components/server/api';
    import { trapFocus } from '@/lib/focusTrap';
    import { portal } from '@/lib/portal';
    import { clickOutside } from '@/lib/shell.svelte';
    import { alpineFade } from '@/lib/transitions';
    import ConfigurationDiff from './ConfigurationDiff.svelte';
    import type { ClusterLayoutData } from './clusterTypes';
    import type { ResourceLayoutData, ResourceLive } from './types';

    // `live`: the merged live state of ResourceLayout (the 10 s poll and the team events replace `layout.live`).
    let { layout, live, onrestart }: { layout: ResourceLayoutData | ClusterLayoutData; live: Pick<ResourceLive, 'checker'>; onrestart: () => void } = $props();

    const checker = $derived(live.checker);
    const diff = $derived(checker.diff);
    const buildReasons = $derived(diff.build_reasons ?? []);
    const reasonText = $derived(buildReasons.slice(0, 3).join(', ') + (buildReasons.length > 3 ? ` and ${buildReasons.length - 3} more` : ''));
    const titleId = $props.id();

    let warningOpen = $state(false);
    let warningOpenMobile = $state(false);
    let diffOpen = $state(false);

    function trap(node: HTMLElement): { destroy(): void } {
        const release = trapFocus(node);
        return { destroy: release };
    }
</script>

<svelte:window onkeydown={(event) => {
    if (event.key === 'Escape') {
        warningOpen = false;
        warningOpenMobile = false;
        diffOpen = false;
    }
}} />

{#snippet warning(mobile: boolean)}
    <div class="relative" use:clickOutside={() => (mobile ? (warningOpenMobile = false) : (warningOpen = false))}>
        <button type="button" aria-label="Configuration changes not applied" title="Changes pending" aria-haspopup="dialog" aria-expanded={mobile ? warningOpenMobile : warningOpen}
            onclick={() => (mobile ? (warningOpenMobile = !warningOpenMobile) : (warningOpen = !warningOpen))}
            class="flex h-8 items-center justify-center gap-1.5 rounded-lg px-2 text-amber-700 transition-colors hover:bg-amber-100 dark:text-warning dark:hover:bg-warning/10">
            <Reicon name="alert-triangle" />
            <span class="hidden text-xs font-medium 2xl:inline">Changes pending</span>
        </button>

        {#if mobile ? warningOpenMobile : warningOpen}
            <div transition:alpineFade={{ duration: 150 }} role="dialog"
                class="surface-popover fixed top-14 left-1/2 z-[1100] w-[calc(100vw-2rem)] max-w-sm -translate-x-1/2 rounded-lg p-3 lg:absolute lg:top-full lg:right-0 lg:left-auto lg:mt-2 lg:translate-x-0">
                <div class="flex items-start gap-2.5">
                    <span class="flex size-7 shrink-0 items-center justify-center rounded-md bg-amber-100 text-amber-700 dark:bg-warning/10 dark:text-warning">
                        <Reicon name="alert-triangle" />
                    </span>
                    <div class="min-w-0 flex-1">
                        <p class="text-[13px] font-semibold leading-4 text-neutral-950 dark:text-fg">
                            The latest configuration has not been applied
                        </p>
                        <p class="mt-0.5 text-[11px] leading-4 text-neutral-600 dark:text-fg-dim">
                            {#if diff.count}
                                {diff.count}
                                {diff.count === 1 ? 'change' : 'changes'} unapplied.
                                {diff.requires_build ? 'A rebuild is necessary.' : 'A restart applies them. No build is necessary.'}
                            {:else}
                                Redeploy to apply.
                            {/if}
                        </p>
                        {#if diff.requires_build && buildReasons.length}
                            <div class="mt-1.5 text-[11px] leading-4 text-neutral-600 dark:text-fg-dim">
                                <span class="font-medium text-neutral-800 dark:text-fg">Why:</span>
                                {reasonText}.
                                A restart cannot apply these changes, because they change the image.
                            </div>
                        {/if}
                        {#if diff.count}
                            <div class="mt-2 flex items-center gap-3 text-[11px]">
                                {#if checker.canRestart && !diff.requires_build}
                                    <button type="button" onclick={() => { warningOpen = false; warningOpenMobile = false; onrestart(); }}
                                        class="inline-flex items-center gap-1 font-semibold text-coollabs transition-colors hover:text-coollabs-100 dark:text-brand-light dark:hover:text-brand-light/80">
                                        <Reicon name="restart" class="size-3" />
                                        Restart
                                    </button>
                                {/if}
                                <button type="button" onclick={() => { warningOpen = false; warningOpenMobile = false; diffOpen = true; }}
                                    class="inline-flex items-center gap-0.5 font-semibold text-coollabs transition-colors hover:text-coollabs-100 dark:text-brand-light dark:hover:text-brand-light/80">
                                    View changes
                                    <Reicon name="arrow-right" class="size-2.5" />
                                </button>
                            </div>
                        {/if}
                    </div>
                </div>
            </div>
        {/if}
    </div>
{/snippet}

<div>
    {#if layout.type === 'service' && checker.missingVariables.length > 0}
        <PopupSmall compactAfter={5000} compactStorageKey={`required-environment-variables:${layout.uuid}`}>
            {#snippet title()}
                {checker.missingVariables.length === 1 ? 'Required environment variable missing' : 'Required environment variables missing'}
            {/snippet}
            {#snippet icon()}
                <Reicon name="alert-triangle" />
            {/snippet}
            {#snippet description()}
                <span>
                    {checker.missingVariables.join(', ')} must be set before this service can be deployed.
                    <AppLink href={layout.urls.environmentVariables}
                        class="ml-0.5 inline-flex items-center gap-0.5 font-semibold text-coollabs transition-colors hover:text-coollabs-100 dark:text-brand-light dark:hover:text-brand-light/80">
                        Open environment variables
                        <Reicon name="arrow-right" class="size-2.5" />
                    </AppLink>
                </span>
            {/snippet}
        </PopupSmall>
    {/if}

    {#if checker.show}
        {#key checker.hash}
            <div>
                <div use:teleport={'configuration-warning-hud-slot'}><div>{@render warning(false)}</div></div>
                <div use:teleport={'configuration-warning-hud-slot-mobile'}><div>{@render warning(true)}</div></div>

                {#if diff.count && diffOpen}
                    <div use:portal class="fixed inset-0 z-99 flex h-screen w-screen items-center justify-center p-4">
                        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
                        <div transition:alpineFade={{ duration: 150 }} class="absolute inset-0 h-full w-full bg-black/55 backdrop-blur-[3px]" onclick={() => (diffOpen = false)}></div>
                        <div use:trap role="dialog" aria-modal="true" aria-labelledby={`${titleId}-configuration-changes-title`}
                            class="application-settings-form application-settings-section relative max-h-[calc(100dvh-2rem)] w-full max-w-6xl overflow-hidden"
                            style="box-shadow: 0 0 0 1px var(--coollabs-hairline), var(--shadow-modal)">
                            <header>
                                <div class="flex items-center gap-1.5">
                                    <Reicon name="alert-triangle" class="size-3.5 text-amber-600 dark:text-warning" />
                                    <h3 id={`${titleId}-configuration-changes-title`}>Configuration changes</h3>
                                </div>
                                <button type="button" onclick={() => (diffOpen = false)} aria-label="Close"
                                    class="flex size-6 items-center justify-center rounded-md text-neutral-500 transition-colors hover:bg-black/5 hover:text-neutral-800 dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg">
                                    <Reicon name="x" class="size-3.5" />
                                </button>
                            </header>
                            <div class="application-settings-section-body min-h-0 flex-1 overflow-y-auto !p-3">
                                <div class="mb-3 flex items-center justify-between gap-2 rounded-md bg-amber-50 px-2.5 py-1.5 ring-1 ring-amber-200 dark:bg-warning/[0.07] dark:ring-warning/15">
                                    <div class="flex min-w-0 items-center gap-2">
                                        <div class="min-w-0">
                                            <p class="text-xs font-semibold text-neutral-900 dark:text-fg">
                                                {diff.count}
                                                {diff.count === 1 ? 'change' : 'changes'}
                                                · {diff.requires_build ? 'Deploy again to build and apply' : 'Restart to apply, no build is necessary'}
                                            </p>
                                            {#if diff.requires_build && buildReasons.length}
                                                <p class="mt-0.5 text-[11px] text-neutral-600 dark:text-fg-dim">
                                                    A rebuild is necessary because the changes marked
                                                    <span class="font-semibold">Rebuild</span> change the image:
                                                    {reasonText}.
                                                    Changes marked <span class="font-semibold">Restart</span> need only a new container.
                                                </p>
                                            {/if}
                                        </div>
                                    </div>
                                    <StatusBadge status={diff.requires_build ? 'Rebuild required' : 'Restart required'} type="warning" />
                                </div>
                                <ConfigurationDiff {diff} compact />
                            </div>
                        </div>
                    </div>
                {/if}
            </div>
        {/key}
    {/if}
</div>

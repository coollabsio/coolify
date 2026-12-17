<script lang="ts">
    // components/image-scan/gate-status.blade.php (the heading variant: no "Deploy anyway"): the badge of a deployment
    // that the image scan gate blocked or could not scan, with a popover.
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { clickOutside } from '@/lib/shell.svelte';
    import { alpineFade } from '@/lib/transitions';

    let {
        gate,
        showDeployAnyway = false,
        canDeployAnyway = false,
        ondeployanyway = undefined,
        class: className = '',
    }: {
        /** deploymentUrl null: no "Open deployment" link (the deployment page itself). */
        gate: { result: Record<string, unknown>; action: string | null; vulnerabilitiesUrl: string; deploymentUrl?: string | null };
        /** The deployment page: "Deploy anyway" for users who can change the application, else a hint. */
        showDeployAnyway?: boolean;
        canDeployAnyway?: boolean;
        ondeployanyway?: () => void;
        class?: string;
    } = $props();

    const isBlocked = $derived(Boolean(gate.result.blocked));
    const isSkipped = $derived(!isBlocked && Boolean(gate.result.error));
    const headline = $derived(String(gate.result.headline ?? ''));
    const linkClasses = 'inline-flex items-center gap-0.5 font-semibold normal-case text-coollabs transition-colors hover:text-coollabs-100 dark:text-brand-light dark:hover:text-brand-light/80';

    let open = $state(false);
    let trigger = $state<HTMLButtonElement>();
    let panel = $state<HTMLDivElement>();
    let panelStyle = $state('position: fixed; visibility: hidden;');

    function updatePosition(): void {
        if (!trigger || !panel) {
            return;
        }
        const triggerRect = trigger.getBoundingClientRect();
        const panelRect = panel.getBoundingClientRect();
        const padding = 8;
        const left = Math.max(padding, Math.min(triggerRect.left, window.innerWidth - panelRect.width - padding));
        const top = window.innerHeight - triggerRect.bottom - padding >= panelRect.height ? triggerRect.bottom + 6 : Math.max(padding, triggerRect.top - panelRect.height - 6);
        panelStyle = `position: fixed; left: ${left}px; top: ${top}px;`;
    }

    function toggle(): void {
        if (open) {
            open = false;
            return;
        }
        panelStyle = 'position: fixed; visibility: hidden;';
        open = true;
        requestAnimationFrame(updatePosition);
    }
</script>

<svelte:window onkeydown={(event) => event.key === 'Escape' && (open = false)} onresize={() => open && updatePosition()} onscroll={() => open && updatePosition()} />

{#if isBlocked || isSkipped}
    <div data-image-scan-gate class={['relative', className]} use:clickOutside={() => (open = false)}>
        <!-- components/status-badge.blade.php as="button". -->
        <button type="button" bind:this={trigger} onclick={toggle} aria-haspopup="dialog" aria-expanded={open}
            class="inline-flex max-w-full items-center whitespace-nowrap text-neutral-700 dark:text-fg gap-1.5 text-[13px] relative isolate before:absolute before:-inset-x-1.5 before:-inset-y-1 before:-z-10 before:rounded-md before:transition-colors hover:before:bg-neutral-100 dark:hover:before:bg-white/[0.07] hover:bg-neutral-200 dark:hover:bg-white/[0.12]">
            <span class="relative flex size-1.5 shrink-0">
                <span class={['relative inline-flex size-1.5 rounded-full', isBlocked ? 'bg-red-500' : 'bg-warning']}></span>
            </span>
            <span class="truncate">{isBlocked ? 'Blocked' : 'Not scanned'}</span>
        </button>

        {#if open}
            <div bind:this={panel} transition:alpineFade={{ duration: 150 }} style={panelStyle} role="dialog"
                aria-label={isBlocked ? 'Deploy blocked' : 'Image not scanned'}
                class="surface-popover z-[1100] w-[calc(100vw-2rem)] max-w-sm rounded-lg p-3 text-left">
                <div class="flex items-start gap-2.5">
                    <span class={['flex size-7 shrink-0 items-center justify-center rounded-md', isBlocked ? 'bg-red-100 text-red-700 dark:bg-error/10 dark:text-error' : 'bg-amber-100 text-amber-700 dark:bg-warning/10 dark:text-warning']}>
                        <Reicon name="shield-alert" class="size-4" />
                    </span>
                    <div class="min-w-0 flex-1 whitespace-normal">
                        <p class="text-[13px] font-semibold leading-4 text-neutral-950 dark:text-fg">{headline}</p>
                        {#if isBlocked && gate.action}
                            <p class="mt-1 text-[11px] leading-4 text-neutral-600 dark:text-fg-dim">{gate.action}</p>
                        {/if}
                        <div class="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1.5 text-[11px] leading-4">
                            <AppLink href={gate.vulnerabilitiesUrl} class={linkClasses}>
                                Open Security
                                <Reicon name="arrow-right" class="size-2.5" />
                            </AppLink>
                            {#if gate.deploymentUrl}
                                <AppLink href={gate.deploymentUrl} class={linkClasses}>
                                    Open deployment
                                    <Reicon name="arrow-right" class="size-2.5" />
                                </AppLink>
                            {/if}
                            {#if isBlocked && showDeployAnyway && canDeployAnyway}
                                <Button class="normal-case!" onclick={() => ondeployanyway?.()}>Deploy anyway</Button>
                            {/if}
                        </div>
                        {#if isBlocked && showDeployAnyway && !canDeployAnyway}
                            <p class="mt-2 text-[11px] leading-4 text-neutral-600 dark:text-fg-dim">
                                Ask someone with write access to deploy anyway.
                            </p>
                        {/if}
                    </div>
                </div>
            </div>
        {/if}
    </div>
{/if}

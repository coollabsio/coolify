<script lang="ts">
    // livewire/deployments-indicator.blade.php, rendered twice: in the desktop top bar and in the mobile top bar.
    // Both copies share one poller (deployments.svelte.ts).
    import { page } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import { clickOutside } from '@/lib/shell.svelte';
    import { alpineFade } from '@/lib/transitions';
    import { activeDeployments, subscribeToActiveDeployments } from './deployments.svelte';

    let {
        variant = 'topbar',
        currentApplicationUuid = null,
    }: {
        variant?: 'topbar' | 'mobile';
        /** The application on the current page. Its menu has its own dot next to "Deployment Logs". */
        currentApplicationUuid?: string | null;
    } = $props();

    let expanded = $state(false);

    const teamId = $derived((page.props.auth as { team?: { id: number } | null } | undefined)?.team?.id);
    $effect(() => {
        const id = teamId;
        return untrack(() => subscribeToActiveDeployments(id));
    });

    const deployments = $derived(activeDeployments.list);
    const count = $derived(deployments.length);
    // Hide the counter when it would only repeat the dot next to "Deployment Logs" in the current page's menu.
    const isOnlyCurrentApplicationDeploying = $derived(
        currentApplicationUuid !== null && deployments.every((deployment) => deployment.applicationUuid === currentApplicationUuid),
    );
    const label = $derived(`${count} ${count === 1 ? 'deployment' : 'deployments'}`);
</script>

<svelte:window onkeydown={(event) => event.key === 'Escape' && (expanded = false)} />

<div use:clickOutside={() => (expanded = false)} class={[variant === 'topbar' && 'relative']}>
    {#if count > 0 && !isOnlyCurrentApplicationDeploying}
        <!-- Deployment list: on desktop it opens below the button, aligned to its right edge.
             On mobile the root is not positioned, so the list anchors to the sticky top bar
             and spans its width. -->
        {#if expanded}
            <div transition:alpineFade={{ duration: 150 }}
                class={[
                    'surface-popover absolute top-full z-60 mt-2 overflow-hidden rounded-xl',
                    variant === 'topbar' && 'right-0 w-[22rem]',
                    variant === 'mobile' && 'inset-x-4',
                ]}>
                <div class="max-h-96 space-y-1 overflow-y-auto p-2 scrollbar">
                    {#each deployments as deployment, index (deployment.url ?? index)}
                        <AppLink href={deployment.url ?? ''}
                            class="flex items-start gap-3 rounded-lg border border-transparent p-3 transition-colors hover:border-neutral-200 hover:bg-neutral-50 hover:no-underline dark:border-coolgray-300 dark:hover:border-coolgray-400 dark:hover:bg-raised">
                            <div
                                class="mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-coollabs dark:border-coolgray-300 dark:bg-raised dark:text-brand-light">
                                {#if deployment.status === 'in_progress'}
                                    <svg class="size-3.5 animate-spin" xmlns="http://www.w3.org/2000/svg" fill="none"
                                        viewBox="0 0 24 24" aria-hidden="true">
                                        <circle class="opacity-25" cx="12" cy="12" r="10"
                                            stroke="currentColor" stroke-width="4"></circle>
                                        <path class="opacity-75" fill="currentColor"
                                            d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z">
                                        </path>
                                    </svg>
                                {:else}
                                    <Reicon name="time-back" class="size-3.5 text-neutral-500 dark:text-fg-dim" />
                                {/if}
                            </div>

                            <div class="min-w-0 flex-1">
                                <div class="flex items-start justify-between gap-2">
                                    <p class="truncate text-[13px] font-semibold text-black dark:text-fg">
                                        {deployment.applicationName}
                                    </p>
                                    <StatusBadge status={deployment.status === 'in_progress' ? 'In progress' : 'Queued'}
                                        type={deployment.status === 'in_progress' ? 'warning' : 'neutral'}
                                        spinning={deployment.status === 'in_progress'} class="shrink-0" />
                                </div>

                                {#if deployment.environmentPath !== ''}
                                    <p class="mt-0.5 truncate text-[11px] text-neutral-500 dark:text-fg-faint">
                                        {deployment.environmentPath}
                                    </p>
                                {/if}

                                <p class="mt-0.5 truncate text-[11px] text-neutral-500 dark:text-fg-faint">
                                    {deployment.serverName || '-'}
                                    {#if deployment.pullRequestId}
                                        <span class="px-1 text-neutral-300 dark:text-fg-faint">·</span>
                                        PR #{deployment.pullRequestId}
                                    {/if}
                                </p>
                            </div>
                        </AppLink>
                    {/each}
                </div>
            </div>
        {/if}
        <button type="button" onclick={() => (expanded = !expanded)} title={label}
            aria-label="Active deployments" aria-expanded={expanded}
            class={[
                'flex h-9 items-center gap-1.5 rounded-md px-2 text-[13px] font-medium text-coollabs transition-colors hover:bg-neutral-100 dark:text-brand-light dark:hover:bg-white/[0.06]',
                expanded && 'bg-neutral-100 dark:bg-white/[0.06]',
            ]}>
            <svg class="size-3.5 shrink-0 animate-spin" xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24"
                aria-hidden="true">
                <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
                <path class="opacity-75" fill="currentColor"
                    d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z">
                </path>
            </svg>
            <span>{count}</span>
        </button>
    {/if}
</div>

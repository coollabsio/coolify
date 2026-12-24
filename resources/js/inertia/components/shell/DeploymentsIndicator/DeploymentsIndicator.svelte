<script lang="ts">
    // livewire/deployments-indicator.blade.php, rendered twice: in the desktop top bar and in the mobile top bar.
    // Both copies share one poller (deployments.svelte.ts).
    import { page } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import { clickOutside } from '@/lib/shell.svelte';
    import { alpineFade } from '@/lib/transitions';
    import { activeDeployments, subscribeToActiveDeployments, type ActiveDeployment } from './deployments.svelte';

    let {
        variant = 'topbar',
        currentApplicationUuid = null,
    }: {
        variant?: 'topbar' | 'mobile';
        /** The application on the current page. Its menu has its own dot next to "Deployment Logs". */
        currentApplicationUuid?: string | null;
    } = $props();

    let expanded = $state(false);

    // The list of the page load (HandleInertiaRequests), so the counter shows with the page and not after the first poll.
    const initial = $derived(page.props.activeDeployments as ActiveDeployment[] | undefined);
    $effect.pre(() => {
        activeDeployments.list = initial ?? [];
    });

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
                <div class="max-h-96 overflow-y-auto p-1.5 scrollbar">
                    {#each deployments as deployment, index (deployment.url ?? index)}
                        {@const details = [deployment.serverName, deployment.pullRequestId ? `PR #${deployment.pullRequestId}` : null].filter(Boolean).join(' · ')}
                        <AppLink href={deployment.url ?? ''}
                            class="flex items-center justify-between gap-3 rounded-md px-2.5 py-2 transition-colors hover:bg-neutral-50 hover:no-underline dark:hover:bg-raised">
                            <p class="min-w-0 truncate text-[13px]">
                                <span class="font-semibold text-black dark:text-fg">{deployment.applicationName}</span>
                                <span class="text-[11px] text-neutral-500 dark:text-fg-faint">
                                    {details}
                                </span>
                            </p>
                            <StatusBadge status={deployment.status === 'in_progress' ? 'In progress' : 'Queued'}
                                type={deployment.status === 'in_progress' ? 'warning' : 'neutral'} size="sm"
                                spinning={deployment.status === 'in_progress'} class="shrink-0" />
                        </AppLink>
                    {/each}
                </div>
            </div>
        {/if}
        <button type="button" onclick={() => (expanded = !expanded)} title={label}
            aria-label="Active deployments" aria-expanded={expanded}
            class={[
                'flex h-8 items-center gap-1.5 rounded-md px-2.5 text-[13px] font-medium text-coollabs transition-colors hover:bg-neutral-100 dark:text-brand-light dark:hover:bg-white/[0.06]',
                expanded && 'bg-neutral-100 dark:bg-white/[0.06]',
            ]}>
            <!-- A pulsing dot, not a spinner: the "Deploying…" button of the current resource already spins next to it. -->
            <span class="relative flex size-2 shrink-0" aria-hidden="true">
                <span class="absolute inline-flex size-full rounded-full bg-current opacity-60 motion-safe:animate-ping"></span>
                <span class="relative inline-flex size-2 rounded-full bg-current"></span>
            </span>
            <!-- Trim the line box to the digit height so flex centers the digit, not the font ascent and descent. -->
            <span class="leading-none tabular-nums [text-box:trim-both_cap_alphabetic]">{count}</span>
        </button>
    {/if}
</div>

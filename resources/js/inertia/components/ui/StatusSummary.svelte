<script lang="ts" module>
    type DotType = 'success' | 'warning' | 'error' | 'neutral';

    /** StopProgress::of(): a stop that runs replaces the label with a countdown. */
    export type StopProgress = { timeout: number; secondsLeft: number; startedAt: number };

    export type StatusSummaryParts = {
        containerLabel: string;
        containerType: DotType;
        healthLabel: string;
        healthType: DotType;
        summaryLabel: string;
        summaryType: DotType;
    };

    /** Str::headline(): words split on spaces, dashes, underscores, and camel case, each capitalized. */
    function headline(value: string): string {
        return value
            .replace(/([a-z0-9])([A-Z])/g, '$1 $2')
            .split(/[\s_-]+/)
            .filter(Boolean)
            .map((word) => word.charAt(0).toUpperCase() + word.slice(1))
            .join(' ');
    }

    /** The labels and colors of components/status-summary.blade.php for a status such as "running:healthy" or "running (unhealthy)". */
    export function statusSummaryParts(status: string | null | undefined): StatusSummaryParts {
        const rawStatus = String(status ?? '').toLowerCase().trim();
        const statusParts = rawStatus.split(':');
        let containerStatus = statusParts[0] ?? 'unknown';
        let healthStatus: string | null = statusParts[1] ?? null;
        const monitoringExcluded = statusParts.includes('excluded');

        const match = healthStatus === null ? rawStatus.match(/^([^()]+)\(([^)]+)\)$/) : null;
        if (match) {
            containerStatus = match[1].trim();
            healthStatus = match[2].trim();
        }

        // A cluster resource before its first deployment: a neutral state, not an error.
        const notDeployed = containerStatus === 'not deployed';
        const containerLabel = notDeployed ? 'Not deployed' : headline(containerStatus || 'unknown');
        const healthLabel = monitoringExcluded
            ? 'Monitoring disabled'
            : healthStatus === 'healthy'
              ? 'Healthy'
              : healthStatus === 'unhealthy'
                ? 'Unhealthy'
                : healthStatus === 'starting'
                  ? 'Starting'
                  : healthStatus === 'restarting'
                    ? 'Restarting'
                    : 'Not configured';

        const containerType: DotType = notDeployed
            ? 'neutral'
            : containerStatus.startsWith('running')
              ? 'success'
              : ['starting', 'restarting', 'degraded'].some((prefix) => containerStatus.startsWith(prefix))
                ? 'warning'
                : 'error';

        const healthType: DotType = monitoringExcluded
            ? 'warning'
            : healthStatus === 'healthy'
              ? 'success'
              : healthStatus === 'unhealthy' || healthStatus === 'restarting'
                ? 'error'
                : 'warning';

        let summary: [string, DotType];
        if (notDeployed) {
            summary = [containerLabel, 'neutral'];
        } else if (containerType === 'error') {
            summary = [containerLabel, 'error'];
        } else if (containerStatus.startsWith('degraded')) {
            summary = ['Degraded', 'warning'];
        } else if (healthType === 'error') {
            summary = ['Degraded', 'error'];
        } else if (containerType === 'warning') {
            summary = [containerLabel, 'warning'];
        } else if (monitoringExcluded) {
            summary = [`${containerLabel} (monitoring disabled)`, 'warning'];
        } else if (healthStatus === 'starting') {
            summary = [`${containerLabel} (healthcheck starting)`, 'warning'];
        } else if (healthType === 'warning') {
            summary = [`${containerLabel} (no healthcheck)`, 'warning'];
        } else {
            summary = [containerLabel, 'success'];
        }

        return { containerLabel, containerType, healthLabel, healthType, summaryLabel: summary[0], summaryType: summary[1] };
    }
</script>

<script lang="ts">
    // components/status-summary.blade.php: a status badge that opens a menu with the container and healthcheck state.
    import type { TransitionConfig } from 'svelte/transition';
    import { clickOutside } from '@/lib/shell.svelte';
    import { easeDefault } from '@/lib/transitions';
    import AppLink from './AppLink.svelte';
    import Helper from './Helper.svelte';
    import Reicon from './Reicon.svelte';

    let {
        status,
        title = 'Application status',
        containerName = 'Container',
        align = 'left',
        healthcheckUrl = null,
        stopProgress = null,
    }: {
        status: string | null;
        title?: string;
        containerName?: string;
        align?: 'left' | 'right';
        healthcheckUrl?: string | null;
        stopProgress?: StopProgress | null;
    } = $props();

    // The Alpine countdown of the stop: counts from the seconds left at render time with the clock of this page.
    let stopSecondsLeft = $state(0);
    $effect(() => {
        if (!stopProgress) {
            return;
        }
        const endsAt = Date.now() + stopProgress.secondsLeft * 1000;
        stopSecondsLeft = stopProgress.secondsLeft;
        const timer = setInterval(() => (stopSecondsLeft = Math.max(0, Math.ceil((endsAt - Date.now()) / 1000))), 1000);
        return () => clearInterval(timer);
    });

    const parts = $derived(statusSummaryParts(status));
    const healthHelper = 'No healthcheck is configured, so Coolify can only report the container state. Traffic can still be routed to the container, but Coolify cannot verify that the application inside it is ready to receive requests.';
    const dotClasses: Record<DotType, string> = { success: 'bg-success', warning: 'bg-warning', error: 'bg-error', neutral: 'bg-neutral-400 dark:bg-neutral-500' };

    let open = $state(false);

    /** x-transition.origin.top.left|right: fade and scale from 95 %, 150 ms in and 75 ms out. */
    function menu(_node: Element, { duration }: { duration: number }): TransitionConfig {
        return {
            duration,
            easing: easeDefault,
            css: (t) => `opacity: ${t}; transform: scale(${0.95 + 0.05 * t}); transform-origin: top ${align === 'right' ? 'right' : 'left'}`,
        };
    }
</script>

<svelte:window onkeydown={(event) => event.key === 'Escape' && (open = false)} />

<div class="relative shrink-0 not-first:ml-1.5" use:clickOutside={() => (open = false)}>
    <button type="button" onclick={() => (open = !open)} aria-expanded={open} aria-haspopup="menu"
        class="inline-flex max-w-full items-center whitespace-nowrap text-neutral-700 dark:text-fg gap-1.5 text-[13px] relative isolate before:absolute before:-inset-x-1.5 before:-inset-y-1 before:-z-10 before:rounded-md before:transition-colors hover:before:bg-neutral-100 dark:hover:before:bg-white/[0.07] cursor-pointer">
        {#if stopProgress}
            <span class="relative flex size-1.5 shrink-0">
                <span class="absolute inline-flex size-full rounded-full bg-warning opacity-75 motion-safe:animate-ping"></span>
                <span class="relative inline-flex size-1.5 rounded-full bg-warning"></span>
            </span>
            <span title="Docker waits up to {stopProgress.timeout} seconds for the containers to shut down, then kills them.">
                {stopSecondsLeft > 0 ? `Stopping ${stopProgress.timeout - stopSecondsLeft}/${stopProgress.timeout}s` : 'Stopping'}
            </span>
        {:else}
            <span class={['size-1.5 shrink-0 rounded-full', dotClasses[parts.summaryType]]}></span>
            <span>{parts.summaryLabel}</span>
        {/if}
        <span class={['inline-flex transition-transform', open && 'rotate-180']}>
            <Reicon name="chevron-down" class="size-3 opacity-55" />
        </span>
    </button>

    {#if open}
        <div in:menu={{ duration: 150 }} out:menu={{ duration: 75 }} role="menu"
            class={[
                'listbox-panel top-8! z-[90]! w-[min(16rem,calc(100vw-1.5rem))]! min-w-0! sm:w-64! sm:min-w-64!',
                align === 'right' ? 'left-auto! right-0!' : 'right-auto! left-0!',
            ]}>
            <div class="px-3 py-2 text-[11px] font-medium text-neutral-400 dark:text-fg-faint">{title}</div>
            <div class="listbox-option cursor-default! gap-2.5!">
                <span class={['size-1.5 shrink-0 rounded-full', dotClasses[parts.containerType]]}></span>
                <span class="flex-1">{containerName}</span>
                <span>{parts.containerLabel}</span>
            </div>
            {#if healthcheckUrl}
                <div class="listbox-option gap-0! p-0!">
                    <AppLink href={healthcheckUrl} role="menuitem" class="flex min-h-8 flex-1 items-center gap-2.5 px-2 py-1.5">
                        <span class={['size-1.5 shrink-0 rounded-full', dotClasses[parts.healthType]]}></span>
                        <span class="flex-1">Healthcheck</span>
                        <span>{parts.healthLabel}</span>
                    </AppLink>
                    {#if parts.healthLabel === 'Not configured'}
                        <span class="inline-flex pr-2">
                            <Helper label="About unconfigured healthchecks" helper={healthHelper} />
                        </span>
                    {/if}
                </div>
            {:else}
                <div class="listbox-option cursor-default! gap-2.5!">
                    <span class={['size-1.5 shrink-0 rounded-full', dotClasses[parts.healthType]]}></span>
                    <span class="flex-1">Healthcheck</span>
                    <span class="inline-flex items-center gap-1.5">
                        {parts.healthLabel}
                        {#if parts.healthLabel === 'Not configured'}
                            <Helper label="About unconfigured healthchecks" helper={healthHelper} />
                        {/if}
                    </span>
                </div>
            {/if}
        </div>
    {/if}
</div>

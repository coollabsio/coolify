<script lang="ts" module>
    export type DashboardDeployment = {
        uuid: string;
        url: string;
        applicationName: string;
        pullRequestId: number | null;
        environmentPath: string;
        serverName: string | null;
        status: string;
        statusType: StatusBadgeType;
        spinning: boolean;
        createdAt: string | null;
        createdAtTitle: string | null;
        createdAtHuman: string | null;
        finishedAt: string | null;
        finishedAtTitle: string | null;
        finishedAtHuman: string | null;
    };
    export type DashboardDeployments = { active: DashboardDeployment[]; recent: DashboardDeployment[] };

    import type { StatusBadgeType } from '@/components/ui/StatusBadge.svelte';
</script>

<script lang="ts">
    // livewire/dashboard/active-deployments.blade.php (Livewire\Dashboard\ActiveDeployments): the running or queued
    // deployments and the newest finished ones of the team. The page polls the `deployments` prop every 3 s.
    import AppLink from '@/components/ui/AppLink.svelte';
    import SectionHeading from '@/components/ui/SectionHeading.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';

    let { deployments }: { deployments: DashboardDeployments } = $props();

    const hasActive = $derived(deployments.active.length > 0);
    const hasRecent = $derived(deployments.recent.length > 0);
    const hasAny = $derived(hasActive || hasRecent);

    const rowClass = 'dashboard-deployment-table-grid group block border-b border-neutral-200 px-4 py-3 transition-colors last:border-b-0 hover:bg-neutral-50 focus-visible:z-10 focus-visible:bg-coollabs/10 focus-visible:ring-1 focus-visible:ring-inset focus-visible:ring-coollabs focus-visible:ring-offset-0 @2xl:grid @2xl:items-center @2xl:gap-4 dark:border-white/[0.08] dark:hover:bg-white/[0.025] dark:focus-visible:bg-brand/10 dark:focus-visible:ring-brand-light';
    const headClass = 'dashboard-deployment-table-grid hidden items-center gap-4 border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[11px] font-medium text-neutral-500 @2xl:grid dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint';
</script>

{#snippet row(deployment: DashboardDeployment, finished: boolean)}
    {@const time = finished ? deployment.finishedAt : deployment.createdAt}
    {@const timeTitle = finished ? deployment.finishedAtTitle : deployment.createdAtTitle}
    {@const timeHuman = finished ? deployment.finishedAtHuman : deployment.createdAtHuman}
    <AppLink href={deployment.url} class={rowClass}>
        <div class="min-w-0">
            <p class="truncate text-[13px] font-semibold text-black dark:text-fg">
                {deployment.applicationName}
            </p>
            {#if deployment.pullRequestId}
                <p class="mt-0.5 text-[11px] text-neutral-500 dark:text-fg-faint">
                    Pull request #{deployment.pullRequestId}
                </p>
            {/if}
        </div>

        <p class="hidden truncate text-[12px] text-neutral-500 @2xl:block dark:text-fg-dim">
            {deployment.environmentPath || '-'}
        </p>
        <p class="hidden truncate text-[12px] text-neutral-500 @2xl:block dark:text-fg-dim">
            {deployment.serverName || '-'}
        </p>
        <span class="hidden @2xl:block">
            <StatusBadge status={deployment.status} type={deployment.statusType} spinning={deployment.spinning} />
        </span>
        <p class="hidden truncate text-[12px] text-neutral-500 @2xl:block dark:text-fg-dim" title={finished ? (timeTitle ?? '') : undefined}>
            {timeHuman ?? '-'}
        </p>

        <div class="mt-3 flex min-w-0 items-center gap-3 @2xl:hidden">
            <StatusBadge status={deployment.status} type={deployment.statusType} spinning={deployment.spinning} />
            <p class="min-w-0 truncate text-[11px] text-neutral-500 dark:text-fg-faint">
                {deployment.environmentPath || '-'}
            </p>
            {#if time}
                <time datetime={time} title={timeTitle}
                    class="ml-auto shrink-0 whitespace-nowrap text-[11px] text-neutral-500 dark:text-fg-faint">
                    {timeHuman}
                </time>
            {/if}
        </div>
    </AppLink>
{/snippet}

<div class={['min-w-0', hasAny && 'mb-0!', !hasAny && 'hidden']}>
    {#if hasAny}
        <!-- Container breakpoints: the table needs room, which the dashboard column may not have. -->
        <section class="@container mb-0! min-w-0">
            <SectionHeading title={hasRecent ? 'Recent deployments' : 'Deployments'} class="py-1.5" />

            <div class="flex min-w-0 flex-col gap-4">
                {#if hasActive}
                    <div
                        class="overflow-hidden rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
                        <div class="border-b border-neutral-200 px-4 py-2.5 dark:border-white/[0.08]">
                            <h3 class="text-[11px]! leading-4! font-medium! text-neutral-500! dark:text-fg-faint!">
                                Active
                            </h3>
                            <p class="mt-0.5 text-[11px] text-neutral-500 dark:text-fg-faint">
                                Running or queued right now
                            </p>
                        </div>

                        <div class={headClass}>
                            <span>Application</span>
                            <span>Environment</span>
                            <span>Server</span>
                            <span>Status</span>
                            <span>Started</span>
                        </div>

                        {#each deployments.active as deployment (deployment.uuid)}
                            {@render row(deployment, false)}
                        {/each}
                    </div>
                {/if}

                {#if hasRecent}
                    <div
                        class="overflow-hidden rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
                        <div class={headClass}>
                            <span>Application</span>
                            <span>Environment</span>
                            <span>Server</span>
                            <span>Status</span>
                            <span>Finished</span>
                        </div>

                        {#each deployments.recent as deployment (deployment.uuid)}
                            {@render row(deployment, true)}
                        {/each}
                    </div>
                {/if}
            </div>
        </section>
    {/if}
</div>

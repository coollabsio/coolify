<script lang="ts" module>
    import type { ClusterLink } from '@/components/resource/clusterTypes';
    import type { ListboxOption } from '@/components/ui/Listbox.svelte';
    import type { StatusBadgeType } from '@/components/ui/StatusBadge.svelte';

    /** NodeWorkloadsPage::row(). */
    export type NodeWorkload = {
        uuid: string;
        name: string;
        kind: 'application' | 'database';
        href: string | null;
        status: string;
        statusType: StatusBadgeType;
        links: ClusterLink[];
        lastActivity: { text: string; tone: string; time: string; timestamp: string; href: string | null } | null;
        /** Null when the user cannot change the server, or when the application has no revision. */
        actions: { revision: string; isRunning: boolean; containerPresent: boolean; dnsName: string; moveTargets: ListboxOption[] } | null;
    };
</script>

<script lang="ts">
    // One application of livewire/node/partials/workloads.blade.php, with its menu, confirmations, and dialogs.
    import ClusterLinksMenu from '@/components/resource/ClusterLinksMenu.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SplitAction from '@/components/ui/SplitAction.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import { actionPath, nodeAction } from './action';
    import WorkloadDnsDialog from './WorkloadDnsDialog.svelte';
    import WorkloadMoveDialog from './WorkloadMoveDialog.svelte';

    let { workload, serverName, actionUrl }: { workload: NodeWorkload; serverName: string; actionUrl: string } = $props();

    let deploying = $state(false);
    let stopOpen = $state(false);
    let restartOpen = $state(false);
    let moveOpen = $state(false);
    let dnsOpen = $state(false);

    const kindTitle = $derived(workload.kind.charAt(0).toUpperCase() + workload.kind.slice(1));
    const activityTone = $derived({
        error: 'text-error',
        warning: 'text-warning-700 dark:text-warning',
        active: 'text-neutral-700 dark:text-fg-dim',
    }[workload.lastActivity?.tone ?? ''] ?? 'text-neutral-500 dark:text-fg-faint');

    async function deploy(revision: string): Promise<void> {
        deploying = true;
        await nodeAction(actionPath(actionUrl, 'deploy'), { revision }, ['workloads']);
        deploying = false;
    }

    async function manage(operation: 'restart' | 'stop' | 'remove'): Promise<true> {
        await nodeAction(actionPath(actionUrl, 'manage'), { operation, workload: workload.uuid }, ['workloads']);
        return true;
    }
</script>

{#snippet menuItem(icon: string, label: string, onclick: () => void, iconClass = 'opacity-70')}
    <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem" {onclick}>
        <Reicon name={icon} class="size-3.5 {iconClass}" />
        {label}
    </button>
{/snippet}

<div data-node-workload-row class="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 px-4 py-3">
    <div class="relative w-full min-w-0 sm:w-auto sm:flex-1">
        <div class="flex min-w-0 items-center gap-2">
            {#if workload.href}
                <AppLink href={workload.href} class="min-w-0 truncate text-[13px] font-semibold text-black hover:underline dark:text-fg">{workload.name}</AppLink>
            {:else}
                <span class="min-w-0 truncate text-[13px] font-semibold text-black dark:text-fg">{workload.name}</span>
            {/if}
            <StatusBadge class="shrink-0" status={workload.status} type={workload.statusType} />
            <!-- Below sm the panel spans the row like on the application page, above it sits under the trigger. -->
            <div class="flex shrink-0 sm:relative">
                <ClusterLinksMenu links={workload.links} isStack={false} compact />
            </div>
        </div>
        <p data-node-workload-activity class="mt-1 truncate text-[12px] leading-4 {activityTone}">
            {#if workload.lastActivity?.href}
                <AppLink href={workload.lastActivity.href} class="hover:underline" title={workload.lastActivity.timestamp}>
                    {workload.lastActivity.text} {workload.lastActivity.time}
                </AppLink>
            {:else if workload.lastActivity}
                <span title={workload.lastActivity.timestamp}>{workload.lastActivity.text} {workload.lastActivity.time}</span>
            {:else}
                No activity on this server yet
            {/if}
        </p>
    </div>

    {#if workload.actions}
        {@const { revision, isRunning, containerPresent, dnsName, moveTargets } = workload.actions}
        <!-- components/cluster-applications/deployment-actions.blade.php with the items of the server page -->
        <SplitAction id="node-workload-actions-{workload.uuid}" class="shrink-0" mainProps={{ disabled: deploying, onclick: () => deploy(revision) }}>
            {#snippet main()}
                <Reicon name={isRunning ? 'refresh' : 'play-circle'} class="size-3.5" />
                {!isRunning && workload.kind === 'database' ? 'Start' : 'Deploy'}
            {/snippet}
            {#snippet children(close)}
                {#if isRunning}
                    {@render menuItem('restart', 'Restart', () => { close(); restartOpen = true; })}
                    {@render menuItem('stop-circle', 'Stop', () => { close(); stopOpen = true; }, 'text-error')}
                {:else if containerPresent}
                    {@render menuItem('stop-circle', 'Remove container', () => { close(); stopOpen = true; }, 'text-error')}
                {/if}
                <div class="my-1 border-t border-neutral-200 first:hidden dark:border-white/[0.08]" role="separator"></div>
                {#if moveTargets.length > 0}
                    {@render menuItem('transfer', 'Move to another server…', () => { close(); moveOpen = true; })}
                {/if}
                {@render menuItem('globe', 'Edit internal DNS name…', () => { close(); dnsOpen = true; })}
            {/snippet}
        </SplitAction>

        <!-- Programmatic open only (the menu). -->
        <div class="hidden" aria-hidden="true">
            {#key isRunning}
                <ModalConfirmation title={isRunning ? `Confirm ${kindTitle} Stopping?` : 'Confirm Container Removal?'}
                    buttonTitle={isRunning ? 'Stop' : 'Remove container'} bind:open={stopOpen}
                    actions={isRunning
                        ? [`This ${workload.kind} will be stopped on ${serverName}.`, `Other servers of the ${workload.kind} are not affected.`]
                        : [`The exited ${workload.kind} container will be removed from ${serverName}.`, `Deploy the ${workload.kind} to create it again.`]}
                    confirmWithText={false} confirmWithPassword={false} step1ButtonText="Continue" step2ButtonText="Confirm"
                    onsubmit={() => manage(isRunning ? 'stop' : 'remove')}>
                    {#snippet trigger()}<button type="button">Stop</button>{/snippet}
                </ModalConfirmation>
                <ModalConfirmation title="Confirm {kindTitle} Restart?" buttonTitle="Restart" bind:open={restartOpen}
                    actions={[`This ${workload.kind} will be restarted on ${serverName} without rebuilding.`]}
                    confirmWithText={false} confirmWithPassword={false} step2ButtonText="Confirm" onsubmit={() => manage('restart')}>
                    {#snippet trigger()}<button type="button">Restart</button>{/snippet}
                </ModalConfirmation>
            {/key}
            {#if moveTargets.length > 0}
                <WorkloadMoveDialog bind:open={moveOpen} {workload} targets={moveTargets} url={actionPath(actionUrl, 'move')} />
            {/if}
            <WorkloadDnsDialog bind:open={dnsOpen} {workload} {dnsName} url={actionPath(actionUrl, 'dns-name')} />
        </div>
    {/if}
</div>

<script lang="ts">
    // livewire/node/partials/sentinel.blade.php (the `sentinel` section of Livewire\Node\Show).
    import { router } from '@inertiajs/svelte';
    import NodeLayout from '@/components/cluster/NodeLayout.svelte';
    import { pollProps } from '@/components/cluster/poll.svelte';
    import type { NodeLayoutData } from '@/components/cluster/types';
    import { actionPath, nodeAction } from '@/components/node/action';
    import SentinelTroubleshooting, { type SentinelManagement } from '@/components/node/SentinelTroubleshooting.svelte';
    import LoadingOnButton from '@/components/ui/LoadingOnButton.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import Dropdown from '@/components/ui/table/Dropdown.svelte';
    import { toast } from '@/lib/toast';

    let { nodeLayout, sentinel, connectionPolls, actionUrl }: {
        nodeLayout: NodeLayoutData;
        /** NodeSentinelStatus::describe(). */
        sentinel: {
            isConnected: boolean;
            lastHeartbeat: string | null;
            details: Record<string, string>;
            installedVersion: string | null;
            latestVersion: string | null;
            upgradeAvailable: boolean;
            upgradeActive: boolean;
            upgradeStatusLabel: string | null;
            management: SentinelManagement | null;
        };
        connectionPolls: number;
        actionUrl: string;
    } = $props();

    const reloaded = ['sentinel', 'nodeLayout'];
    /** The actions that make Sentinel reconnect: the page then follows the connection for a short time. */
    const reconnects = ['restart', 'install', 'repair-trust', 'rotate-token'];
    let running = $state<string | null>(null);
    /** Polls left for the connection state (Show::$fluxConnectionPolls). */
    let pollsLeft = $state(0);
    const management = $derived(sentinel.management);

    // wire:poll.5s="pollSentinelUpgrade", else wire:poll.3s="pollFluxConnection".
    pollProps(() => sentinel.upgradeActive, reloaded, 5);
    $effect(() => {
        if (sentinel.upgradeActive || pollsLeft === 0) {
            return;
        }
        const timer = setInterval(() => {
            if (document.visibilityState === 'visible') {
                router.reload({ only: reloaded, onFinish: () => (pollsLeft = Math.max(0, pollsLeft - 1)) });
            }
        }, 3000);
        return () => clearInterval(timer);
    });

    function refresh(): void {
        running = 'refresh';
        router.reload({
            only: reloaded,
            onSuccess: () => toast('info', 'Info', 'Flux connection state refreshed.'),
            onFinish: () => (running = null),
        });
    }

    async function run(action: string): Promise<true> {
        running = action;
        const { succeeded } = await nodeAction(actionPath(actionUrl, action), {}, action === 'test' ? [] : reloaded);
        running = null;
        if (succeeded && reconnects.includes(action)) {
            pollsLeft = connectionPolls;
        }
        return true;
    }

    const isMenuLoading = $derived(running !== null && ['refresh', 'test', 'upgrade', 'restart', 'install'].includes(running));
</script>

{#snippet item(icon: string, label: string, onclick: () => void, title?: string)}
    <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem" {onclick} {title}>
        <Reicon name={icon} class="size-3.5 shrink-0 opacity-70" />
        {label}
    </button>
{/snippet}

<NodeLayout {nodeLayout} activeMenu="sentinel">
    <SettingsSection id="node-sentinel-connection-section" title="Sentinel"
        helper="Sentinel runs on the server as a systemd service and keeps a secure control connection to Coolify.">
        {#snippet actions()}
            <Dropdown panelClass="w-64!" role="menu">
                {#snippet trigger(open)}
                    <button type="button" id="node-sentinel-actions" class="button gap-1.5" aria-haspopup="menu" aria-expanded={open}>
                        {#if isMenuLoading}
                            <LoadingOnButton />
                        {/if}
                        Actions
                        <Reicon name="chevron-down" class="size-3 transition-transform {open ? 'rotate-180' : ''}" />
                    </button>
                {/snippet}
                {#snippet children(close)}
                    {@render item('refresh', 'Refresh status', () => { close(); refresh(); })}
                    {#if management}
                        {@render item('link', 'Test connection', () => { close(); void run('test'); })}
                        <div class="my-1 border-t border-neutral-200 dark:border-white/[0.08]" role="separator"></div>
                        {#if sentinel.upgradeAvailable && !sentinel.upgradeActive}
                            <ModalConfirmation title="Upgrade Sentinel?" buttonFullWidth
                                actions={[
                                    `Sentinel ${sentinel.latestVersion} is installed on this server over SSH and the service restarts.`,
                                    'The control connection drops briefly while Sentinel restarts.',
                                    `If Sentinel does not reconnect within ${management.reconnectTimeout}, the previous version is restored over SSH.`,
                                ]}
                                confirmWithText={false} confirmWithPassword={false} step2ButtonText="Upgrade Sentinel" onsubmit={() => run('upgrade')}>
                                {#snippet content()}{@render item('server-update', `Upgrade to ${sentinel.latestVersion}`, close)}{/snippet}
                            </ModalConfirmation>
                        {/if}
                        <ModalConfirmation title="Restart Sentinel?" buttonFullWidth actions={['Sentinel restarts on this server.']}
                            confirmWithText={false} confirmWithPassword={false} warningMessage="The control connection drops briefly."
                            step2ButtonText="Restart Sentinel" onsubmit={() => run('restart')}>
                            {#snippet content()}{@render item('restart', 'Restart Sentinel', close)}{/snippet}
                        </ModalConfirmation>
                        {#if !sentinel.isConnected || sentinel.installedVersion === null}
                            {@render item('bandage', 'Reinstall', () => { close(); void run('install'); }, 'Install Sentinel again over SSH to repair it')}
                        {/if}
                    {/if}
                {/snippet}
            </Dropdown>
        {/snippet}

        <div class="flex flex-col gap-5">
            <dl class="grid gap-x-6 gap-y-5 sm:grid-cols-2 lg:grid-cols-5">
                <div>
                    <dt class="text-xs font-medium text-neutral-500 dark:text-fg-dim">Connection</dt>
                    <dd class="mt-1">
                        <StatusBadge status={sentinel.isConnected ? 'Connected' : 'Disconnected'} type={sentinel.isConnected ? 'success' : 'warning'} />
                    </dd>
                </div>
                {#each Object.entries(sentinel.details) as [label, value] (label)}
                    <div class="min-w-0">
                        <dt class="text-xs font-medium text-neutral-500 dark:text-fg-dim">{label}</dt>
                        <dd class="mt-1 truncate text-sm font-medium text-neutral-950 dark:text-fg"
                            title={label === 'Last heartbeat' ? (sentinel.lastHeartbeat ?? undefined) : undefined}>{value}</dd>
                    </div>
                {/each}
                <div class="min-w-0">
                    <dt class="text-xs font-medium text-neutral-500 dark:text-fg-dim">Latest version</dt>
                    <dd class="mt-1 flex min-w-0 flex-wrap items-center gap-2">
                        <span class="truncate text-sm font-medium text-neutral-950 dark:text-fg">{sentinel.latestVersion ?? 'Unavailable'}</span>
                        {#if sentinel.upgradeActive}
                            <StatusBadge status="Upgrade {sentinel.upgradeStatusLabel?.toLowerCase()}" type="warning" />
                        {:else if sentinel.upgradeAvailable}
                            <StatusBadge status="Upgrade available" type="warning" />
                        {:else if sentinel.latestVersion !== null && sentinel.installedVersion !== null}
                            <StatusBadge status="Up to date" type="success" />
                        {/if}
                    </dd>
                </div>
            </dl>

            {#if management?.lastUpgrade}
                <div class="flex flex-wrap items-center gap-2 text-[12px] text-neutral-600 dark:text-fg-dim">
                    <span>Last upgrade to {management.lastUpgrade.version}</span>
                    <StatusBadge status={management.lastUpgrade.status} type={management.lastUpgrade.type} />
                    {#if management.lastUpgrade.error}
                        <p class="w-full text-red-600 dark:text-red-400">{management.lastUpgrade.error}</p>
                    {/if}
                </div>
            {/if}
        </div>
    </SettingsSection>

    {#if management}
        <SentinelTroubleshooting {management} {running} onrun={run} />
    {/if}
</NodeLayout>

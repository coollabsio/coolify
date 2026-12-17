<script lang="ts">
    // livewire/project/shared/destination.blade.php (Sections\ServersSection): the servers of an application (primary,
    // additional, and the ones it can be added to) or the server of a database.
    import { router } from '@inertiajs/svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Helper from '@/components/ui/Helper.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';
    import StatusSummary from '@/components/ui/StatusSummary.svelte';
    import { submitConfirmation, type ConfirmationPayload } from '@/lib/confirmation';
    import { onTeamEvent } from '@/lib/realtime';
    import { clickOutside } from '@/lib/shell.svelte';
    import { sectionRequest, type SectionResource } from '../section';

    type Primary = {
        serverName: string;
        serverUrl: string;
        network: string;
        status: string;
        restartLimit: { count: number } | null;
        networkId?: number;
        serverId?: number;
    };
    type Additional = { id: number; serverId: number; serverName: string; serverUrl: string; network: string; status: string };
    type AvailableNetwork = { id: number; serverId: number; serverName: string; name: string };

    let { sectionProps }: {
        resource: SectionResource;
        sectionProps: {
            isApplication: boolean;
            primary: Primary;
            canUpdate?: boolean;
            canDeploy?: boolean;
            isCompose?: boolean;
            hasPersistentStorages?: boolean;
            additional?: Additional[];
            networks?: AvailableNetwork[];
            urls?: { stop: string; redeploy: string; promote: string; add: string; remove: string };
        };
    } = $props();

    let openMenu = $state<string | null>(null);
    let removeOpen = $state<Record<number, boolean>>({});
    let busy = $state<string | null>(null);

    const additional = $derived(sectionProps.additional ?? []);
    const networks = $derived(sectionProps.networks ?? []);

    // Destination listens to ApplicationStatusChanged (loadData) and ServiceStatusChanged (mount).
    onTeamEvent('ApplicationStatusChanged', ['sectionProps']);
    onTeamEvent('ServiceStatusChanged', ['sectionProps']);

    async function run(key: string, url: string | undefined, data: Record<string, unknown>): Promise<void> {
        openMenu = null;
        if (!url) {
            return;
        }
        busy = key;
        const result = await sectionRequest<{ redirect?: string }>(url, data, { reload: [] });
        busy = null;
        if (result.ok && result.body?.redirect) {
            router.visit(result.body.redirect);
        } else if (result.ok) {
            router.reload({ only: ['sectionProps'] });
        }
    }

    const redeploy = (networkId: number, serverId: number) => run(`redeploy-${networkId}`, sectionProps.urls?.redeploy, { networkId, serverId });
    const stop = (serverId: number) => run(`stop-${serverId}`, sectionProps.urls?.stop, { serverId });
    const promote = (networkId: number, serverId: number) => run(`promote-${networkId}`, sectionProps.urls?.promote, { networkId, serverId });
    const add = (networkId: number, serverId: number) => run(`add-${networkId}`, sectionProps.urls?.add, { networkId, serverId });

    function remove(destination: Additional, payload: ConfirmationPayload) {
        return submitConfirmation(sectionProps.urls!.remove, payload, {
            only: ['sectionProps'],
            data: { networkId: destination.id, serverId: destination.serverId },
        });
    }

    /** The headline of a status such as "running:healthy" (Str::headline of the part before the colon). */
    function headline(value: string): string {
        return value
            .replace(/([a-z0-9])([A-Z])/g, '$1 $2')
            .split(/[\s_-]+/)
            .filter(Boolean)
            .map((word) => word.charAt(0).toUpperCase() + word.slice(1))
            .join(' ');
    }

    /** components/status/running.blade.php and restarting.blade.php: "Running (healthy)". */
    function badgeStatus(status: string): { label: string; health: string | null } {
        if (status.includes('(')) {
            return { label: status, health: null };
        }
        if (status.includes(':')) {
            const [container, health] = status.split(':');
            const label = headline(container);

            return { label: health ? `${label} (${health})` : label, health: health ?? null };
        }

        return { label: headline(status), health: null };
    }

    // The database view: the status of x-status.running / restarting / stopped, or a plain badge.
    const databaseStatus = $derived.by(() => {
        const status = sectionProps.primary.status ?? '';
        if (status.startsWith('running')) {
            const { label, health } = badgeStatus(status);

            return {
                kind: 'running' as const,
                label,
                unknown: status.includes('unknown') || (health ?? '').includes('unknown'),
                unhealthy: status.includes('unhealthy') || (health ?? '').includes('unhealthy'),
            };
        }
        if (status.startsWith('starting') || status.startsWith('restarting')) {
            return { kind: 'restarting' as const, label: badgeStatus(status).label };
        }
        if (status.startsWith('exited')) {
            return { kind: 'stopped' as const };
        }
        const label = headline(status.split(':')[0] ?? '') || 'Unknown';

        return { kind: 'other' as const, label, type: 'neutral' as StatusBadgeType };
    });

</script>

{#snippet unhealthyHelper()}
    Unhealthy state. <span class="dark:text-warning text-coollabs">The health check is failing.</span><br><br>This resource will <span class="dark:text-warning text-coollabs">NOT work with Traefik</span> as it expects a healthy state. Your action is required to fix the health check or the underlying issue causing it to fail.<br><br>More details in the <a href="https://coolify.io/docs/knowledge-base/proxy/traefik/healthchecks" class="underline dark:text-warning text-coollabs" target="_blank">documentation</a>.
{/snippet}

{#snippet noHealthcheckHelper()}
    No health check configured. <span class="dark:text-brand-light text-coollabs">The resource may be functioning normally.</span><br><br>Traefik and Caddy will route traffic to this container even without a health check. However, configuring a health check is recommended to ensure the resource is ready before receiving traffic.<br><br>More details in the <a href="https://coolify.io/docs/knowledge-base/proxy/traefik/healthchecks" class="underline dark:text-brand-light text-coollabs" target="_blank">documentation</a>.
{/snippet}

<svelte:window onkeydown={(event) => event.key === 'Escape' && (openMenu = null)} />

{#snippet serverIcon(size: 'lg' | 'md', icon = 'servers')}
    <div class={['flex shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-500 ring-1 ring-neutral-200 dark:bg-white/[0.05] dark:text-fg-dim dark:ring-white/[0.07]', size === 'lg' ? 'size-10' : 'size-9']}>
        <Reicon name={icon} class={size === 'lg' ? 'size-5' : 'size-[18px]'} />
    </div>
{/snippet}

{#snippet networkLine(network: string)}
    <p class="mt-1 flex flex-wrap items-center gap-1.5 text-[13px] text-neutral-500 dark:text-fg-dim">
        <span>Network</span>
        <code class="rounded bg-neutral-100 px-1.5 py-0.5 font-mono text-xs text-neutral-700 dark:bg-white/[0.05] dark:text-fg-dim">{network}</code>
    </p>
{/snippet}

{#snippet primaryBadge()}
    <span class="rounded-sm bg-coollabs/10 px-1.5 py-0.5 text-[11px] font-medium text-coollabs dark:bg-brand/15 dark:text-brand-light">
        Primary
    </span>
{/snippet}

{#snippet restartLimit()}
    {#if sectionProps.primary.restartLimit}
        <StatusBadge status="Restart limit reached" type="warning"
            title={`Container has crashed and Coolify stopped it after ${sectionProps.primary.restartLimit.count} restart attempts.`} />
    {/if}
{/snippet}

{#snippet menu(key: string, items: import('svelte').Snippet)}
    <div class="relative" use:clickOutside={() => openMenu === key && (openMenu = null)}>
        <button type="button" class="button gap-1.5" title="Server actions" onclick={() => (openMenu = openMenu === key ? null : key)}
            aria-expanded={openMenu === key} aria-haspopup="menu">
            Actions
            <span class={['inline-flex transition-transform', openMenu === key && 'rotate-180']}>
                <Reicon name="chevron-down" class="size-3 opacity-55" />
            </span>
        </button>
        {#if openMenu === key}
            <div class="listbox-panel top-full! right-0! left-auto! z-[90]! mt-1! w-52! min-w-52!" role="menu">
                {@render items()}
            </div>
        {/if}
    </div>
{/snippet}

<div>
    {#if sectionProps.isApplication}
        {@const primary = sectionProps.primary}
        <div class="flex flex-col gap-6">
            <SettingsSection id="primary-server-section" title="Primary server"
                helper="The default server and network used for this application's deployments.">
                <div class="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
                    <div class="flex min-w-0 items-center gap-3">
                        {@render serverIcon('lg')}
                        <div class="min-w-0">
                            <div class="flex flex-wrap items-center gap-2">
                                <h4 class="truncate text-sm font-semibold text-black dark:text-fg">
                                    {primary.serverName}
                                </h4>
                                {@render primaryBadge()}
                                <StatusSummary status={primary.status} />
                            </div>
                            {@render networkLine(primary.network)}
                        </div>
                    </div>

                    <div class="flex flex-wrap items-center gap-2 sm:justify-end">
                        <AppLink href={primary.serverUrl} class="button">Open server</AppLink>
                        {@render restartLimit()}
                        {#if additional.length > 0 && sectionProps.canDeploy}
                            {#snippet primaryItems()}
                                <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem"
                                    onclick={() => redeploy(primary.networkId!, primary.serverId!)}>
                                    <Reicon name="refresh" class="size-3.5 opacity-70" />
                                    Deploy
                                </button>
                                {#if primary.status.startsWith('running')}
                                    <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem"
                                        onclick={() => stop(primary.serverId!)}>
                                        <Reicon name="stop-circle" class="size-3.5 text-error" />
                                        Stop
                                    </button>
                                {/if}
                            {/snippet}
                            {@render menu('primary', primaryItems)}
                        {/if}
                    </div>
                </div>
            </SettingsSection>

            {#if additional.length > 0 && !sectionProps.isCompose}
                <SettingsSection id="additional-servers-section" title="Additional servers"
                    helper="Deploy this application to more servers and choose which destination is primary." flush>
                    <div class="divide-y divide-neutral-200 dark:divide-white/[0.07]">
                        {#each additional as destination (destination.id)}
                            <div class="flex flex-col gap-4 px-4 py-4 lg:flex-row lg:items-center lg:justify-between">
                                <div class="flex min-w-0 items-center gap-3">
                                    {@render serverIcon('md')}
                                    <div class="min-w-0">
                                        <div class="flex flex-wrap items-center gap-2">
                                            <h4 class="truncate text-sm font-semibold text-black dark:text-fg">
                                                {destination.serverName}
                                            </h4>
                                            <StatusSummary status={destination.status} />
                                        </div>
                                        {@render networkLine(destination.network)}
                                    </div>
                                </div>

                                <div class="flex flex-wrap items-center gap-2 lg:justify-end">
                                    <AppLink href={destination.serverUrl} class="button">Open server</AppLink>
                                    {#if sectionProps.canDeploy}
                                        {#snippet additionalItems()}
                                            <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem"
                                                onclick={() => redeploy(destination.id, destination.serverId)}>
                                                <Reicon name="refresh" class="size-3.5 opacity-70" />
                                                Deploy
                                            </button>
                                            {#if sectionProps.canUpdate}
                                                <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem"
                                                    onclick={() => promote(destination.id, destination.serverId)}>
                                                    <Reicon name="shield-star" class="size-3.5 opacity-70" />
                                                    Make primary
                                                </button>
                                            {/if}
                                            {#if destination.status.startsWith('running')}
                                                <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem"
                                                    onclick={() => stop(destination.serverId)}>
                                                    <Reicon name="stop-circle" class="size-3.5 text-error" />
                                                    Stop
                                                </button>
                                            {/if}
                                            {#if sectionProps.canUpdate}
                                                <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem"
                                                    onclick={() => { openMenu = null; removeOpen[destination.id] = true; }}>
                                                    <Reicon name="trash" class="size-3.5 text-error" />
                                                    Remove
                                                </button>
                                            {/if}
                                        {/snippet}
                                        {@render menu(`destination-${destination.id}`, additionalItems)}
                                    {/if}
                                    {#if sectionProps.canUpdate}
                                        <div class="hidden" aria-hidden="true">
                                            {#snippet removeTrigger()}
                                                <button type="button">Remove</button>
                                            {/snippet}
                                            <ModalConfirmation title="Remove server from application?" isErrorButton buttonTitle="Remove"
                                                bind:open={removeOpen[destination.id]} trigger={removeTrigger}
                                                actions={['This will stop the application on this server and remove it as a deployment destination.']}
                                                confirmationText={destination.serverName}
                                                confirmationLabel="Enter the server name to confirm removal"
                                                shortConfirmationLabel="Server name"
                                                onsubmit={(payload) => remove(destination, payload)} />
                                        </div>
                                    {/if}
                                </div>
                            </div>
                        {/each}
                    </div>
                </SettingsSection>
            {/if}

            {#if !sectionProps.isCompose}
                <SettingsSection id="available-servers-section" title="Add another server"
                    helper="Attach another available server and network as a deployment destination." flush={!sectionProps.hasPersistentStorages}>
                    {#if sectionProps.hasPersistentStorages}
                        <Callout type="warning" title="Additional servers are unavailable">
                            This application has persistent storage volumes. Applications with persistent storage
                            cannot use multiple servers because those volumes are not shared between hosts.
                        </Callout>
                    {:else if networks.length > 0}
                        <div class="divide-y divide-neutral-200 dark:divide-white/[0.07]">
                            {#each networks as network (network.id)}
                                <div class="flex flex-col gap-3 px-4 py-4 sm:flex-row sm:items-center sm:justify-between">
                                    <div class="flex min-w-0 items-center gap-3">
                                        {@render serverIcon('md', 'plus')}
                                        <div class="min-w-0">
                                            <h4 class="truncate text-sm font-semibold text-black dark:text-fg">
                                                {network.serverName}
                                            </h4>
                                            <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">
                                                Network
                                                <code class="ml-1 rounded bg-neutral-100 px-1.5 py-0.5 font-mono text-xs text-neutral-700 dark:bg-white/[0.05] dark:text-fg-dim">{network.name}</code>
                                            </p>
                                        </div>
                                    </div>
                                    <Button authDisabled={!sectionProps.canUpdate} disabled={!sectionProps.canUpdate}
                                        loading={busy === `add-${network.id}`} onclick={() => add(network.id, network.serverId)}>
                                        Add server
                                    </Button>
                                </div>
                            {/each}
                        </div>
                    {:else}
                        <Empty size="sm" title="No servers available"
                            description="Every usable server is already attached, or no additional server networks are configured."
                            iconName="servers" />
                    {/if}
                </SettingsSection>
            {/if}
        </div>
    {:else}
        <!-- Databases are single-server only; match the application primary card without multi-server UI. -->
        {@const primary = sectionProps.primary}
        <div class="flex flex-col gap-6">
            <SettingsSection id="primary-server-section" title="Primary server" helper="The server and network used by this resource.">
                <div class="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
                    <div class="flex min-w-0 items-center gap-3">
                        {@render serverIcon('lg')}
                        <div class="min-w-0">
                            <div class="flex flex-wrap items-center gap-2">
                                <h4 class="truncate text-sm font-semibold text-black dark:text-fg">
                                    {primary.serverName}
                                </h4>
                                {@render primaryBadge()}
                            </div>
                            {@render networkLine(primary.network)}
                        </div>
                    </div>

                    <div class="flex flex-wrap items-center gap-2 sm:justify-end">
                        <AppLink href={primary.serverUrl} class="button">Open server</AppLink>
                        {@render restartLimit()}
                        {#if databaseStatus.kind === 'running'}
                            <div class="flex items-center gap-1 leading-none">
                                <StatusBadge status={databaseStatus.label} type="success" />
                                {#if databaseStatus.unknown}
                                    <div>
                                        <Helper helper={noHealthcheckHelper}>
                                            {#snippet icon()}
                                                <StatusBadge status="No healthcheck" type="warning" class="cursor-help" />
                                            {/snippet}
                                        </Helper>
                                    </div>
                                {/if}
                                {#if databaseStatus.unhealthy}
                                    <div>
                                        <Helper helper={unhealthyHelper}>
                                            {#snippet icon()}
                                                <StatusBadge status="Unhealthy" type="warning" class="cursor-help" />
                                            {/snippet}
                                        </Helper>
                                    </div>
                                {/if}
                            </div>
                        {:else if databaseStatus.kind === 'restarting'}
                            <StatusBadge status={databaseStatus.label} type="warning" />
                        {:else if databaseStatus.kind === 'stopped'}
                            <StatusBadge status="Stopped" type="neutral" />
                        {:else}
                            <StatusBadge status={databaseStatus.label} type={databaseStatus.type} />
                        {/if}
                    </div>
                </div>
            </SettingsSection>
        </div>
    {/if}
</div>

<script lang="ts" module>
    import type { Snippet } from 'svelte';
    import type { ResourceLayoutData } from './types';

    export type ResourceLayoutProps = {
        /** The `layout` prop of App\Http\Controllers\Web\Resource\ResourceLayout::props(). */
        layout: ResourceLayoutData;
        /** The section (the grid cell next to the in-page sidebar). */
        children: Snippet;
        /** Above the sidebar and the section (the service template update banner). */
        banner?: Snippet;
        /** Classes of the root, the section, and the grid, for pages with another frame (the deployment logs). */
        rootClass?: string;
        sectionClass?: string;
        gridClass?: string;
        /** Only the main-sidebar copy of the resource menu (x-application.configuration-sidebar nav-only): a deeper
         *  page (a backup schedule) keeps it one Back away and renders its own menu in the page. */
        navOnly?: boolean;
        /** The application configuration checker (pages without livewire:project.shared.configuration-checker hide it). */
        checker?: boolean;
        /** Page props that depend on the container status: they reload together with `layout` after a status check. */
        statusProps?: string[];
    };
</script>

<script lang="ts">
    // The frame of the resource configuration pages: the configuration checker, the heading
    // (livewire/project/{application,database,service}/heading.blade.php: name, status, links, actions in the top
    // bar, confirmations, startup log), the resource meta of the top breadcrumb (status component and star), and the
    // sidebar (components/{application,database,service}/configuration-sidebar.blade.php). The live state comes from
    // ResourceLayoutController (10 s poll and team events), like the Livewire polls and listeners.
    import { page, router } from '@inertiajs/svelte';
    import { onMount, untrack } from 'svelte';
    import ActivityLog from '@/components/server/ActivityLog.svelte';
    import { listenTeamEvent, requestJson, teleport } from '@/components/server/api';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import LoadingOnButton from '@/components/ui/LoadingOnButton.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import type { ConfirmationPayload } from '@/lib/confirmation';
    import ProcessDialog from '@/components/ui/ProcessDialog.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SplitAction from '@/components/ui/SplitAction.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import StatusSummary from '@/components/ui/StatusSummary.svelte';
    import HudChip from '@/components/project-config/HudChip.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import { visit, openPage } from '@/lib/shell.svelte';
    import { toast } from '@/lib/toast';
    import ConfigurationChecker from './ConfigurationChecker.svelte';
    import ImageScanGate from './ImageScanGate.svelte';
    import LinksMenu from './LinksMenu.svelte';
    import ResourceMenu from './ResourceMenu.svelte';
    import ServiceMissingEnvActions from './ServiceMissingEnvActions.svelte';
    import type { ResourceLive } from './types';
    import { onPropReload } from '@/lib/propReload';

    let {
        layout,
        children,
        banner,
        rootClass = undefined,
        sectionClass = 'application-settings-workspace mt-4 w-full max-w-none lg:mt-0',
        gridClass = 'grid min-w-0 gap-8 xl:grid-cols-[210px_minmax(0,1fr)] xl:gap-8',
        navOnly = false,
        checker = true,
        statusProps = [],
    }: ResourceLayoutProps = $props();

    type ActionAnswer = {
        toasts?: { type: 'success' | 'error' | 'info' | 'warning'; title: string; description?: string }[];
        live?: ResourceLive;
        redirect?: string;
        activityId?: number;
        restartPlan?: { builds: boolean; reasons: string[] };
        reload?: boolean;
    };

    // The live state; a new `layout` prop from the server (page visit or partial reload) replaces it.
    let liveOverride = $state<ResourceLive | null>(null);
    let starred = $state(untrack(() => layout.live.starred));
    // Alpine `busy` (database) and `deploying` (service) of the headings.
    let busy = $state(false);
    let restartPlan = $state<{ builds: boolean; reasons: string[] }>({ builds: false, reasons: [] });
    let stopOpen = $state(false);
    let restartOpen = $state(false);
    let logsOpen = $state(false);
    let activityUrl = $state<string | null>(null);
    let loadingCompose = $state(false);
    let notFunctionalShown = false;

    const live = $derived(liveOverride ?? layout.live);
    const type = $derived(layout.type);
    const status = $derived(live.status || '');
    const exited = $derived(status.startsWith('exited'));
    const teamId = $derived((page.props.auth as { team?: { id: number } | null } | undefined)?.team?.id);
    const statusTitle = $derived(type === 'database' ? 'Database status' : type === 'service' ? 'Service status' : 'Application status');
    const containerName = $derived(type === 'service' ? 'Containers' : live.containerName ?? 'Container');
    const onGeneralPage = $derived(layout.menu.some((group) => group.items.some((item) => item.active && item.key === 'project.application.configuration')));
    const restartReasons = $derived(restartPlan.reasons.slice(0, 3).join(', ') + (restartPlan.reasons.length > 3 ? ` and ${restartPlan.reasons.length - 3} more` : ''));
    const dockerCleanup = $derived([{ id: 'docker_cleanup', label: layout.texts.dockerCleanup, checked: true }]);

    onPropReload('layout', () => {
        liveOverride = null;
        starred = layout.live.starred;
    });

    function actionUrl(action: string): string {
        return layout.urls.action.replace('__action__', action);
    }

    function openActivity(activityId: number): void {
        activityUrl = `${layout.urls.activity}/${activityId}`;
        logsOpen = true;
    }

    /** Sends a heading action and applies its answer: toasts, the live state, a redirect, or the startup log. */
    async function runAction(action: string, data: Record<string, unknown> = {}): Promise<ActionAnswer | null> {
        const body = await requestJson<ActionAnswer>(actionUrl(action), { method: 'POST', data });
        if (!body) {
            return null;
        }
        for (const item of body.toasts ?? []) {
            toast(item.type, item.title, item.description ?? '');
        }
        if (body.live) {
            liveOverride = body.live;
        }
        if (action === 'stop') {
            // The Livewire headings dispatch resourceStopStarted: the status shows the stop countdown at once.
            await refreshLive();
        }
        if (body.redirect) {
            openPage(body.redirect);
        }
        if (body.activityId) {
            openActivity(body.activityId);
        }
        if (body.reload) {
            router.reload();
        }
        return body;
    }

    async function refreshLive(): Promise<void> {
        const body = await requestJson<ResourceLive>(layout.urls.status);
        if (body) {
            liveOverride = body;
        }
    }

    // Service\Heading::$resourceStatuses: the statuses of the service's applications and databases at the last check.
    let resourceStatuses: string | null = null;

    /** Heading::checkStatus(): the 10 s poll and ServiceStatusChanged. */
    async function checkStatus(): Promise<void> {
        const body = await requestJson<{ live: ResourceLive; toasts: ActionAnswer['toasts']; resourceStatuses?: string }>(layout.urls.check, { method: 'POST' });
        if (!body) {
            return;
        }
        liveOverride = body.live;
        // Service\Heading::dispatchIfResourceStatusesChanged(): the resource cards (ServiceConfiguration) refresh.
        if (body.resourceStatuses !== undefined) {
            if (resourceStatuses !== null && body.resourceStatuses !== resourceStatuses) {
                window.dispatchEvent(new CustomEvent('service-resource-statuses-changed'));
            }
            resourceStatuses = body.resourceStatuses;
        }
        // "Server is not functional." on each poll, like the Livewire heading.
        for (const item of body.toasts ?? []) {
            if (!notFunctionalShown || item.description !== 'Server is not functional.') {
                toast(item.type, item.title, item.description ?? '');
            }
        }
    }

    // wire:poll.10000ms="checkStatus" of the headings, the polls of the status components, and the team events.
    $effect(() => {
        const id = teamId;
        const timer = setInterval(() => {
            if (document.visibilityState === 'visible') {
                checkStatus();
            }
        }, 10000);
        const stops = [
            listenTeamEvent(id, 'ServiceStatusChanged', () => checkStatus()),
            listenTeamEvent(id, 'ServiceChecked', () => {
                const props = untrack(() => statusProps);
                if (props.length) {
                    router.reload({ only: ['layout', ...props] });
                } else {
                    // Not a page request: SwitchToResourceTeam must not switch the session team on a poll.
                    refreshLive();
                }
            }),
            listenTeamEvent(id, 'ApplicationConfigurationChanged', () => refreshLive()),
            // The "deployment in progress" dot of the sidebar (Livewire DeploymentDot polls every 5 s).
            listenTeamEvent(id, 'DeploymentQueueChanged', () => {
                if (untrack(() => layout.type) === 'application') {
                    refreshLive();
                }
            }),
            listenTeamEvent(id, 'ApplicationStopFailed', (payload) => {
                // Application\Heading::stopFailed().
                if (untrack(() => layout.type) === 'application' && payload.applicationUuid === untrack(() => layout.uuid) && typeof payload.message === 'string') {
                    toast('error', 'Failed to stop the application.', payload.message);
                }
            }),
        ];
        return () => {
            clearInterval(timer);
            stops.forEach((stop) => stop());
        };
    });

    async function toggleStar(): Promise<void> {
        const body = await requestJson<{ starred: boolean }>(layout.urls.star, { method: 'POST' });
        if (body) {
            starred = body.starred;
        }
    }

    // --- Application ---

    async function deploy(forceRebuild = false): Promise<void> {
        await runAction('deploy', { force_rebuild: forceRebuild });
    }

    async function openRestart(): Promise<void> {
        const body = await runAction('restart-plan');
        if (body?.restartPlan) {
            restartPlan = body.restartPlan;
        }
        restartOpen = true;
    }

    async function loadCompose(onPageOpen = false): Promise<void> {
        loadingCompose = true;
        await runAction('load-compose', onPageOpen ? { on_page_open: true } : {});
        loadingCompose = false;
    }

    // Heading::$loadComposeOnOpen (x-init loadComposeFile(true)): the General page of a Compose application without a
    // Compose file loads it once when it opens, if the user can update the application.
    onMount(() => {
        if (layout.type === 'application' && onGeneralPage && layout.live.needsComposeFile && layout.canUpdate) {
            loadCompose(true);
        }
    });

    async function stop(payload: ConfirmationPayload): Promise<true> {
        await runAction('stop', { docker_cleanup: payload.selectedActions.includes('docker_cleanup') });
        return true;
    }

    // --- Database and service ---

    /** The startEvent / restartEvent scripts: reopen the log of a running start, else run the action. */
    async function startOrReopen(action: 'start' | 'restart' | 'pull-and-restart', info: string | null = null): Promise<void> {
        await refreshLive();
        if (live.isDeploymentProgress) {
            await runAction('reopen');
            busy = false;
            return;
        }
        busy = true;
        if (info) {
            toast('info', 'Info', info);
        }
        try {
            await runAction(action);
        } finally {
            busy = false;
        }
    }
</script>

{#snippet star(key: string)}
    <button type="button" onclick={toggleStar} data-star={key}
        title={starred ? 'Remove from the dashboard' : 'Add to the dashboard'}
        aria-label={starred ? 'Unstar' : 'Star'} aria-pressed={starred ? 'true' : 'false'}
        class={[
            'flex size-7 shrink-0 items-center justify-center rounded-md transition-colors hover:bg-neutral-100 dark:hover:bg-white/[0.05]',
            starred ? 'text-warning' : 'text-neutral-400 hover:text-black dark:text-fg-faint dark:hover:text-fg',
        ]}>
        <Reicon name={starred ? 'star-filled' : 'star'} />
    </button>
{/snippet}

{#snippet restartLimit()}
    {#if live.restartLimit}
        <StatusBadge status="Restart limit reached" type="warning"
            title={`Container has crashed and Coolify stopped it after ${live.restartLimit.count} restart attempts.`} />
    {/if}
{/snippet}

{#snippet deployingIndicator(label: string, className: string)}
    <!-- components/deploying-indicator.blade.php -->
    <button type="button" onclick={() => runAction('reopen')} title="{label}… View the log" aria-label="{label}… View the log"
        class={['inline-flex size-7 shrink-0 items-center justify-center rounded-md text-coollabs transition-colors hover:bg-neutral-100 dark:text-brand-light dark:hover:bg-white/[0.06]', className]}>
        <svg class="size-3.5 animate-spin" viewBox="0 0 24 24" fill="none" aria-hidden="true">
            <circle cx="12" cy="12" r="9" stroke="currentColor" stroke-width="2.5" opacity="0.25" />
            <path d="M21 12a9 9 0 0 0-9-9" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" />
        </svg>
    </button>
{/snippet}

{#snippet exitedApplicationMenu(close: () => void)}
    {#if !live.isSwarm}
        <button type="button" class={['listbox-option justify-start! gap-2.5!', live.isArchiveSource && 'listbox-option-disabled']} role="menuitem"
            disabled={live.isArchiveSource} title={live.isArchiveSource ? 'Archive sites build only from a new upload.' : undefined} onclick={() => { close(); deploy(true); }}>
            <Reicon name="refresh" class="size-3.5 opacity-70" />
            {live.stoppedAfterRestartLimit ? 'Retry deployment (without cache)' : 'Deploy (without cache)'}
        </button>
    {/if}
    {#if live.containerPresent}
        <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem" onclick={() => { close(); stopOpen = true; }}>
            <Reicon name="stop-circle" class="size-3.5 text-error" />
            Remove container
        </button>
    {/if}
{/snippet}

{#snippet stopMenuItem(close: () => void)}
    <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem" onclick={() => { close(); stopOpen = true; }}>
        <Reicon name="stop-circle" class="size-3.5 text-error" />
        Stop
    </button>
{/snippet}

{#snippet applicationActions(id: string)}
    {#if live.needsComposeFile}
        <div class={id === 'application-mobile-actions' ? 'flex items-center gap-1' : 'contents'}>
            {#if layout.canUpdate}
                <Button onclick={() => loadCompose()} loading={loadingCompose}>Load compose</Button>
            {/if}
            {#if layout.canDeploy}
                <Button {id} disabled class="split-action-main rounded-md!" tooltip="Load the Compose file before you deploy.">
                    <Reicon name="play-circle" class="size-3.5" />
                    Deploy
                </Button>
            {/if}
        </div>
    {:else if layout.canDeploy}
        {#if exited}
            <SplitAction {id} mainProps={{ onclick: () => deploy() }} children={!live.isSwarm || live.containerPresent ? exitedApplicationMenu : undefined}>
                {#snippet main()}
                    <Reicon name="play-circle" class="size-3.5" />
                    {live.stoppedAfterRestartLimit ? 'Retry deployment' : 'Deploy'}
                {/snippet}
            </SplitAction>
        {:else if live.isSwarm}
            <SplitAction {id} mainProps={{ onclick: () => (live.buildPack !== 'dockercompose' ? deploy() : (stopOpen = true)) }}
                children={live.buildPack !== 'dockercompose' ? stopMenuItem : undefined}>
                {#snippet main()}
                    {#if live.buildPack !== 'dockercompose'}
                        <Reicon name="refresh" class="size-3.5" />
                        Update Service
                    {:else}
                        <Reicon name="stop-circle" class="size-3.5" />
                        Stop
                    {/if}
                {/snippet}
            </SplitAction>
        {:else}
            <SplitAction {id} mainProps={{ onclick: () => deploy() }}>
                {#snippet main()}
                    <Reicon name="refresh" class="size-3.5" />
                    Redeploy
                {/snippet}
                {#snippet children(close)}
                    <button type="button" class={['listbox-option justify-start! gap-2.5!', live.isArchiveSource && 'listbox-option-disabled']} role="menuitem"
                        disabled={live.isArchiveSource} title={live.isArchiveSource ? 'Archive sites build only from a new upload.' : undefined}
                        onclick={() => { close(); runAction(status.startsWith('running') ? 'force-deploy-without-cache' : 'deploy', { force_rebuild: true }); }}>
                        <Reicon name="refresh" class="size-3.5 opacity-70" />
                        Redeploy (without cache)
                    </button>
                    {#if live.buildPack !== 'dockercompose'}
                        <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem" onclick={() => { close(); openRestart(); }}>
                            <Reicon name="restart" class="size-3.5 opacity-70" />
                            Restart
                        </button>
                    {/if}
                    <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem" onclick={() => { close(); stopOpen = true; }}>
                        <Reicon name="stop-circle" class="size-3.5 text-error" />
                        Stop
                    </button>
                {/snippet}
            </SplitAction>
        {/if}
    {/if}
{/snippet}

{#snippet databaseActions(id: string)}
    {#if live.serverStatus && layout.canDeploy}
        {#if !exited}
            <SplitAction {id} mainProps={{ disabled: busy, onclick: () => (restartOpen = true) }}>
                {#snippet main()}
                    {#if busy}
                        <LoadingOnButton />
                    {:else}
                        <Reicon name="restart" class="size-3.5" />
                    {/if}
                    <span>{busy ? 'Restarting…' : 'Restart'}</span>
                {/snippet}
                {#snippet children(close)}
                    <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem" onclick={() => { close(); stopOpen = true; }}>
                        <Reicon name="stop-circle" class="size-3.5 text-error" />
                        Stop
                    </button>
                {/snippet}
            </SplitAction>
        {:else}
            <SplitAction {id} mainProps={{ disabled: busy, onclick: () => startOrReopen('start') }}>
                {#snippet main()}
                    {#if busy}
                        <LoadingOnButton />
                    {:else}
                        <Reicon name="play-circle" class="size-3.5" />
                    {/if}
                    <span>{busy ? 'Starting…' : 'Start'}</span>
                {/snippet}
            </SplitAction>
        {/if}
    {/if}
{/snippet}

{#snippet serviceActions(id: string, desktop: boolean)}
    {#if live.isDeployable}
        {#if layout.canDeploy}
            {#if status.includes('running') || status.includes('degraded')}
                <SplitAction {id} mainProps={{ disabled: busy, onclick: () => (restartOpen = true) }}>
                    {#snippet main()}
                        {#if busy}
                            <LoadingOnButton />
                        {:else}
                            <Reicon name="restart" class="size-3.5" />
                        {/if}
                        <span>{busy ? 'Restarting…' : desktop ? 'Restart current version' : 'Restart'}</span>
                    {/snippet}
                    {#snippet children(close)}
                        {#if status.includes('running')}
                            <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem"
                                onclick={() => { close(); startOrReopen('pull-and-restart', 'Pulling new images and restarting service.'); }}>
                                <Reicon name="refresh" class="size-3.5 opacity-70" />
                                {desktop ? 'Pull latest and restart' : 'Restart (pull latest)'}
                            </button>
                        {/if}
                        {#if status.includes('degraded')}
                            <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem" onclick={() => { close(); runAction('force-deploy'); }}>
                                <Reicon name="refresh" class="size-3.5 opacity-70" />
                                Force Restart
                            </button>
                        {/if}
                        <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem" disabled={!layout.canStop}
                            onclick={() => { close(); stopOpen = true; }}>
                            <Reicon name="stop-circle" class="size-3.5 text-error" />
                            Stop
                        </button>
                    {/snippet}
                </SplitAction>
            {:else}
                <SplitAction {id} mainProps={{ disabled: busy, onclick: () => startOrReopen('start') }}>
                    {#snippet main()}
                        {#if busy}
                            <LoadingOnButton />
                        {:else}
                            <Reicon name="play-circle" class="size-3.5" />
                        {/if}
                        <span>{busy ? 'Deploying…' : 'Deploy'}</span>
                    {/snippet}
                    {#snippet children(close)}
                        <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem" onclick={() => { close(); runAction('force-deploy'); }}>
                            <Reicon name="refresh" class="size-3.5 opacity-70" />
                            Force Deploy
                        </button>
                        <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem" disabled={!layout.canStop}
                            onclick={() => { close(); runAction('stop', { docker_cleanup: true }); }}>
                            <Reicon name="trash" class="size-3.5 opacity-70" />
                            Force Cleanup Containers
                        </button>
                    {/snippet}
                </SplitAction>
            {/if}
        {/if}
    {:else if layout.canDeploy}
        <ServiceMissingEnvActions {id} {desktop} href={layout.urls.environmentVariables} />
    {/if}
{/snippet}

<div class={rootClass}>
    {#if type === 'application' && checker}
        <ConfigurationChecker {layout} {live} onrestart={openRestart} />
    {/if}

    <nav class="w-full max-w-none">
        <div use:teleport={'resource-star-slot-mobile'}>{@render star('mobile')}</div>
        {#if layout.configLink}
            <!-- The headings teleport components/project-config/hud-chip.blade.php into the top bar. -->
            <div use:teleport={'configuration-warning-hud-slot'}><div><HudChip configLink={layout.configLink} /></div></div>
            <div use:teleport={'configuration-warning-hud-slot-mobile'}><div><HudChip configLink={layout.configLink} /></div></div>
        {/if}

        <!-- The resource meta of the top breadcrumb (Livewire status component and star). -->
        <div use:teleport={'resource-breadcrumb-meta'} class="contents">
            <div class="hidden xl:flex">
                <div class="flex items-center gap-1">
                    <StatusSummary {status} title={statusTitle} {containerName} healthcheckUrl={layout.urls.healthcheck} stopProgress={live.stopProgress} />
                    {#if type !== 'service'}
                        {@render restartLimit()}
                    {/if}
                </div>
            </div>
            {@render star('desktop')}
        </div>

        {#if type !== 'application'}
            <ConfigurationChecker {layout} {live} onrestart={openRestart} />
            <ProcessDialog title={type === 'database' ? 'Database Startup Logs' : 'Service Startup Logs'} closeWithX bind:open={logsOpen} onclose={() => (activityUrl = null)}>
                {#snippet content()}
                    <div class="flex h-full min-h-0 min-w-0 max-w-full flex-col">
                        <ActivityLog url={activityUrl} fullHeight onfinished={() => checkStatus()} />
                    </div>
                {/snippet}
            </ProcessDialog>
        {/if}

        <div>
            {#if type === 'application' && live.buildPack === 'nixpacks' && !onGeneralPage}
                <Callout type="warning" title="Nixpacks is deprecated" class="mb-4">
                    {layout.texts.nixpacksDeprecated}
                    <AppLink class="underline" href={layout.urls.configuration}>Switch to Railpack in General settings.</AppLink>
                </Callout>
            {/if}

            <!-- Below xl: the title and the resource actions share one row. -->
            <div class="mb-3 flex w-full min-w-0 items-start gap-3 xl:hidden">
                <div class="min-w-0 flex-1">
                    <div class="flex min-w-0 flex-col items-start gap-2">
                        <h1 class="min-w-0 max-w-full truncate text-[24px]! leading-7! font-semibold! tracking-tight! text-black dark:text-fg">
                            {layout.name}
                        </h1>
                        <div class="relative flex w-full min-w-0 items-center gap-2">
                            <StatusSummary {status} title={statusTitle} {containerName} healthcheckUrl={layout.urls.healthcheck} stopProgress={live.stopProgress} />
                            {#if type === 'application'}
                                <LinksMenu kind="application" links={live.links} compact />
                            {:else if type === 'service'}
                                <LinksMenu kind="service" links={live.links} compact />
                            {/if}
                            {#if type !== 'application' && live.isDeploymentProgress}
                                {@render deployingIndicator(type === 'database' ? 'Working' : 'Deploying', '')}
                            {/if}
                        </div>
                        <div class="flex w-full flex-wrap gap-1">
                            {#if type !== 'service'}
                                {@render restartLimit()}
                            {/if}
                            {#if type === 'application' && live.imageScanGate}
                                <ImageScanGate gate={live.imageScanGate} />
                            {/if}
                        </div>
                    </div>
                </div>

                <div class="shrink-0">
                    {#if type === 'application'}
                        {@render applicationActions('application-mobile-actions')}
                    {:else if type === 'database'}
                        {@render databaseActions('database-mobile-actions')}
                    {:else}
                        {@render serviceActions('service-mobile-actions', false)}
                    {/if}
                </div>
            </div>

            {#if type === 'application' && live.imageScanGate}
                <!-- From xl the top bar shows the warning. Below xl the in-flow heading above repeats it. -->
                <div use:teleport={'configuration-warning-hud-slot'}>
                    <div class="hidden items-center xl:flex">
                        <ImageScanGate gate={live.imageScanGate} />
                    </div>
                </div>
            {/if}

            <!-- Desktop actions live in the fixed top bar so they cannot overlap page content. -->
            <div use:teleport={'resource-action-hud-slot'}>
                <div class="hidden w-full items-center xl:flex xl:w-auto">
                    <div class={['resource-heading-navbar application-heading-actions flex min-w-0 items-center gap-1 overflow-visible', type === 'application' ? 'w-full justify-start xl:w-auto xl:justify-end' : 'w-auto justify-end']}>
                        <div class={['resource-heading-actions flex shrink-0 items-center', type === 'application' ? 'gap-0.5' : 'gap-1']}>
                            {#if type === 'application'}
                                {#if !live.needsComposeFile}
                                    <div class="resource-heading-menus shrink-0">
                                        <LinksMenu kind="application" links={live.links} />
                                    </div>
                                {/if}
                                {@render applicationActions('application-desktop-actions')}
                            {:else if type === 'database'}
                                {#if live.isDeploymentProgress}
                                    {@render deployingIndicator('Working', 'mr-1')}
                                {/if}
                                {#if live.serverStatus}
                                    {@render databaseActions('database-desktop-actions')}
                                {:else}
                                    <StatusBadge status="Server unavailable" type="error" />
                                {/if}
                            {:else}
                                {#if live.isDeploymentProgress}
                                    {@render deployingIndicator('Deploying', 'mr-1')}
                                {/if}
                                {#if live.isDeployable}
                                    <div class="resource-heading-menus shrink-0">
                                        <LinksMenu kind="service" links={live.links} />
                                    </div>
                                {/if}
                                {@render serviceActions('service-desktop-actions', true)}
                            {/if}
                        </div>
                    </div>
                </div>
            </div>
        </div>

        <!-- Programmatic open only (the action menus and the configuration warning). -->
        <div class="hidden" aria-hidden="true">
            {#if type === 'application'}
                <ModalConfirmation authDisabled={!layout.canDeploy}
                    title={exited ? 'Confirm Container Removal?' : 'Confirm Application Stopping?'}
                    buttonTitle={exited ? 'Remove container' : 'Stop'} bind:open={stopOpen} checkboxes={dockerCleanup}
                    actions={[
                        exited ? 'The exited application container will be removed.' : 'This application will be stopped.',
                        exited ? 'Anonymous volumes may become eligible for Docker cleanup.' : 'All non-persistent data of this application will be deleted.',
                    ]}
                    confirmWithText={false} confirmWithPassword={false} step1ButtonText="Continue" step2ButtonText="Confirm" onsubmit={stop}>
                    {#snippet trigger()}<button type="button">Stop</button>{/snippet}
                </ModalConfirmation>
                <ModalConfirmation title="Confirm Application Restart?" buttonTitle="Restart" bind:open={restartOpen}
                    warningMessage={restartPlan.builds
                        ? `This restart builds a new image, because a build setting changed: ${restartReasons}.`
                        : 'This restart does not build. It recreates the container from the current image.'}
                    actions={restartPlan.builds
                        ? ['Build a new image. A restart cannot reuse the current image, because the build output can change.', 'Recreate the container with the new image and the current runtime settings.']
                        : ['Recreate the container from the current image.', 'Apply the current runtime environment variables, ports, mounts, and labels.', 'Build only if the image is no longer on the server.']}
                    confirmWithText={false} confirmWithPassword={false} step2ButtonText="Confirm"
                    onsubmit={async () => { await runAction('restart'); return true; }}>
                    {#snippet trigger()}<button type="button">Restart</button>{/snippet}
                </ModalConfirmation>
            {:else if type === 'database' && live.serverStatus}
                <ModalConfirmation title="Confirm Database Restart?" buttonTitle="Restart" bind:open={restartOpen}
                    actions={['This database will be unavailable during the restart.', 'If the database is currently in use, data could be lost.']}
                    confirmWithText={false} confirmWithPassword={false} step2ButtonText="Restart Database"
                    onsubmit={() => { startOrReopen('restart'); return true; }}>
                    {#snippet trigger()}<button type="button">Restart</button>{/snippet}
                </ModalConfirmation>
                <ModalConfirmation title="Confirm Database Stopping?" buttonTitle="Stop" bind:open={stopOpen} checkboxes={dockerCleanup}
                    actions={['This database will be stopped.', 'If the database is currently in use, data could be lost.', 'Non-persistent containers, networks, and unused images will be removed.']}
                    confirmWithText={false} confirmWithPassword={false} step1ButtonText="Continue" step2ButtonText="Confirm" onsubmit={stop}>
                    {#snippet trigger()}<button type="button">Stop</button>{/snippet}
                </ModalConfirmation>
            {:else if type === 'service' && live.isDeployable}
                <ModalConfirmation title="Confirm Service Restart?" buttonTitle="Restart" bind:open={restartOpen}
                    actions={['This service will be restarted.']} confirmWithText={false} confirmWithPassword={false} step2ButtonText="Confirm"
                    onsubmit={() => { startOrReopen('restart', 'Gracefully stopping service.<br/><br/>It could take a while depending on the service.'); return true; }}>
                    {#snippet trigger()}<button type="button">Restart</button>{/snippet}
                </ModalConfirmation>
                <ModalConfirmation title="Confirm Service Stopping?" buttonTitle="Stop" bind:open={stopOpen} checkboxes={dockerCleanup}
                    actions={[layout.texts.serviceStop, layout.texts.nonPersistent]}
                    confirmWithText={false} confirmWithPassword={false} step1ButtonText="Continue" step2ButtonText="Confirm" onsubmit={stop}>
                    {#snippet trigger()}<button type="button">Stop</button>{/snippet}
                </ModalConfirmation>
            {/if}
        </div>
    </nav>

    <section class={sectionClass}>
        {@render banner?.()}
        <div class={gridClass}>
            <!-- Rendered twice like the Blade sidebar: in the page (CSS hides it; it keeps the command palette items),
                 and teleported into the main sidebar. -->
            {#if !navOnly}
                <aside class="application-settings-navigation in-main-nav min-w-0" data-settings-search-items={JSON.stringify(layout.searchItems)}>
                    <ResourceMenu {layout} {live} />
                </aside>
            {/if}
            <div use:teleport={'main-nav-context-0'} class="nav-context-menu">
                <ResourceMenu {layout} {live} />
            </div>

            {@render children()}
        </div>
    </section>
</div>

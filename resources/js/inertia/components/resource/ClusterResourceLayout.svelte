<script lang="ts">
    // The frame of the cluster application, cluster database, and cluster stack pages:
    // livewire/project/{cluster-application,cluster-stack}/show.blade.php without the section, livewire:project.cluster-status
    // and the star of the top breadcrumb, the configuration checker, and the sidebars. The data comes from
    // App\Http\Controllers\Web\Resource\ClusterResourceLayout. `live` refreshes every 10 s, and with each poll of the
    // section (pages/Resource/Configuration.svelte passes it as `polledLive`).
    import { untrack, type Snippet } from 'svelte';
    import { requestJson, teleport } from '@/components/server/api';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import ExperimentalBadge from '@/components/ui/ExperimentalBadge.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SplitAction from '@/components/ui/SplitAction.svelte';
    import StatusSummary from '@/components/ui/StatusSummary.svelte';
    import { openPage } from '@/lib/shell.svelte';
    import { toast } from '@/lib/toast';
    import ClusterLinksMenu from './ClusterLinksMenu.svelte';
    import ClusterMenu from './ClusterMenu.svelte';
    import ClusterMoveDialog from './ClusterMoveDialog.svelte';
    import type { ClusterLayoutData, ClusterLive } from './clusterTypes';
    import ConfigurationChecker from './ConfigurationChecker.svelte';
    import DeployingIndicator from './DeployingIndicator.svelte';
    import type { SectionToast } from './section';
    import StarButton from './StarButton.svelte';

    let { layout, polledLive = null, children }: { layout: ClusterLayoutData; polledLive?: ClusterLive | null; children: Snippet } = $props();

    type ActionAnswer = { toasts?: SectionToast[]; live?: ClusterLive; redirect?: string };

    // The newest state wins: the layout prop, a poll, or the answer of an action.
    let live = $state.raw(untrack(() => layout.live));
    $effect(() => {
        live = layout.live;
    });
    $effect(() => {
        if (polledLive) {
            live = polledLive;
        }
    });

    let stopOpen = $state(false);
    let restartOpen = $state(false);
    let moveOpen = $state(false);
    let deploying = $state(false);

    const isStack = $derived(layout.type === 'cluster-stack');
    const callouts = $derived(live.callouts);
    const kindTitle = $derived(layout.kind.charAt(0).toUpperCase() + layout.kind.slice(1));
    const onStack = $derived(isStack || layout.inStack);
    const showMove = $derived(layout.move !== null);

    function actionUrl(action: string): string {
        return layout.urls.action.replace('__action__', action);
    }

    async function runAction(action: string): Promise<true> {
        const body = await requestJson<ActionAnswer>(actionUrl(action), { method: 'POST' });
        for (const item of body?.toasts ?? []) {
            toast(item.type, item.title, item.description ?? '');
        }
        if (body?.live) {
            live = body.live;
        }
        if (body?.redirect) {
            openPage(body.redirect);
        }
        return true;
    }

    async function deploy(): Promise<void> {
        deploying = true;
        await runAction('deploy');
        deploying = false;
    }

    async function toggleStar(): Promise<void> {
        const body = await requestJson<{ starred: boolean }>(layout.urls.star, { method: 'POST' });
        if (body) {
            live = { ...live, starred: body.starred };
        }
    }

    // wire:poll.10000ms of ClusterStatus and of the headings.
    $effect(() => {
        const url = layout.urls.status;
        let polling = false;
        const timer = setInterval(async () => {
            if (polling || document.visibilityState !== 'visible') {
                return;
            }
            polling = true;
            const before = live;
            const body = await requestJson<ClusterLive>(url);
            polling = false;
            // A newer state (an action, a page visit) came in while the poll ran.
            if (body && live === before) {
                live = body;
            }
        }, 10000);
        return () => clearInterval(timer);
    });
</script>

{#snippet menuItem(icon: string, label: string, onclick: () => void, iconClass = 'opacity-70')}
    <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem" {onclick}>
        <Reicon name={icon} class="size-3.5 {iconClass}" />
        {label}
    </button>
{/snippet}

{#snippet actionMenu(close: () => void)}
    {#if live.isRunning}
        {@render menuItem('restart', 'Restart', () => { close(); restartOpen = true; })}
        {@render menuItem('stop-circle', 'Stop', () => { close(); stopOpen = true; }, 'text-error')}
    {:else if live.containerPresent}
        {@render menuItem('stop-circle', 'Remove container', () => { close(); stopOpen = true; }, 'text-error')}
    {/if}
    {#if showMove}
        <div class="my-1 border-t border-neutral-200 first:hidden dark:border-white/[0.08]" role="separator"></div>
        {@render menuItem('transfer', 'Move to another server…', () => { close(); moveOpen = true; })}
    {/if}
{/snippet}

{#snippet actions(id: string, className = '')}
    <!-- components/cluster-applications/deployment-actions.blade.php -->
    <SplitAction {id} class={className} mainProps={{ disabled: deploying, onclick: deploy }}
        children={live.isRunning || live.containerPresent || showMove ? actionMenu : undefined}>
        {#snippet main()}
            <Reicon name={live.isRunning ? 'refresh' : 'play-circle'} class="size-3.5" />
            {!live.isRunning && layout.kind === 'database' ? 'Start' : 'Deploy'}
        {/snippet}
    </SplitAction>
{/snippet}

{#snippet deployingIndicator(className: string)}
    {#if live.deployingUrl}
        {@const url = live.deployingUrl}
        <DeployingIndicator class={className} onclick={() => openPage(url)} />
    {/if}
{/snippet}

<div>
    {#if live.checker}
        <ConfigurationChecker {layout} live={{ checker: live.checker }} onrestart={() => (restartOpen = true)} />
    {/if}

    <nav class="w-full max-w-none pb-4 md:pb-6 lg:pb-0">
        <!-- The resource meta of the top breadcrumb. Below xl, the page heading shows the status,
             and the Livewire cluster pages have no star. -->
        <div use:teleport={'resource-breadcrumb-meta'} class="contents">
            <div class="hidden xl:flex">
                <div class="flex items-center gap-1">
                    <StatusSummary status={live.barStatus} title={onStack ? 'Stack status' : 'Application status'} />
                </div>
            </div>
            {#if live.starred !== null}
                <StarButton starred={live.starred} slotKey="desktop" onclick={toggleStar} />
            {/if}
        </div>

        <div class="mb-3 flex min-w-0 flex-col items-start gap-2 xl:hidden">
            <div class="flex min-w-0 max-w-full items-center gap-2">
                <h1 class="min-w-0 truncate text-[24px]! leading-7! font-semibold! tracking-tight!">{layout.name}</h1>
                <ExperimentalBadge class="shrink-0" />
            </div>
            <div class="relative flex w-full min-w-0 items-center gap-2">
                <StatusSummary status={live.status} title={isStack ? 'Stack status' : 'Application status'} />
                <ClusterLinksMenu links={live.links} {isStack} compact />
                {@render deployingIndicator('')}
            </div>
        </div>
        <div class="w-full xl:hidden">
            {#if layout.canDeploy}
                {@render actions(`${layout.type}-mobile-actions`, 'mb-3 flex w-full')}
            {/if}
        </div>

        <!-- Programmatic open only (the action menus). -->
        <div class="hidden" aria-hidden="true">
            {#if layout.canDeploy}
                {#if live.isRunning || isStack}
                    <ModalConfirmation title={onStack ? 'Confirm Stack Stopping?' : `Confirm ${kindTitle} Stopping?`} buttonTitle="Stop" bind:open={stopOpen}
                        actions={onStack
                            ? ['Every service of this stack will be stopped.']
                            : [`This ${layout.kind} will be stopped.`, 'Its container is stopped on every server it runs on.']}
                        confirmWithText={false} confirmWithPassword={false} step2ButtonText="Confirm" onsubmit={() => runAction('stop')}>
                        {#snippet trigger()}<button type="button">Stop</button>{/snippet}
                    </ModalConfirmation>
                {:else}
                    <ModalConfirmation title="Confirm Container Removal?" buttonTitle="Remove container" bind:open={stopOpen}
                        actions={[
                            `The exited ${layout.kind} container will be removed.`,
                            `The container is removed on every server it runs on. Deploy the ${layout.kind} to create it again.`,
                        ]}
                        confirmWithText={false} confirmWithPassword={false} step2ButtonText="Confirm" onsubmit={() => runAction('remove-container')}>
                        {#snippet trigger()}<button type="button">Stop</button>{/snippet}
                    </ModalConfirmation>
                {/if}
                <ModalConfirmation title={onStack ? 'Confirm Stack Restart?' : `Confirm ${kindTitle} Restart?`} buttonTitle="Restart" bind:open={restartOpen}
                    actions={[onStack
                        ? 'Every service of this stack will be restarted without a new deploy.'
                        : `This ${layout.kind} will be restarted without rebuilding.`]}
                    confirmWithText={false} confirmWithPassword={false} step2ButtonText="Confirm" onsubmit={() => runAction('restart')}>
                    {#snippet trigger()}<button type="button">Restart</button>{/snippet}
                </ModalConfirmation>
            {/if}
            {#if layout.move}
                <ClusterMoveDialog bind:open={moveOpen} move={layout.move} name={layout.name} kind={layout.kind} {actionUrl} onmoved={openPage} />
            {/if}
        </div>

        <!-- Desktop actions live in the fixed top bar so they cannot overlap page content. -->
        <div use:teleport={'resource-action-hud-slot'}>
            <div class="hidden w-full items-center xl:flex xl:w-auto">
                <div class="resource-heading-navbar application-heading-actions flex w-full min-w-0 items-center justify-start gap-1 overflow-visible xl:w-auto xl:justify-end">
                    <div class="resource-heading-actions flex shrink-0 items-center gap-0.5">
                        {@render deployingIndicator('mr-1')}
                        <div class="resource-heading-menus shrink-0">
                            <ClusterLinksMenu links={live.links} {isStack} />
                        </div>
                        {#if layout.canDeploy}
                            {@render actions(`${layout.type}-desktop-actions`)}
                        {/if}
                    </div>
                </div>
            </div>
        </div>
    </nav>

    <section class="application-settings-workspace mt-4 w-full max-w-none lg:mt-0">
        <div class="grid min-w-0 gap-8 xl:grid-cols-[210px_minmax(0,1fr)] xl:gap-8">
            <!-- Rendered twice like the Blade sidebar: in the page (CSS hides it; it keeps the command palette items),
                 and teleported into the main sidebar. The menu of the stack has only the sidebar copy on the pages of
                 its services. -->
            {#if layout.stackMenu}
                <div use:teleport={'main-nav-context-0'} class="nav-context-menu">
                    <ClusterMenu menu={layout.stackMenu} />
                </div>
            {/if}
            <aside class="application-settings-navigation in-main-nav min-w-0"
                data-settings-search-items={layout.searchItems ? JSON.stringify(layout.searchItems) : undefined}>
                <ClusterMenu menu={layout.menu} />
            </aside>
            <div use:teleport={layout.stackMenu ? 'main-nav-context-1' : 'main-nav-context-0'} class="nav-context-menu">
                <ClusterMenu menu={layout.menu} />
            </div>

            <div class="application-settings-form flex min-w-0 flex-col gap-6">
                {#if callouts.deployError}
                    <Callout type="danger" title="The stack deployment failed">{callouts.deployError}</Callout>
                {:else if callouts.isDeploying}
                    <Callout type="info" title="Deploying">
                        {layout.hasGitSource
                            ? 'Each service with build: builds first. Then each service deploys after the services it depends on.'
                            : 'Each service deploys after the services it depends on.'}
                    </Callout>
                {/if}
                {#each callouts.socketServices ?? [] as socket (socket.service)}
                    <Callout type="warning" title="The service {socket.service} mounts the Docker socket">
                        This service mounts the Docker socket. It has full control of the server {socket.server ?? 'that it runs on'}, including every container on it.
                    </Callout>
                {/each}
                {#if callouts.socketServers}
                    {@const one = callouts.socketServers.length === 1}
                    <Callout type="warning" title="This service mounts the Docker socket">
                        This service mounts the Docker socket. It has full control of the {one ? 'server' : 'servers'} {callouts.socketServers.length === 0 ? 'that it runs on' : callouts.socketServers.join(', ')}, including every container on {one ? 'it' : 'them'}.
                    </Callout>
                {/if}
                {#if callouts.architecture}
                    <Callout type="warning" title="CPU architecture of the image is unknown">
                        Coolify could not read the CPU architectures of {callouts.architecture.image}: {callouts.architecture.error}
                        Coolify places the application on any server. If the image does not support the CPU architecture of the server, the container does not start.
                    </Callout>
                {/if}
                {#if callouts.preview}
                    {@const preview = callouts.preview}
                    <Callout type="info" title="Preview of pull request #{preview.number}">
                        This is the preview of
                        {#if preview.url}
                            <a href={preview.url} target="_blank" rel="noopener noreferrer" class="underline">pull request #{preview.number}</a>
                        {:else}
                            pull request #{preview.number}
                        {/if}
                        of <AppLink class="underline" href={preview.parentHref}>{preview.parentName}</AppLink>.
                        Each deploy of the pull request copies the source, build, health check, resource, and variable settings of {preview.parentName} again. Change them there. Domains that you set here stay.
                    </Callout>
                {/if}
                {@render children()}
            </div>
        </div>
    </section>
</div>

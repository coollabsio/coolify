<script lang="ts">
    // livewire/tags/show.blade.php (Livewire\Tags\Show): the tag list (grid or table, search, sort, and pages in the
    // browser), or one tag with its deploy webhook, resources, and active deployments. Web\Tags\TagController serves the
    // data and the actions.
    import { page as inertiaPage, router } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import { listenTeamEvent } from '@/components/server/api';
    import { livePoll } from '@/lib/livePoll';
    import AppLink from '@/components/ui/AppLink.svelte';
    import ClientPagination from '@/components/ui/ClientPagination.svelte';
    import ListSearch from '@/components/ui/ListSearch.svelte';
    import ListSearchEmpty from '@/components/ui/ListSearchEmpty.svelte';
    import ListSort from '@/components/ui/ListSort.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import SortHeader from '@/components/ui/table/SortHeader.svelte';
    import ResourceLogo, { type ResourceLogoData } from '@/components/resource/ResourceLogo.svelte';
    import CanvasViewToggle from '@/components/projects/CanvasViewToggle.svelte';
    import NewTagForm from '@/components/canvas/NewTagForm.svelte';
    import { submitConfirmation } from '@/lib/confirmation';
    import { onPropReload } from '@/lib/propReload';
    import { listPages, sortRows } from '@/lib/clientList.svelte';
    import { saveListView } from '@/lib/listView';
    import { requestJson, submitJson } from '@/lib/http';

    type TagItem = { id: number; name: string; href: string; applicationsCount: number; servicesCount: number; resourceCount: number };
    type TaggedResource = { uuid: string; name: string; href: string; context: string; description: string; logo: ResourceLogoData | null; icon: string };
    type Deployment = { id: number; application_name: string | null; server_name: string | null; status: string; deployment_url: string | null };
    type ConnectGroup = { context: string; resources: { uuid: string; name: string; tagged: boolean; can_update: boolean }[] };
    type ViewMode = 'table' | 'grid';

    let { tags, tag, viewMode: initialViewMode = 'grid', deployments: initialDeployments = [], urls }: {
        tags: TagItem[];
        tag: { name: string; webhook: string; applicationCount: number; resources: TaggedResource[]; canDelete: boolean } | null;
        viewMode?: ViewMode;
        deployments?: Deployment[];
        urls: {
            store?: string | null;
            saveView?: string;
            canvas?: string;
            connectCanvas?: string;
            deployments?: string;
            resources?: string;
            toggleResource?: string;
            destroy?: string;
            redeploy?: string;
        };
    } = $props();

    const plural = (count: number, word: string): string => (Number(count) === 1 ? word : `${word}s`);

    // ── Tag list ──
    // svelte-ignore state_referenced_locally (the remembered view when the page opened)
    let viewMode = $state<ViewMode>(initialViewMode);
    let search = $state('');
    let sortBy = $state('name-asc');
    const sortOptions = [
        { value: 'name-asc', label: 'Name A–Z' },
        { value: 'name-desc', label: 'Name Z–A' },
        { value: 'resources-desc', label: 'Most resources' },
    ];

    const sortValues: Record<string, (tag: TagItem) => string | number> = {
        name: (item) => item.name,
        resources: (item) => Number(item.resourceCount),
        applications: (item) => Number(item.applicationsCount),
        services: (item) => Number(item.servicesCount),
    };
    const filteredTags = $derived.by(() => {
        const query = search.trim().toLowerCase();
        const matches = tags.filter((item) => !query || item.name.toLowerCase().includes(query));
        return sortRows(matches, sortBy, sortValues);
    });
    const pages = listPages(() => filteredTags);

    function setViewMode(mode: ViewMode): void {
        viewMode = mode;
        pages.toFirst();
        if (urls.saveView) {
            saveListView(urls.saveView, mode);
        }
    }

    // ── One tag ──
    // svelte-ignore state_referenced_locally (replaced by the poll and by Inertia reloads below)
    let deployments = $state<Deployment[]>(initialDeployments);
    onPropReload('deployments', () => (deployments = initialDeployments));
    let deploymentSort = $state('');
    const sortedDeployments = $derived.by(() => {
        if (!deploymentSort) {
            return deployments;
        }
        const [column, direction] = deploymentSort.split('-');
        const field = ({ resource: 'application_name', server: 'server_name', status: 'status' } as const)[column as 'resource' | 'server' | 'status'];
        const order = direction === 'desc' ? -1 : 1;
        // strcasecmp(), then the id.
        const compare = (left: string, right: string): number => (left < right ? -1 : left > right ? 1 : 0);
        return [...deployments].sort((left, right) =>
            order * compare(String(left[field] ?? '').toLowerCase(), String(right[field] ?? '').toLowerCase()) || left.id - right.id);
    });
    const headline = (status: string): string => status.split(/[_\s-]+/).map((word) => word.charAt(0).toUpperCase() + word.slice(1)).join(' ');

    // wire:poll="getDeployments": on DeploymentQueueChanged of the team, or every 2 s without Reverb.
    $effect(() => {
        const deploymentsUrl = tag ? urls.deployments : undefined;
        if (!deploymentsUrl) {
            return;
        }
        const teamId = untrack(() => (inertiaPage.props.auth as { team?: { id: number } | null } | undefined)?.team?.id);
        return livePoll({
            refresh: async () => {
                const body = await requestJson<{ deployments: Deployment[] }>(deploymentsUrl, { quiet: true });
                deployments = body?.deployments ?? deployments;
            },
            interval: 2000,
            listen: (refresh) => [listenTeamEvent(teamId, 'DeploymentQueueChanged', refresh)],
        });
    });

    // "Connect to resources": the resources load when the dialog opens (Livewire openConnectResources()).
    let connectOpen = $state(false);
    let connectGroups = $state<ConnectGroup[] | null>(null);
    let toggling = $state(false);
    async function openConnect(): Promise<void> {
        connectOpen = true;
        if (!urls.resources) {
            return;
        }
        connectGroups = (await requestJson<{ groups: ConnectGroup[] }>(urls.resources))?.groups ?? [];
    }
    async function toggleResource(uuid: string): Promise<void> {
        if (!urls.toggleResource) {
            return;
        }
        toggling = true;
        const { body } = await submitJson<{ groups?: ConnectGroup[] }>(urls.toggleResource, { uuid });
        toggling = false;
        if (body?.groups) {
            connectGroups = body.groups;
        }
        // The counts, resource cards, and deployments of the page (the Livewire re-render).
        router.reload({ only: ['tag', 'deployments'] });
    }

    const resourceCount = $derived(tag?.resources.length ?? 0);
</script>

<div class="application-settings-form w-full">
    <header class={['mb-5 flex items-start justify-between gap-4', tag && 'lg:hidden']}>
        <div class="min-w-0">
            <h1 class="truncate text-[24px]! leading-7! font-semibold! tracking-tight!">Tags</h1>
            <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">
                {#if tags.length === 0}
                    Group applications and services for bulk deploys
                {:else if tag}
                    Manage webhook deploys and resources for this tag
                {:else}
                    {tags.length} {plural(tags.length, 'tag')} for bulk deploys and grouping
                {/if}
            </p>
        </div>
        {#if !tag}
            <div class="flex shrink-0 items-center gap-2">
                {#if urls.store}
                    <ModalInput title="New tag">
                        {#snippet content()}
                            <button type="button" class="button button-highlighted whitespace-nowrap">
                                <Reicon name="plus" class="size-3.5" />
                                New tag
                            </button>
                        {/snippet}
                        <NewTagForm url={urls.store} />
                    </ModalInput>
                {/if}
            </div>
        {/if}
    </header>

    {#if tags.length === 0}
        <Empty title="No tags yet"
            description="Create a tag, then connect it to resources to group related deployments."
            iconName="tags" />
    {:else if !tag}
        <div class="w-full">
            <div class="mb-3 flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                <ListSearch placeholder="Search tags" bind:search onchange={pages.toFirst} />

                <div class="flex flex-wrap items-center gap-2">
                    <div class={viewMode === 'grid' ? '' : 'min-[641px]:hidden'}>
                        <ListSort options={sortOptions} bind:sortBy onchange={pages.toFirst} />
                    </div>

                    <CanvasViewToggle {viewMode} canvasUrl={urls.canvas} onchange={setViewMode} />
                </div>
            </div>

            <div style:display={viewMode === 'grid' ? null : 'none'}>
                <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
                    {#each pages.shown as item (item.id)}
                        <article
                            class="group relative flex min-h-28 flex-col rounded-xl border border-neutral-200 bg-white p-3 shadow-sm transition-all hover:-translate-y-px hover:border-neutral-300 hover:shadow-md dark:border-white/[0.08] dark:bg-white/[0.05] dark:hover:border-white/[0.14]">
                            <AppLink href={item.href} class="absolute inset-0 rounded-xl" aria-label={`Open ${item.name}`}></AppLink>

                            <div class="flex items-start gap-3">
                                <div
                                    class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-fg-dim">
                                    <Reicon name="tags" />
                                </div>
                                <div class="min-w-0 flex-1">
                                    <h2 class="truncate text-[13px]! leading-4! font-semibold! text-black dark:text-fg">{item.name}</h2>
                                    <p class="mt-0.5 truncate text-[11px] text-neutral-500 dark:text-fg-faint">
                                        Team tag
                                    </p>
                                </div>
                            </div>

                            <div class="mt-auto flex items-center pt-4">
                                <span class="text-[11px] text-neutral-500 dark:text-fg-dim">{`${item.resourceCount} ${item.resourceCount === 1 ? 'resource' : 'resources'}`}</span>
                            </div>
                        </article>
                    {/each}
                </div>
                <ClientPagination total={filteredTags.length} show={filteredTags.length > 0}
                    class="mt-3 rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]"
                    summary={pages.summary} bind:page={pages.page} totalPages={pages.totalPages} onpagesize={pages.resize}
                    storageKey="coolify.page-size.tags" options={[12, 24, 48, 96]} />
            </div>

            <div style:display={viewMode === 'table' ? null : 'none'}
                class="overflow-hidden rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
                <div
                    class="tags-table-grid border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
                    <SortHeader label="Tag" asc="name-asc" desc="name-desc" bind:sortBy then={pages.toFirst} />
                    <SortHeader label="Resources" asc="resources-asc" desc="resources-desc" first="desc" bind:sortBy then={pages.toFirst} />
                    <SortHeader label="Applications" asc="applications-asc" desc="applications-desc" first="desc" bind:sortBy then={pages.toFirst} />
                    <SortHeader label="Services" asc="services-asc" desc="services-desc" first="desc" bind:sortBy then={pages.toFirst}
                        class="tag-services" />
                </div>

                {#each pages.shown as item (item.id)}
                    <AppLink href={item.href}
                        class="tags-table-grid group min-h-14 items-center border-b border-neutral-200 px-4 py-2.5 transition-colors last:border-b-0 hover:bg-neutral-50 hover:no-underline dark:border-white/[0.07] dark:hover:bg-white/[0.025]"
                        aria-label={`Open ${item.name}`}>
                        <div class="flex min-w-0 items-center gap-3">
                            <div
                                class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.035] dark:text-fg-dim">
                                <Reicon name="tags" />
                            </div>
                            <span class="truncate text-[13px] font-semibold text-black dark:text-fg">{item.name}</span>
                        </div>

                        <div class="text-[12px] text-neutral-600 dark:text-fg-dim">{item.resourceCount}</div>
                        <div class="text-[12px] text-neutral-600 dark:text-fg-dim">{item.applicationsCount}</div>
                        <div class="tag-services text-[12px] text-neutral-600 dark:text-fg-dim">{item.servicesCount}</div>
                    </AppLink>
                {/each}
                <ClientPagination total={filteredTags.length} show={filteredTags.length > 0}
                    summary={pages.summary} bind:page={pages.page} totalPages={pages.totalPages} onpagesize={pages.resize}
                    storageKey="coolify.page-size.tags" options={[12, 24, 48, 96]} />
            </div>

            {#if filteredTags.length === 0}
                <ListSearchEmpty title="No matching tags" />
            {/if}
        </div>
    {:else}
        <div class="flex flex-col gap-6">
            <div class="grid grid-cols-1 gap-3 sm:grid-cols-3">
                <div class="rounded-xl border border-neutral-200 bg-white p-3 dark:border-white/[0.08] dark:bg-white/[0.05]">
                    <p class="text-[11px] font-medium text-neutral-500 dark:text-fg-faint">Resources</p>
                    <p class="mt-1 text-[20px] font-semibold tracking-tight text-black dark:text-fg">
                        {resourceCount}
                    </p>
                    <p class="mt-0.5 text-[11px] text-neutral-500 dark:text-fg-dim">
                        Applications & services
                    </p>
                </div>
                <div class="rounded-xl border border-neutral-200 bg-white p-3 dark:border-white/[0.08] dark:bg-white/[0.05]">
                    <p class="text-[11px] font-medium text-neutral-500 dark:text-fg-faint">Applications</p>
                    <p class="mt-1 text-[20px] font-semibold tracking-tight text-black dark:text-fg">
                        {tag.applicationCount}
                    </p>
                    <p class="mt-0.5 text-[11px] text-neutral-500 dark:text-fg-dim">
                        Using this tag
                    </p>
                </div>
                <div class="rounded-xl border border-neutral-200 bg-white p-3 dark:border-white/[0.08] dark:bg-white/[0.05]">
                    <p class="text-[11px] font-medium text-neutral-500 dark:text-fg-faint">Active deployments</p>
                    <p class="mt-1 text-[20px] font-semibold tracking-tight text-black dark:text-fg">
                        {deployments.length}
                    </p>
                    <p class="mt-0.5 text-[11px] text-neutral-500 dark:text-fg-dim">
                        Queued or running
                    </p>
                </div>
            </div>

            <SettingsSection title={tag.name} description="Use this webhook to deploy every resource with this tag.">
                {#snippet actions()}
                    <!-- Two ways to connect: a list in a modal, or the canvas (wide screens only). -->
                    <ModalInput title="Connect to resources" subtitle="Add this tag to resources, or remove it."
                        bind:open={connectOpen} contentClicks={false} onclose={() => (connectGroups = null)}>
                        {#snippet content()}
                            <button type="button" class="button whitespace-nowrap" onclick={openConnect}>
                                <Reicon name="link" class="size-3.5" />
                                Connect to resources
                            </button>
                        {/snippet}
                        {#each connectGroups ?? [] as group (group.context)}
                            <div class="mb-4 last:mb-0">
                                <p class="mb-1.5 truncate text-[11px] font-medium text-neutral-500 dark:text-fg-faint">{group.context}</p>
                                <div class="flex flex-col gap-1">
                                    {#each group.resources as resource (resource.uuid)}
                                        <label class={[
                                            'flex items-center gap-2.5 rounded-md border border-neutral-200 px-3 py-2 text-[13px] dark:border-white/[0.08]',
                                            resource.can_update && 'cursor-pointer',
                                            !resource.can_update && 'opacity-60',
                                        ]}>
                                            <input type="checkbox" checked={resource.tagged} disabled={!resource.can_update || toggling}
                                                onclick={(event) => { event.preventDefault(); toggleResource(resource.uuid); }}
                                                class="size-4 shrink-0 rounded-sm border-neutral-300 text-accent focus:ring-accent dark:border-white/20 dark:bg-transparent" />
                                            <span class="min-w-0 truncate">{resource.name}</span>
                                        </label>
                                    {/each}
                                </div>
                            </div>
                        {:else}
                            {#if connectGroups !== null}
                                <div>
                                    <Empty title="No resources yet" description="Create a resource in a project first." iconName="tags" size="sm" />
                                </div>
                            {/if}
                        {/each}
                    </ModalInput>
                    {#if urls.connectCanvas}
                        <a href={urls.connectCanvas}
                            class="button hidden whitespace-nowrap md:inline-flex"
                            title="Add this tag to resources on the canvas, and see which resources have it">
                            <Reicon name="deploy-canvas" class="size-3.5" />
                            Connect in canvas
                        </a>
                    {/if}
                    {#if tag.canDelete && urls.destroy}
                        {@const destroyUrl = urls.destroy}
                        <ModalConfirmation title="Delete this tag?" isErrorButton buttonTitle="Delete"
                            actions={['The tag will be removed from every resource.', 'The deploy webhook of this tag will stop working.']}
                            confirmationText={tag.name}
                            confirmationLabel="Please confirm the execution of the actions by entering the Tag Name below"
                            shortConfirmationLabel="Tag Name" confirmWithPassword={false}
                            step2ButtonText="Delete tag"
                            onsubmit={(payload) => submitConfirmation(destroyUrl, payload, { method: 'DELETE' })} />
                    {/if}
                    {#if urls.redeploy}
                        {@const redeployUrl = urls.redeploy}
                        <ModalConfirmation title="Redeploy all resources with this tag?"
                            buttonTitle="Redeploy all"
                            actions={['All resources with this tag will be redeployed.', 'During redeploy resources will be temporarily unavailable.']}
                            confirmationText={tag.name}
                            confirmationLabel="Please confirm the execution of the actions by entering the Tag Name below"
                            shortConfirmationLabel="Tag Name" confirmWithPassword={false}
                            step2ButtonText="Redeploy All"
                            onsubmit={(payload) => submitConfirmation(redeployUrl, payload)} />
                    {/if}
                {/snippet}

                <Input readonly label="Deploy webhook URL" id="webhook" value={tag.webhook} />
            </SettingsSection>

            <SettingsSection title="Resources" description="{resourceCount} {plural(resourceCount, 'resource')} use this tag.">
                {#if resourceCount === 0}
                    <Empty title="No resources use this tag"
                        description="Connect this tag to resources to see them here."
                        iconName="tags" size="sm" />
                {:else}
                    <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
                        {#each tag.resources as resource (resource.uuid)}
                            <AppLink href={resource.href}
                                class="group flex min-h-24 flex-col rounded-lg border border-neutral-200 bg-neutral-50/70 p-3 transition-colors hover:border-neutral-300 hover:no-underline dark:border-white/[0.08] dark:bg-white/[0.05] dark:hover:border-white/[0.14]">
                                <div class="flex items-start gap-2.5">
                                    <div
                                        class="flex size-7 shrink-0 items-center justify-center overflow-hidden rounded-md border border-neutral-200 bg-white text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.035] dark:text-fg-dim">
                                        <ResourceLogo logo={resource.logo} icon={resource.icon} iconClass="size-3.5" />
                                    </div>
                                    <div class="min-w-0">
                                        <h3 class="truncate text-[12px]! leading-4! font-semibold! text-black dark:text-fg">
                                            {resource.name}
                                        </h3>
                                        <p class="mt-0.5 truncate text-[11px] text-neutral-500 dark:text-fg-faint">
                                            {resource.context}
                                        </p>
                                    </div>
                                </div>
                                <p class="mt-auto truncate pt-3 text-[11px] text-neutral-500 dark:text-fg-dim">
                                    {resource.description}
                                </p>
                            </AppLink>
                        {/each}
                    </div>
                {/if}
            </SettingsSection>

            <SettingsSection title="Active deployments"
                description="Queued and running deployments for applications using this tag." flush>
                {#snippet actions()}
                    {#if deployments.length > 0}
                        <Loading />
                    {/if}
                {/snippet}

                <div class="overflow-x-auto transition-opacity">
                    {#if deployments.length === 0}
                        <div class="p-3">
                            <Empty title="No active deployments"
                                description="Deployments will appear here while they are queued or running."
                                iconName="play-circle" size="sm" />
                        </div>
                    {:else}
                        <div
                            class="grid min-w-[620px] grid-cols-[minmax(0,1fr)_minmax(10rem,.55fr)_7rem] border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
                            <SortHeader label="Resource" asc="resource-asc" desc="resource-desc" bind:sortBy={deploymentSort} />
                            <SortHeader label="Server" asc="server-asc" desc="server-desc" bind:sortBy={deploymentSort} />
                            <SortHeader label="Status" asc="status-asc" desc="status-desc" bind:sortBy={deploymentSort} />
                        </div>

                        {#each sortedDeployments as deployment (deployment.id)}
                            <AppLink href={deployment.deployment_url ?? ''}
                                class="grid min-h-13 min-w-[620px] grid-cols-[minmax(0,1fr)_minmax(10rem,.55fr)_7rem] items-center border-b border-neutral-200 px-4 py-2.5 text-[12px] transition-colors last:border-b-0 hover:bg-neutral-50 hover:no-underline dark:border-white/[0.07] dark:hover:bg-white/[0.025]">
                                <div class="truncate font-medium text-black dark:text-fg">
                                    {deployment.application_name}
                                </div>
                                <div class="truncate text-neutral-500 dark:text-fg-dim">{deployment.server_name}</div>
                                <div>
                                    <StatusBadge status={headline(deployment.status)}
                                        type={deployment.status === 'in_progress' ? 'warning' : 'neutral'} />
                                </div>
                            </AppLink>
                        {/each}
                    {/if}
                </div>
            </SettingsSection>
        </div>
    {/if}
</div>

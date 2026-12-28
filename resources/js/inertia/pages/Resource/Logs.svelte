<script lang="ts">
    // livewire/project/shared/logs.blade.php (Livewire Project\Shared\Logs): the resource layout, the deployment and
    // service selection, and the runtime log viewer of the selected stream (livewire:project.shared.get-logs, filling
    // the page). The containers come from ResourceLogsController::targets() after the first render, like
    // loadAllContainers() of the x-init.
    import { onMount } from 'svelte';
    import ResourceLayout from '@/components/resource/ResourceLayout.svelte';
    import type { SectionResource } from '@/components/resource/section';
    import type { ResourceLayoutData } from '@/components/resource/types';
    import { listenTeamEvent } from '@/components/server/api';
    import { requestJson } from '@/lib/http';
    import LogViewer from '@/components/server-proxy/LogViewer.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Listbox, { type ListboxOption } from '@/components/ui/Listbox.svelte';
    import SkeletonLogs from '@/components/ui/skeleton/Logs.svelte';

    type Source = { server: string; container: string; label: string };
    type Targets = {
        hasServers: boolean;
        hasFunctionalServers: boolean;
        totalContainers: number;
        serverNotices: { type: 'unavailable' | 'error'; server: string; message: string | null }[];
        firstError: string | null;
        targets: {
            deployments: ListboxOption[];
            services: ListboxOption[];
            deployment: string;
            service: string;
            sources: Source[];
            streamKey: string;
        };
        server: { uuid: string; timezone: string } | null;
        hasArchives: boolean;
        archiveOptions: ListboxOption[];
        archive: { value: string; container: string; serverName: string; timezone: string } | null;
        archiveOffServers: { name: string; url: string }[];
    };

    let { resource, layout, canReadLogs, canExportRawLogs, timestamps, maxLines, selection, urls }: {
        resource: SectionResource;
        layout: ResourceLayoutData;
        canReadLogs: boolean;
        canExportRawLogs: boolean;
        timestamps: boolean;
        maxLines: number;
        selection: { deployment: string; service: string; archive: string };
        urls: Record<'targets' | 'logs' | 'copy' | 'download' | 'timestamps', string>;
    } = $props();

    let loaded = $state<Targets | null>(null);
    // The #[Url] properties pull_request_id and service.
    // svelte-ignore state_referenced_locally
    let deployment = $state(selection.deployment);
    // svelte-ignore state_referenced_locally
    let service = $state(selection.service);
    // svelte-ignore state_referenced_locally
    let archive = $state(selection.archive);

    const logsUnavailable = $derived(loaded !== null && !loaded.hasArchives && (!loaded.hasServers || !loaded.hasFunctionalServers || loaded.totalContainers === 0));
    const sources = $derived(loaded?.targets.sources ?? []);
    const primary = $derived(sources[0] ?? null);
    const selectedArchive = $derived(loaded?.archive ?? null);
    const showArchivePicker = $derived(loaded !== null && (loaded.archiveOptions.length > 1 || (loaded.archiveOptions.length > 0 && sources.length > 0)));
    const showDeploymentPicker = $derived(loaded !== null && !selectedArchive && sources.length > 0 && loaded.targets.deployments.length > 1);
    const showServicePicker = $derived(loaded !== null && !selectedArchive && sources.length > 0 && loaded.targets.services.length > 1);

    onMount(() => {
        void loadAllContainers();
    });

    // getListeners(): ServiceChecked loads the containers again.
    $effect(() => listenTeamEvent(resource.teamId ?? undefined, 'ServiceChecked', () => void loadAllContainers()));

    /** Logs::loadAllContainers() and syncLogSelection(). */
    async function loadAllContainers(): Promise<void> {
        const body = await requestJson<Targets>(urls.targets, { method: 'POST', data: { deployment, service, archive } });
        if (body) {
            loaded = body;
            deployment = body.targets.deployment;
            service = body.targets.service;
            archive = body.archive?.value ?? '';
            syncUrl();
        }
    }

    function syncUrl(): void {
        const url = new URL(window.location.href);
        if (deployment === '0') {
            url.searchParams.delete('pull_request_id');
        } else {
            url.searchParams.set('pull_request_id', deployment);
        }
        if (service === '') {
            url.searchParams.delete('service');
        } else {
            url.searchParams.set('service', service);
        }
        if (archive === '') {
            url.searchParams.delete('archive');
        } else {
            url.searchParams.set('archive', archive);
        }
        if (url.href !== window.location.href) {
            window.history.replaceState(window.history.state, '', url.href);
        }
    }

    function select(field: 'deployment' | 'service' | 'archive', value: unknown): Promise<void> {
        if (field === 'deployment') {
            deployment = String(value ?? '0');
        } else if (field === 'service') {
            service = String(value ?? '');
        } else {
            archive = String(value ?? '');
        }
        return loadAllContainers();
    }
</script>

<ResourceLayout {layout} rootClass="runtime-logs-page">
    <div class="runtime-logs-column min-w-0">
        <div class="w-full">
                {#each loaded?.archiveOffServers ?? [] as offServer (offServer.url)}
                    <Callout type="info" title="Logs of removed containers are not saved" class="mb-4">
                        {offServer.name} deletes the logs of a container when the container is removed.
                        Turn on <a class="underline" href={offServer.url}>Keep logs of removed containers</a>
                        to read them here later.
                    </Callout>
                {/each}
                {#if loaded === null}
                    <SkeletonLogs />
                {:else if logsUnavailable}
                    {#if !loaded.hasServers}
                        <Empty size="lg" title="Runtime logs unavailable" description="Connect and validate a server before viewing resource logs." iconName="file-content" />
                    {:else if !loaded.hasFunctionalServers}
                        <Empty size="lg" title="Runtime logs unavailable" description="No functional servers are available, so container logs cannot be loaded."
                            iconName="file-content" />
                    {:else if loaded.firstError !== null}
                        <Empty size="lg" title="Runtime logs unavailable" description="Could not load containers: {loaded.firstError}" iconName="file-content" />
                    {:else}
                        <Empty size="lg" title="Runtime logs unavailable" description="No containers are running, so there are no runtime logs to show."
                            iconName="file-content" />
                    {/if}
                {:else}
                    <div class="runtime-logs-workspace">
                        {#each loaded.serverNotices as notice (notice.server)}
                            {#if notice.type === 'unavailable'}
                                <Callout type="warning" title="Server unavailable">
                                    {notice.server} is not functional, so its container logs cannot be loaded.
                                </Callout>
                            {:else}
                                <Callout type="warning" title="Could not load containers">
                                    {notice.server}: {notice.message}
                                </Callout>
                            {/if}
                        {/each}

                        {#if showArchivePicker || showDeploymentPicker || showServicePicker}
                            <div class="flex shrink-0 flex-col gap-3 sm:flex-row sm:flex-wrap sm:items-end">
                                {#if showArchivePicker}
                                    <div class="w-full sm:w-60">
                                        <Listbox id="archive" label="Container" searchable portal searchPlaceholder="Search containers"
                                            options={loaded.archiveOptions} value={archive} onchange={(value) => select('archive', value)} />
                                    </div>
                                {/if}
                                {#if showDeploymentPicker}
                                    <div class="w-full sm:w-60">
                                        <Listbox id="pullRequestId" label="Deployment" searchable portal searchPlaceholder="Search deployments"
                                            options={loaded.targets.deployments} value={deployment} onchange={(value) => select('deployment', value)} />
                                    </div>
                                {/if}
                                {#if showServicePicker}
                                    <div class="w-full sm:w-60">
                                        <Listbox id="service" label="Service" searchable portal searchPlaceholder="Search services"
                                            options={loaded.targets.services} value={service} onchange={(value) => select('service', value)} />
                                    </div>
                                {/if}
                            </div>
                        {/if}

                        {#if selectedArchive}
                            <Callout type="info" title="Removed container">
                                {selectedArchive.container} no longer exists. These logs come from the Sentinel log archive on {selectedArchive.serverName}.
                            </Callout>
                            {#key selectedArchive.value}
                                {#if !canReadLogs}
                                    <div class="flex min-h-0 min-w-0 flex-1 flex-col">
                                        <Callout type="info" title="Hidden (only admins can view)">Container logs can contain secrets.</Callout>
                                    </div>
                                {:else}
                                    <LogViewer fill streamable={false} container={selectedArchive.container} timezone={selectedArchive.timezone} {maxLines} {urls} {timestamps}
                                        {canExportRawLogs} params={{ archive: selectedArchive.value }} />
                                {/if}
                            {/key}
                        {:else if loaded.server && primary}
                            {#key loaded.targets.streamKey}
                                {#if !canReadLogs}
                                    <div class="flex min-h-0 min-w-0 flex-1 flex-col">
                                        <Callout type="info" title="Hidden (only admins can view)">Container logs can contain secrets.</Callout>
                                    </div>
                                {:else}
                                    <LogViewer fill container={primary.container} timezone={loaded.server.timezone} {maxLines} {urls} {timestamps} {canExportRawLogs}
                                        params={{ server: primary.server, container: primary.container, sources: sources.length > 1 ? sources : [] }} />
                                {/if}
                            {/key}
                        {:else}
                            <Empty size="lg" title="Runtime logs unavailable" description="No containers are running, so there are no runtime logs to show."
                                iconName="file-content" />
                        {/if}
                    </div>
                {/if}
        </div>
    </div>
</ResourceLayout>

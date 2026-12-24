<script lang="ts">
    // livewire/project/shared/resource-operations.blade.php (Sections\ResourceOperationsSection): clone a resource,
    // migrate it to another server (dev only), or move it to another environment.
    import { router } from '@inertiajs/svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Listbox, { type ListboxOption, type ListboxValue } from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import { sectionRequest, type SectionResource } from '../section';

    type Destination = { id: number; uuid: string; name: string };
    type Server = { id: number; name: string; ip: string; isFunctional: boolean; destinations: Destination[] };
    type Project = { id: number; name: string; environments: { id: number; name: string }[] };

    let { sectionProps }: {
        resource: SectionResource;
        sectionProps: {
            canUpdate: boolean;
            /** ResourceOperations $isTeamAdmin: the "Export as coolify.json" endpoint, or null. */
            exportUrl: string | null;
            isDev?: boolean;
            current?: { projectId: number; environmentId: number; serverId: number; destinationUuid: string };
            servers?: Server[];
            buildServers?: { id: number; name: string }[];
            projects?: Project[];
            /** The secret manager sources whose token is limited to the environments `allowed`. */
            restrictedSources?: { name: string; allowed: number[] }[];
            urls?: { clone: string; migrate: string; move: string };
        };
    } = $props();

    const servers = $derived(sectionProps.servers ?? []);
    const projects = $derived(sectionProps.projects ?? []);
    const current = $derived(sectionProps.current ?? { projectId: 0, environmentId: 0, serverId: 0, destinationUuid: '' });

    // x-init: the clone targets start at the current values.
    // svelte-ignore state_referenced_locally
    let cloneServer = $state<ListboxValue>(sectionProps.current?.serverId ?? null);
    // svelte-ignore state_referenced_locally
    let cloneDestination = $state<ListboxValue>(sectionProps.current?.destinationUuid ?? null);
    // svelte-ignore state_referenced_locally
    let cloneProject = $state<ListboxValue>(sectionProps.current?.projectId ?? null);
    // svelte-ignore state_referenced_locally
    let cloneEnvironment = $state<ListboxValue>(sectionProps.current?.environmentId ?? null);
    let migrateServer = $state<ListboxValue>(null);
    let migrateDestination = $state<ListboxValue>(null);
    let moveProject = $state<ListboxValue>(null);
    let moveEnvironment = $state<ListboxValue>(null);
    let cloneVolumeData = $state(false);
    let migrateVolumeData = $state(true);
    let busy = $state<string | null>(null);

    const isSet = (value: ListboxValue): boolean => value !== null && value !== '';
    const serverOf = (id: ListboxValue): Server | undefined => servers.find((server) => server.id == id);
    const projectOf = (id: ListboxValue): Project | undefined => projects.find((project) => project.id == id);

    const cloneServerOptions = $derived<ListboxOption[]>([
        ...servers.map((server) => ({
            value: server.id,
            label: `${server.name} (${server.ip})${server.id == current.serverId ? ' (current)' : ''}`,
        })),
        ...(sectionProps.buildServers ?? []).map((server) => ({ value: `build-${server.id}`, label: `${server.name} (build server)`, disabled: true })),
    ]);
    const cloneDestinationOptions = $derived<ListboxOption[]>(
        (isSet(cloneServer) ? serverOf(cloneServer)?.destinations ?? [] : []).map((destination) => ({
            value: destination.uuid,
            label: destination.name + (destination.uuid == current.destinationUuid ? ' (current)' : ''),
        })),
    );
    const cloneEnvironments = $derived(isSet(cloneProject) ? projectOf(cloneProject)?.environments ?? [] : []);
    const cloneProjectOptions = $derived<ListboxOption[]>(projects.map((project) => ({
        value: project.id,
        label: project.name + (project.id == current.projectId ? ' (current)' : ''),
    })));
    const cloneEnvironmentOptions = $derived<ListboxOption[]>(cloneEnvironments.map((environment) => ({
        value: environment.id,
        label: environment.name + (environment.id == current.environmentId ? ' (current)' : ''),
    })));
    const migrateServerOptions = $derived<ListboxOption[]>(servers
        .filter((server) => server.isFunctional && server.id != current.serverId)
        .map((server) => ({ value: server.id, label: `${server.name} (${server.ip})` })));
    const migrateDestinationOptions = $derived<ListboxOption[]>(
        (isSet(migrateServer) ? serverOf(migrateServer)?.destinations ?? [] : [])
            .filter((destination) => destination.uuid !== current.destinationUuid)
            .map((destination) => ({ value: destination.uuid, label: destination.name })),
    );
    const moveEnvironments = $derived.by(() => {
        const project = moveProject ? projectOf(moveProject) : undefined;
        if (!project) {
            return [];
        }

        return project.environments.filter((environment) => project.id != current.projectId || environment.id != current.environmentId);
    });
    const moveEnvironmentOptions = $derived<ListboxOption[]>(moveEnvironments.map((environment) => ({ value: environment.id, label: environment.name })));
    const unavailableSources = (environmentId: ListboxValue): string[] => (isSet(environmentId)
        ? (sectionProps.restrictedSources ?? []).filter((source) => !source.allowed.includes(Number(environmentId))).map((source) => source.name)
        : []);
    const omittedSources = $derived(unavailableSources(cloneEnvironment));
    const blockingSources = $derived(unavailableSources(moveEnvironment));
    const cloneReady = $derived(!!cloneDestination && !!cloneEnvironment);

    async function post(key: string, url: string | undefined, data: Record<string, unknown>): Promise<void> {
        if (!url) {
            return;
        }
        busy = key;
        const result = await sectionRequest<{ redirect?: string | null }>(url, data, { reload: [] });
        busy = null;
        if (result.ok && result.body?.redirect) {
            router.visit(result.body.redirect);
        }
    }

    const cloneTo = () => post('clone', sectionProps.urls?.clone, {
        destinationUuid: cloneDestination,
        environmentId: cloneEnvironment,
        cloneVolumeData,
    });
    const migrateTo = () => post('migrate', sectionProps.urls?.migrate, { destinationUuid: migrateDestination, migrateVolumeData });
    const moveTo = () => post('move', sectionProps.urls?.move, { environmentId: moveEnvironment });

    /** ResourceOperations::downloadExport(): saves the file as coolify.json. */
    async function downloadExport(): Promise<void> {
        if (!sectionProps.exportUrl) {
            return;
        }
        busy = 'export';
        const result = await sectionRequest<{ file?: string }>(sectionProps.exportUrl, {}, { reload: [] });
        busy = null;
        if (!result.ok || typeof result.body?.file !== 'string') {
            return;
        }
        const url = URL.createObjectURL(new Blob([result.body.file], { type: 'application/json' }));
        const link = document.createElement('a');
        link.href = url;
        link.download = 'coolify.json';
        document.body.appendChild(link);
        link.click();
        link.remove();
        URL.revokeObjectURL(url);
    }
</script>

<div class="flex flex-col gap-6">
    {#if sectionProps.canUpdate}
        <SettingsSection id="clone-resource-section" title="Clone resource"
            helper="Create a copy of this resource. Choose where it runs and where it belongs. The current values are selected by default.">
            <Callout type="info" title="What is copied">
                Cloning copies settings, environment variables, and resource configuration. Stored files,
                database records, and other persistent data are copied only when you select Clone volume data.
            </Callout>

            <div class="mt-4 grid gap-4 md:grid-cols-2">
                <Listbox id="clone-resource-server" label="Server" options={cloneServerOptions} placeholder="Choose a server…"
                    bind:value={cloneServer} onchange={() => { cloneDestination = null; }} />

                <Listbox id="clone-resource-destination" label="Network destination" options={cloneDestinationOptions}
                    disabled={!isSet(cloneServer)} placeholder="Choose a destination…"
                    emptyText="No network destinations are available on this server." bind:value={cloneDestination} />

                <Listbox id="clone-resource-project" label="Project" options={cloneProjectOptions} placeholder="Choose a project…"
                    bind:value={cloneProject} onchange={() => { cloneEnvironment = null; }} />

                <Listbox id="clone-resource-environment" label="Environment" options={cloneEnvironmentOptions}
                    disabled={!cloneProject || cloneEnvironments.length === 0} placeholder="Choose an environment…"
                    bind:value={cloneEnvironment} />
            </div>

            {#if omittedSources.length > 0}
                <div class="mt-4" role="status">
                    <Callout type="warning" title="The clone will omit these secret manager sources">
                        <p class="font-mono">{omittedSources.join(', ')}</p>
                        The clone keeps the variable references. Link replacement sources before deployment.
                    </Callout>
                </div>
            {/if}

            <div class="mt-4 flex">
                <Checkbox id="cloneVolumeData" label="Clone volume data" bind:checked={cloneVolumeData}
                    helper="Copies the data of the persistent volumes to the clone. A running source resource is stopped while the data is copied and started again afterwards." />
            </div>

            <div class="mt-4 flex flex-col gap-3 border-t border-neutral-200 pt-4 sm:flex-row sm:items-center sm:justify-between dark:border-white/[0.07]">
                {#if cloneVolumeData}
                    <p class="text-[13px] text-neutral-500 dark:text-fg-dim">
                        A running resource is stopped while its volume data is copied.
                    </p>
                    {#snippet cloneTrigger()}
                        <Button disabled={!cloneReady} loading={busy === 'clone'}>Clone resource</Button>
                    {/snippet}
                    <ModalConfirmation title="Clone this resource with its volume data?" confirmWithText={false} confirmWithPassword={false}
                        step2ButtonText="Clone resource" trigger={cloneTrigger}
                        warningMessage="A running resource is unavailable while its volume data is copied."
                        actions={[
                            'If the resource is running, it is stopped while its volume data is copied.',
                            'The resource is started again after the copy, also when the copy fails.',
                        ]}
                        onsubmit={() => { cloneTo(); return true; }} />
                {:else}
                    <p class="text-[13px] text-neutral-500 dark:text-fg-dim">
                        The running resource will not be changed.
                    </p>
                    <Button disabled={!cloneReady} loading={busy === 'clone'} onclick={cloneTo}>
                        Clone resource
                    </Button>
                {/if}
            </div>
        </SettingsSection>

        {#if sectionProps.isDev}
            <SettingsSection id="migrate-destination-section" title="Migrate to another server"
                helper="Move this resource to a different validated and reachable server. The resource is stopped and persistent volumes can be transferred.">
                {#snippet actions()}
                    <StatusBadge status="Dev" type="warning" />
                {/snippet}
                <Callout type="warning" title="Downtime">
                    Migration stops the resource on the source server. After volume transfer finishes, redeploy on
                    the target server. Source volumes are left in place for safety — clean them up manually when you
                    confirm the migration succeeded. Only other servers that are validated and reachable are listed.
                </Callout>

                <div class="mt-4 grid gap-4 md:grid-cols-2">
                    <Listbox id="migrate-resource-server" label="Target server" options={migrateServerOptions}
                        placeholder="Choose a server…" emptyText="No other validated and reachable servers are available."
                        bind:value={migrateServer} onchange={() => { migrateDestination = null; }} />

                    <Listbox id="migrate-resource-destination" label="Network destination" options={migrateDestinationOptions}
                        disabled={!isSet(migrateServer)} placeholder="Choose a destination…"
                        emptyText="No network destinations are available on this server." bind:value={migrateDestination} />
                </div>

                {#if migrateDestination}
                    <div class="mt-4 flex">
                        <Checkbox id="migrateVolumeData" label="Migrate persistent volume data" bind:checked={migrateVolumeData}
                            helper="Named Docker volumes and bind-mount host paths are transferred when both servers are managed by Coolify." />
                    </div>

                    <div class="mt-4 flex flex-col gap-3 border-t border-neutral-200 pt-4 sm:flex-row sm:items-center sm:justify-between dark:border-white/[0.07]">
                        <p class="text-[13px] text-neutral-500 dark:text-fg-dim">
                            The resource keeps the same UUID and configuration. Only the hosting server and network
                            destination change.
                        </p>
                        {#snippet migrateTrigger()}
                            <Button loading={busy === 'migrate'}>Migrate resource</Button>
                        {/snippet}
                        <ModalConfirmation title="Migrate this resource?" confirmWithText={false} confirmWithPassword={false}
                            step2ButtonText="Migrate resource" trigger={migrateTrigger}
                            actions={['The resource will be stopped on the source server.', 'Redeploy the resource after the migration completes.']}
                            onsubmit={() => { migrateTo(); return true; }} />
                    </div>
                {/if}
            </SettingsSection>
        {/if}

        <SettingsSection id="move-resource-section" title="Move resource"
            helper="Transfer this resource to another project environment without changing the running deployment.">
            {#if projects.length > 0}
                <div class="grid gap-4 md:grid-cols-2">
                    <Listbox id="move-resource-project" label="Project" options={cloneProjectOptions} placeholder="Choose a project…"
                        bind:value={moveProject} onchange={() => { moveEnvironment = null; }} />

                    <Listbox id="move-resource-environment" label="Environment" helper="The current environment is excluded."
                        options={moveEnvironmentOptions} disabled={!moveProject || moveEnvironments.length === 0}
                        placeholder="Choose an environment…" bind:value={moveEnvironment} />
                </div>

                {#if blockingSources.length > 0}
                    <div class="mt-4" role="status">
                        <Callout type="warning" title="These secret manager sources block the move">
                            <p class="font-mono">{blockingSources.join(', ')}</p>
                            Remove them, or allow their tokens in the target environment.
                        </Callout>
                    </div>
                {/if}

                {#if moveEnvironment}
                    <div class="mt-4 flex flex-col gap-3 border-t border-neutral-200 pt-4 sm:flex-row sm:items-center sm:justify-between dark:border-white/[0.07]">
                        <p class="text-[13px] text-neutral-500 dark:text-fg-dim">
                            All configuration will move with the resource.
                        </p>
                        <Button loading={busy === 'move'} onclick={moveTo}>Move resource</Button>
                    </div>
                {/if}
            {:else}
                <Empty size="sm" title="No destination environments"
                    description="Create another project or environment before moving this resource."
                    iconName="projects" />
            {/if}
        </SettingsSection>
    {/if}

    {#if sectionProps.exportUrl}
        <SettingsSection id="export-resource-section" title="Export as coolify.json"
            helper="Download the current settings of this resource as a coolify.json file. Secret values stay out of it.">
            <div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                <p class="text-[13px] text-neutral-500 dark:text-fg-dim">
                    The file holds only this resource. Applied to a linked environment, it removes the other managed resources.
                </p>
                <Button title="Download coolify.json with the current settings" loading={busy === 'export'} onclick={downloadExport}>
                    <Reicon name="download" class="size-3.5" />
                    Export
                </Button>
            </div>
        </SettingsSection>
    {/if}

    {#if !sectionProps.canUpdate}
        <Callout type="danger" title="Insufficient permissions">
            You do not have permission to clone or move this resource. Contact a team administrator for access.
        </Callout>
    {/if}
</div>

<script lang="ts">
    // livewire/node/partials/general.blade.php (the `general` section of Livewire\Node\Show).
    import NodeLayout from '@/components/cluster/NodeLayout.svelte';
    import type { NodeLayoutData } from '@/components/cluster/types';
    import { actionPath, nodeAction } from '@/components/node/action';
    import { NodeForm } from '@/components/node/NodeForm.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';

    type Field = string | number | null;
    /** NodeGeneralData::formValues(). */
    type FormValues = {
        connection: {
            name: string; description: string | null; ip: string; user: string; port: Field;
            settings: { connection_timeout: Field; server_timezone: string; wildcard_domain: string | null };
        };
        imageCleanup: { frequency: string; threshold: Field };
        buildLimits: { concurrent_builds: Field; memory_limit_gb: Field; cpu_limit: Field; cache_gb: Field };
        gpuEnabled: boolean;
    };

    let { nodeLayout, canUpdate, canManageSentinel, timezones, form, overview, lastImageCleanup, builds, gpu, actionUrl }: {
        nodeLayout: NodeLayoutData;
        canUpdate: boolean;
        canManageSentinel: boolean;
        timezones: string[];
        form: FormValues;
        overview: {
            isUsable: boolean;
            validationLogs: string | null;
            isCrashDetectionSlow: boolean;
            details: Record<string, string>;
            privateIp: string | null;
        };
        lastImageCleanup: string | null;
        builds: { supportsConcurrentBuilds: boolean; memoryLimit: string | null; isReplacePending: boolean; hasManyBuildSlots: boolean };
        gpu: { check: string | null; devices: string[] };
        actionUrl: string;
    } = $props();

    // The settings of the connection next to its columns, so that each field has its own dirty state.
    const connection = new NodeForm(() => {
        const { settings, ...columns } = form.connection;
        return { ...columns, ...settings };
    });
    const imageCleanup = new NodeForm(() => form.imageCleanup);
    const buildLimits = new NodeForm(() => form.buildLimits);
    const gpuForm = new NodeForm(() => ({ gpuEnabled: form.gpuEnabled }));

    const saveConnection = () => connection.save(actionPath(actionUrl, 'connection'), ({ name, description, ip, user, port, ...settings }) => ({
        connection: { name, description, ip, user, port, settings },
    }), ['form', 'overview', 'nodeLayout']);
    const saveImageCleanup = () => imageCleanup.save(actionPath(actionUrl, 'image-cleanup'), (values) => ({ imageCleanup: values }), ['form']);
    const saveBuildLimits = () => buildLimits.save(actionPath(actionUrl, 'build-limits'), (values) => ({ buildLimits: values }), ['form', 'builds']);
    const saveGpu = () => gpuForm.save(actionPath(actionUrl, 'gpu'), (values) => values, ['form']);

    let running = $state<string | null>(null);

    async function run(action: string, reload: string[]): Promise<void> {
        running = action;
        await nodeAction(actionPath(actionUrl, action), {}, reload);
        running = null;
    }

    function submit(save: () => Promise<void>): (event: SubmitEvent) => void {
        return (event) => {
            event.preventDefault();
            void save();
        };
    }

    const timezoneOptions = $derived(timezones.map((timezone) => ({ value: timezone, label: timezone })));
</script>

{#snippet overviewActions()}
    <Button isHighlighted={!overview.isUsable} title="Check Podman and the host requirements, then update the server status"
        loading={running === 'validate'} onclick={() => run('validate', ['overview', 'builds', 'gpu', 'nodeLayout'])}>
        <Reicon name={overview.isUsable ? 'refresh' : 'alert-circle'} class="size-3.5" />
        {overview.isUsable ? 'Revalidate connection' : 'Validate connection'}
    </Button>
    <Button title="Refresh server information" loading={running === 'refresh'} onclick={() => run('refresh', ['overview', 'builds', 'gpu', 'nodeLayout'])}>
        <Reicon name="refresh" class="size-3.5" />
        Refresh details
    </Button>
{/snippet}

{#snippet cleanupAction()}
    <Button title="Clean up images now" loading={running === 'cleanup-images'} onclick={() => run('cleanup-images', ['lastImageCleanup'])}>
        Clean up now
    </Button>
{/snippet}

<NodeLayout {nodeLayout} activeMenu="general">
    <SettingsSection id="node-overview-section" title="Server overview" helper="Connection details and host information that Sentinel reports."
        actions={canManageSentinel ? overviewActions : undefined}>
        {#if overview.validationLogs}
            <Callout type="warning" title="Server is not ready" class="mb-4">{overview.validationLogs}</Callout>
        {/if}
        {#if overview.isCrashDetectionSlow}
            <Callout type="warning" title="Crash detection is slow" class="mb-4">
                Podman events are not available. Sentinel sees a stopped or crashed container only at its check of each 15 seconds. The Sentinel log on the server shows the reason.
            </Callout>
        {/if}

        <div class="flex items-start gap-3">
            <div class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-600 dark:bg-white/[0.06] dark:text-fg-dim">
                <Reicon name="servers" class="size-4.5" />
            </div>
            <div>
                <p class="text-sm font-medium text-neutral-950 dark:text-fg">{nodeLayout.name}</p>
                <p class="mt-1 text-xs leading-5 text-neutral-500 dark:text-fg-dim">
                    {overview.isUsable ? 'The server is reachable, validated, and ready to host resources.' : 'Validate the connection before using this server.'}
                </p>
            </div>
        </div>

        <dl class="mt-4 grid gap-x-6 gap-y-5 border-t border-neutral-200 pt-4 sm:grid-cols-2 lg:grid-cols-3 dark:border-white/[0.08]">
            {#each Object.entries(overview.details) as [label, value] (label)}
                <div class="min-w-0">
                    <dt class="text-xs font-medium text-neutral-500 dark:text-fg-dim">{label}</dt>
                    <dd class="mt-1 flex min-w-0 items-center gap-1.5 text-sm font-medium text-neutral-950 dark:text-fg">
                        <span class="truncate">{value}</span>
                    </dd>
                </div>
            {/each}
            <div>
                <dt class="text-xs font-medium text-neutral-500 dark:text-fg-dim">Cluster</dt>
                <dd class="mt-1 text-sm font-medium text-neutral-950 dark:text-fg">
                    {#if nodeLayout.cluster}
                        <AppLink href={nodeLayout.cluster.href}>{nodeLayout.cluster.name}</AppLink>
                    {:else}
                        <span class="text-neutral-500 dark:text-fg-dim">Not assigned</span>
                    {/if}
                </dd>
            </div>
        </dl>
    </SettingsSection>

    <form onsubmit={submit(saveConnection)} class="application-settings-form">
        <UnsavedBar dirty={connection.isDirty()} saving={connection.saving} onsave={saveConnection} />
        <SettingsSection id="node-connection-section" title="Connection" helper="How Coolify identifies and connects to this server.">
            <div class="grid gap-4 sm:grid-cols-2">
                <Input id="connection.name" label="Name" disabled={!canUpdate} required bind:value={connection.values.name}
                    dirty={connection.isDirty('name')} error={connection.errors['connection.name']} />
                <Input id="connection.description" label="Description" disabled={!canUpdate} bind:value={connection.values.description}
                    dirty={connection.isDirty('description')} error={connection.errors['connection.description']} />
            </div>
            <div class="mt-4 grid gap-4 lg:grid-cols-3">
                <Input id="connection.ip" label="IP address or domain" type="password" disabled={!canUpdate} required bind:value={connection.values.ip}
                    dirty={connection.isDirty('ip')} error={connection.errors['connection.ip']} />
                <Input id="connection.user" label="SSH user" disabled={!canUpdate} required bind:value={connection.values.user}
                    dirty={connection.isDirty('user')} error={connection.errors['connection.user']} />
                <Input id="connection.port" label="SSH port" type="number" min="1" max="65535" disabled={!canUpdate} required bind:value={connection.values.port}
                    dirty={connection.isDirty('port')} error={connection.errors['connection.port']} />
            </div>
            {#if overview.privateIp}
                <div class="mt-4 grid gap-4 lg:grid-cols-3">
                    <Input id="node-connection-private-ip" label="Private IP" type="password" value={overview.privateIp} readonly />
                </div>
            {/if}
            <div class="mt-4 grid gap-4 lg:grid-cols-3">
                <Input id="connection.settings.connection_timeout" label="Connection timeout" type="number" min="1" max="300" required
                    helper="Seconds to wait before an SSH connection fails." disabled={!canUpdate} bind:value={connection.values.connection_timeout}
                    dirty={connection.isDirty('connection_timeout')} error={connection.errors['connection.settings.connection_timeout']} />
                <Listbox id="connection.settings.server_timezone" label="Server timezone" searchable options={timezoneOptions} disabled={!canUpdate}
                    bind:value={connection.values.server_timezone} error={connection.errors['connection.settings.server_timezone']} />
                <Input id="connection.settings.wildcard_domain" label="Wildcard domain" placeholder="https://example.com"
                    helper="New resources can receive generated subdomains from this domain." disabled={!canUpdate} bind:value={connection.values.wildcard_domain}
                    dirty={connection.isDirty('wildcard_domain')} error={connection.errors['connection.settings.wildcard_domain']} />
            </div>
        </SettingsSection>
    </form>

    <form onsubmit={submit(saveImageCleanup)} class="application-settings-form">
        <UnsavedBar dirty={imageCleanup.isDirty()} saving={imageCleanup.saving} onsave={saveImageCleanup} />
        <SettingsSection id="node-image-cleanup-section" title="Image cleanup"
            helper="Removes the images that no container uses. The deployed revision and the 2 revisions before it of each application, the last 3 builds of each application on a builder server, and the builder, BuildKit, and Sentinel images stay. Volumes, networks, and the build cache stay."
            actions={canUpdate ? cleanupAction : undefined}>
            <div class="grid gap-4 sm:grid-cols-2">
                <Input id="imageCleanup.frequency" label="Frequency" placeholder="0 0 * * *" required
                    helper="A cron expression in the timezone of the server. The default is every day at 00:00." disabled={!canUpdate}
                    bind:value={imageCleanup.values.frequency} dirty={imageCleanup.isDirty('frequency')} />
                <Input id="imageCleanup.threshold" label="Disk threshold (%)" type="number" min="1" max="100" required
                    helper="A cleanup also starts when the disk use of the server is at or above this value." disabled={!canUpdate}
                    bind:value={imageCleanup.values.threshold} dirty={imageCleanup.isDirty('threshold')} />
            </div>
            {#if lastImageCleanup}
                <p class="mt-4 text-sm text-neutral-500 dark:text-fg-dim">{lastImageCleanup}</p>
            {/if}
        </SettingsSection>
    </form>

    <form onsubmit={submit(saveBuildLimits)} class="application-settings-form">
        <UnsavedBar dirty={buildLimits.isDirty()} saving={buildLimits.saving} onsave={saveBuildLimits} />
        {#snippet saveLimits()}
            <Button type="submit" loading={buildLimits.saving} showLoadingIndicator={false}>Save</Button>
        {/snippet}
        <SettingsSection id="node-builds-section" title="Builds"
            helper="The builds that this server runs at the same time, and the limits of BuildKit. All builds of the server share BuildKit. Other builds of the cluster wait in a queue of at most 50 builds. Only a team admin can change these settings."
            actions={canUpdate ? saveLimits : undefined}>
            <div class="grid gap-4 sm:grid-cols-2">
                <Input id="buildLimits.concurrent_builds" label="Concurrent builds" type="number" min="1" max="16" required
                    helper="1 to 16. The default is 1. Each build uses memory and CPU of the server, and a queue worker of Coolify while it runs." disabled={!canUpdate}
                    bind:value={buildLimits.values.concurrent_builds} dirty={buildLimits.isDirty('concurrent_builds')} />
                <Input id="buildLimits.memory_limit_gb" label="BuildKit memory limit (GB)" type="number" step="0.25" min="0.25" placeholder="50% of the server memory"
                    helper="Empty: 50% of the memory of the server. At the limit, the kernel stops BuildKit, and the running builds of this server fail." disabled={!canUpdate}
                    bind:value={buildLimits.values.memory_limit_gb} dirty={buildLimits.isDirty('memory_limit_gb')} />
                <Input id="buildLimits.cpu_limit" label="BuildKit CPU limit" type="number" step="0.1" min="0.1" placeholder="No limit"
                    helper="Empty: no limit. BuildKit always has half of the CPU weight of a workload, so workloads get priority when the server is busy." disabled={!canUpdate}
                    bind:value={buildLimits.values.cpu_limit} dirty={buildLimits.isDirty('cpu_limit')} />
                <Input id="buildLimits.cache_gb" label="Build cache (GB)" type="number" min="1" placeholder="20% of the root disk"
                    helper="Empty: 20% of the root disk. BuildKit removes old cache above this size, and keeps 10% of the disk free." disabled={!canUpdate}
                    bind:value={buildLimits.values.cache_gb} dirty={buildLimits.isDirty('cache_gb')} />
            </div>
            <div class="mt-4 space-y-1 text-sm text-neutral-500 dark:text-fg-dim">
                {#if !builds.supportsConcurrentBuilds}
                    <p>Sentinel on this server is too old for concurrent builds and BuildKit limits. It runs 1 build at a time. Upgrade Sentinel to use these settings.</p>
                {:else}
                    {#if builds.memoryLimit}
                        <p>BuildKit memory limit now: {builds.memoryLimit}.</p>
                    {/if}
                    {#if builds.isReplacePending}
                        <p>New BuildKit limits wait until the running builds of this server end. No new build starts here until then.</p>
                    {/if}
                {/if}
                {#if builds.hasManyBuildSlots}
                    <p class="text-amber-700 dark:text-warning">The servers of this Coolify instance allow 3 or more concurrent builds. Each running build holds a queue worker. A self-hosted Coolify has 4 queue workers by default (HORIZON_MAX_PROCESSES), so many builds can delay deploys and other jobs.</p>
                {/if}
            </div>
        </SettingsSection>
    </form>

    <form onsubmit={submit(saveGpu)} class="application-settings-form">
        {#snippet saveGpuAction()}
            <Button type="submit" loading={gpuForm.saving} showLoadingIndicator={false}>Save</Button>
        {/snippet}
        <SettingsSection id="node-gpu-section" title="GPU"
            helper="NVIDIA GPUs for cluster applications, through the CDI spec of the NVIDIA Container Toolkit. Coolify does not install the driver or the toolkit."
            actions={canUpdate ? saveGpuAction : undefined}>
            <Checkbox id="gpuEnabled" label="Allow GPU workloads" disabled={!canUpdate} bind:checked={gpuForm.values.gpuEnabled}
                helper="Only a team admin can change this. A GPU gives a container device files and driver files of the server. Applications that ask for a GPU deploy only on servers that allow it." />
            <div class="mt-4 text-sm text-neutral-500 dark:text-fg-dim">
                {#if gpu.check === null}
                    Sentinel on this server does not report GPUs yet. Upgrade Sentinel to see the CDI check.
                {:else}
                    <p>CDI check: {gpu.check}</p>
                    {#if gpu.devices.length > 0}
                        <p class="mt-1 font-mono">{gpu.devices.join(', ')}</p>
                    {/if}
                {/if}
                <p class="mt-1">To use a GPU, install the NVIDIA driver and the NVIDIA Container Toolkit, then run
                    <code>nvidia-ctk cdi generate --output=/etc/cdi/nvidia.yaml</code>. See the
                    <a class="underline" href="https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/latest/cdi-support.html" target="_blank" rel="noopener">NVIDIA CDI documentation</a>.</p>
            </div>
        </SettingsSection>
    </form>
</NodeLayout>

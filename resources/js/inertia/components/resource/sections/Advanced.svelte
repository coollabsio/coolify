<script lang="ts">
    // livewire/project/application/advanced.blade.php (Sections\AdvancedSection): build, deployment, Git, container,
    // GPU, and proxy settings of an application. A listbox saves the whole form at once (instantSave); the text
    // fields have their own save actions, like the Livewire methods.
    import { type Snippet } from 'svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxOption, type ListboxValue } from '@/components/ui/Listbox.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import SettingsSubsection from '@/components/ui/SettingsSubsection.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { sectionRequest, type SectionResource } from '../section';
    import { onPropReload } from '@/lib/propReload';

    type AdvancedForm = {
        isForceHttpsEnabled: boolean;
        isGitSubmodulesEnabled: boolean;
        isGitLfsEnabled: boolean;
        isGitShallowCloneEnabled: boolean;
        isAutoDeployEnabled: boolean;
        isAutoCancelQueuedDeploymentsEnabled: boolean;
        isAutoCancelBuildingDeploymentsEnabled: boolean;
        isLogDrainEnabled: boolean;
        isGpuEnabled: boolean;
        gpuDriver: string;
        gpuCount: string | null;
        gpuDeviceIds: string | null;
        gpuOptions: string | null;
        isBuildServerEnabled: boolean;
        isConsistentContainerNameEnabled: boolean;
        customInternalName: string | null;
        customContainerNamePrefix: string | null;
        isGzipEnabled: boolean;
        isStripprefixEnabled: boolean;
        isRawComposeDeploymentEnabled: boolean;
        isConnectToDockerNetworkEnabled: boolean;
        disableBuildCache: boolean;
        injectBuildArgsToDockerfile: boolean;
        includeSourceCommitInBuild: boolean;
        includeNetworkHostsInBuild: boolean;
        maxRestartCount: number | string | null;
        stopGracePeriod: number | string | null;
        rollingUpdateDrainSeconds: number | string | null;
        certificateResolverMode: 'server' | 'none' | 'custom';
        certificateResolverName: string | null;
    };
    type BooleanField = { [K in keyof AdvancedForm]: AdvancedForm[K] extends boolean ? K : never }[keyof AdvancedForm];
    type Gpu = { index: number | string | null; name: string; memoryGb: number; uuid: string };
    type GpuServer = { id: number; name: string; url: string; checked: string | null; gpus: Gpu[] | null; toolkit: boolean };

    let { sectionProps }: {
        resource: SectionResource;
        sectionProps: {
            canUpdate: boolean;
            uuid: string;
            isGitBased: boolean;
            isArchiveSource: boolean;
            isCompose: boolean;
            labelsManagedByCoolify: boolean;
            isTraefikProxy: boolean;
            serverCertificateResolver: string;
            maxContainerNamePrefixLength: number;
            stopGracePeriod: { default: number; min: number; max: number };
            rollingUpdateDrain: { default: number; max: number };
            gpu: { canRefresh: boolean; canUpdateServer: boolean; servers: GpuServer[] };
            form: AdvancedForm;
            generalUrl: string;
            url: string;
        };
    } = $props();

    // svelte-ignore state_referenced_locally
    let form = $state<AdvancedForm>({ ...sectionProps.form });
    // svelte-ignore state_referenced_locally
    let snapshot = $state<AdvancedForm>({ ...sectionProps.form });
    let errors = $state<Record<string, string>>({});
    let busy = $state<string | null>(null);

    onPropReload('sectionProps', () => {
        form = { ...sectionProps.form };
        snapshot = { ...sectionProps.form };
    });

    const canUpdate = $derived(sectionProps.canUpdate);
    const isDirty = (field: keyof AdvancedForm): boolean => String(form[field] ?? '') !== String(snapshot[field] ?? '');
    const gpuDirty = $derived((['gpuDriver', 'gpuCount', 'gpuDeviceIds', 'gpuOptions'] as const).some(isDirty));

    /** Runs a Livewire method of Advanced with the current form (the component state that Livewire sends). */
    async function run(action: string, { layout = true, fields = form }: { layout?: boolean; fields?: Partial<AdvancedForm> } = {}): Promise<void> {
        busy = action;
        const result = await sectionRequest(sectionProps.url, { action, ...fields }, { reload: layout ? ['sectionProps', 'layout'] : ['sectionProps'] });
        busy = null;
        errors = result.errors;
    }

    const instantSave = (): Promise<void> => run('instantSave');

    function saveCertificateResolverMode(): Promise<void> | void {
        // A custom resolver waits for its name before it saves.
        if (form.certificateResolverMode === 'custom' && !form.certificateResolverName?.trim()) {
            delete errors.certificateResolverName;
            return;
        }
        return run('saveCertificateResolver', { fields: { certificateResolverMode: form.certificateResolverMode, certificateResolverName: form.certificateResolverName } });
    }

    const bool = (yes: string, no: string, yesFirst = true): ListboxOption[] => yesFirst
        ? [{ value: 'true', label: yes }, { value: 'false', label: no }]
        : [{ value: 'false', label: no }, { value: 'true', label: yes }];

    const resolverOptions = $derived<ListboxOption[]>([
        { value: 'server', label: `Server setting (${sectionProps.serverCertificateResolver})` },
        { value: 'none', label: 'None (use your own certificates)' },
        { value: 'custom', label: 'Custom resolver' },
    ]);
</script>

{#snippet rawComposeHelper()}
    WARNING: Advanced use cases only. In raw mode your compose file is deployed as-is. Nothing is modified by Coolify and you need to configure the proxy parts. More info in the <a class="underline dark:text-white" href="https://coolify.io/docs/knowledge-base/docker/compose#raw-docker-compose-deployment">documentation</a>.
{/snippet}

{#snippet predefinedNetworkHelper()}
    By default a compose resource only gets its own internal network. Connecting to a Coolify predefined network may require different internal DNS names.<br><br>Production and its preview deployments share this network: a service name such as <b>db</b> resolves to the production container, also from a preview. Use <b>{'${SERVICE_NAME_DB}'}</b> as the hostname to reach the service of the same deployment. More info <a class="underline dark:text-white" target="_blank" href="https://coolify.io/docs/applications/deployments/preview-deployments#docker-compose-preview-names">here</a>.
{/snippet}

{#snippet consistentNameHelper()}
    With a consistent name the container is always called {sectionProps.uuid}. <span class="font-bold dark:text-warning">You will lose the rolling update feature!</span>
{/snippet}

{#snippet toggle(field: BooleanField, label: string, options: ListboxOption[], helper: string | Snippet | null = null, disabled = false)}
    <Listbox id={field} {label} {helper} {options} disabled={!canUpdate || disabled}
        bind:value={() => String(form[field]), (value: ListboxValue) => (form[field] = value === 'true')}
        onchange={instantSave} />
{/snippet}

<div>
    <div class="flex flex-col gap-6">
        {#if !sectionProps.isArchiveSource}
        <SettingsSection id="advanced-build-section" title="Build & deploy"
            helper="How images are built, how deployments start, and how the repository is cloned.">
            <div class="grid w-full gap-4 sm:grid-cols-2">
                {@render toggle('disableBuildCache', 'Build cache', bool('Rebuild from scratch every time', 'Use Docker build cache', false),
                    'Disabling the cache forces a completely fresh Docker build on every deployment.')}
                {@render toggle('injectBuildArgsToDockerfile', 'Build arguments', bool('Inject build args automatically', 'Managed manually in Dockerfile'),
                    'When injected automatically, Coolify adds ARG statements to your Dockerfile for build-time variables. Manage them manually to preserve Docker build cache.')}
                {@render toggle('includeSourceCommitInBuild', 'Source commit availability', bool('Available during build', 'Runtime only (preserves cache)', false),
                    'SOURCE_COMMIT (git commit hash) is always available at runtime. Making it available during build invalidates the cache on every commit.')}
                {@render toggle('includeNetworkHostsInBuild', 'Network hosts during build', bool('Add network containers as hosts', 'Do not add (preserves cache)'),
                    'When added, the build can reach the containers on the destination network by name. Each time a resource on the network is added or removed, the Docker build cache is invalidated. Preview deployments are never added, and no hosts are added on a build server.')}
            </div>
            {#if sectionProps.isGitBased}
                <SettingsSubsection id="advanced-deployment-section" title="Deployment" helper="Automatic deployments from Git webhooks.">
                    <div class="grid w-full gap-4 sm:grid-cols-2">
                        {@render toggle('isAutoDeployEnabled', 'Auto deploy', bool('Deploy on push (webhooks)', 'Manual deployments only'),
                            'Automatically deploy new commits based on Git webhooks.')}
                        {@render toggle('isAutoCancelQueuedDeploymentsEnabled', 'Queued webhook deployments', bool('Cancel when a newer push arrives', 'Deploy every push'),
                            'When a newer push arrives, cancel the older webhook deployments that still wait in the queue, so only the latest commit is built. Manual, API, restart, and rollback deployments are never cancelled.',
                            form.isAutoCancelBuildingDeploymentsEnabled)}
                        {@render toggle('isAutoCancelBuildingDeploymentsEnabled', 'Building webhook deployments', bool('Stop the build when a newer push arrives', 'Let the build finish', false),
                            'When a newer push arrives, also stop the older webhook deployment that is still building. A deployment that already started to replace containers always finishes. This also cancels queued webhook deployments.')}
                    </div>
                </SettingsSubsection>

                <SettingsSubsection id="advanced-git-section" title="Git" helper="Options applied while cloning the repository during builds.">
                    <div class="grid w-full gap-4 sm:grid-cols-2">
                        {@render toggle('isGitSubmodulesEnabled', 'Submodules', bool('Clone submodules', 'Skip submodules'),
                            'Allow Git submodules during the build process.')}
                        {@render toggle('isGitLfsEnabled', 'Git LFS', bool('Enabled', 'Disabled'), 'Allow Git LFS during the build process.')}
                        {@render toggle('isGitShallowCloneEnabled', 'Clone depth', bool('Shallow clone (latest commit only)', 'Full history', false),
                            'Shallow cloning (--depth=1) speeds up deployments by only fetching the latest commit, useful for large repositories.')}
                    </div>
                </SettingsSubsection>
            {/if}
            {#if sectionProps.isCompose}
                <SettingsSubsection id="advanced-compose-section" title="Docker compose" helper="Advanced behavior for compose-based deployments.">
                    <div class="grid w-full gap-4 sm:grid-cols-2">
                        {@render toggle('isRawComposeDeploymentEnabled', 'Compose deployment', bool('Raw (deploy file as-is)', 'Managed by Coolify', false),
                            rawComposeHelper)}
                        {@render toggle('isConnectToDockerNetworkEnabled', 'Predefined network', bool('Connect to the predefined Coolify network', 'Use the stack network only', false),
                            predefinedNetworkHelper)}
                    </div>
                </SettingsSubsection>
            {/if}
        </SettingsSection>
        {/if}

        <SettingsSection id="advanced-container-section" title="Container"
            helper="Naming, shutdown, logs, and GPU access for the deployed container.">
            <div class="grid w-full gap-4 sm:grid-cols-2">
                {@render toggle('isConsistentContainerNameEnabled', 'Container naming', bool('Consistent name (no rolling updates)', 'Generated name (rolling updates)', false),
                    consistentNameHelper)}
                {#if snapshot.isConsistentContainerNameEnabled === true}
                    <form onsubmit={(event) => { event.preventDefault(); run('saveCustomName'); }} class="w-full">
                        <UnsavedBar dirty={isDirty('customInternalName')} saving={busy === 'saveCustomName'} onsave={() => run('saveCustomName')} />
                        <Input id="customInternalName" label="Custom container name" disabled={!canUpdate}
                            bind:value={form.customInternalName} dirty={isDirty('customInternalName')}>
                            {#snippet helper()}
                                You can add a custom name for your container.<br><br>The name is converted to slug format when saved. <span class="font-bold dark:text-warning">You will lose the rolling update feature!</span>
                            {/snippet}
                        </Input>
                    </form>
                {:else}
                    <form onsubmit={(event) => { event.preventDefault(); run('saveCustomNamePrefix'); }} class="w-full">
                        <UnsavedBar dirty={isDirty('customContainerNamePrefix')} saving={busy === 'saveCustomNamePrefix'} onsave={() => run('saveCustomNamePrefix')} />
                        <Input id="customContainerNamePrefix" label="Container name prefix" placeholder="e.g. my-api" disabled={!canUpdate}
                            bind:value={form.customContainerNamePrefix} dirty={isDirty('customContainerNamePrefix')}>
                            {#snippet helper()}
                                Optional prefix for generated container names. Containers are named <span class="font-bold">prefix-timestamp</span>, for example <span class="font-bold">shop-api-20260908T141530</span>, instead of starting with <span class="font-bold">{sectionProps.uuid}</span>.<br><br>The prefix is converted to slug format when saved, can be up to {sectionProps.maxContainerNamePrefixLength} characters and must be unique on this server. Rolling updates keep working.
                            {/snippet}
                        </Input>
                    </form>
                {/if}
            </div>
            <SettingsSubsection id="advanced-operations-section" title="Operations"
                helper="Shutdown and restart behavior for this application's containers.">
                <div class="grid w-full gap-4 lg:grid-cols-2">
                    <Input type="number" id="stopGracePeriod" label="Stop grace period (seconds)" disabled={!canUpdate}
                        placeholder={String(sectionProps.stopGracePeriod.default)}
                        min={sectionProps.stopGracePeriod.min} max={sectionProps.stopGracePeriod.max}
                        helper={`How long to wait for graceful shutdown during rolling updates, manual stops, and restarts. Applies to all containers for this application. Saved automatically. Default: ${sectionProps.stopGracePeriod.default} seconds. Range: ${sectionProps.stopGracePeriod.min}-${sectionProps.stopGracePeriod.max} seconds (1 hour).`}
                        bind:value={form.stopGracePeriod} dirty={isDirty('stopGracePeriod')} error={errors.stopGracePeriod}
                        onchange={() => run('saveStopGracePeriod', { fields: { stopGracePeriod: form.stopGracePeriod === null ? '' : String(form.stopGracePeriod) } })} />
                    {#if !sectionProps.isCompose}
                        <Input type="number" min="0" max={sectionProps.rollingUpdateDrain.max} id="rollingUpdateDrainSeconds"
                            label="Rolling update drain time (seconds)" disabled={!canUpdate}
                            helper={`How long to wait after the new container is healthy before the old containers stop during a rolling update. The proxy needs this time to send traffic to the new container. Saved automatically. Default: ${sectionProps.rollingUpdateDrain.default} seconds. Range: 0-${sectionProps.rollingUpdateDrain.max} seconds. Set to 0 to turn off the wait.`}
                            bind:value={form.rollingUpdateDrainSeconds} dirty={isDirty('rollingUpdateDrainSeconds')} error={errors.rollingUpdateDrainSeconds}
                            onchange={() => run('saveRollingUpdateDrainSeconds', { layout: false, fields: { rollingUpdateDrainSeconds: form.rollingUpdateDrainSeconds } })} />
                    {/if}
                    <Input type="number" min="0" id="maxRestartCount" label="Max restart count" disabled={!canUpdate}
                        helper="Maximum number of restarts before Coolify automatically stops the application and sends a notification. Saved automatically. Set to 0 to disable the limit."
                        bind:value={form.maxRestartCount} dirty={isDirty('maxRestartCount')}
                        onchange={() => run('saveMaxRestartCount', { layout: false, fields: { maxRestartCount: form.maxRestartCount } })} />
                </div>
            </SettingsSubsection>
            <SettingsSubsection id="advanced-logs-section" title="Logs" helper="Forward container logs to an external endpoint.">
                <div class="grid w-full gap-4 sm:grid-cols-2">
                    {@render toggle('isLogDrainEnabled', 'Log drain', bool('Send logs to the log drain endpoint', 'Disabled', false),
                        'Drain logs to the log drain endpoint configured in your Server settings.')}
                </div>
            </SettingsSubsection>
            {#if !sectionProps.isCompose}
                <SettingsSubsection id="advanced-gpu-section" title="GPU">
                    {#snippet helper()}
                        Give this application access to the host's GPUs. More info <a href="https://docs.docker.com/compose/gpu-support/" class="underline dark:text-white" target="_blank">here</a>.
                    {/snippet}
                    {#snippet actions()}
                        <Button authDisabled={!sectionProps.gpu.canUpdateServer} disabled={!sectionProps.gpu.canRefresh || !sectionProps.gpu.canUpdateServer}
                            tooltip={sectionProps.gpu.canRefresh ? null : 'Validate the server connection first.'}
                            loading={busy === 'refreshGpus'} onclick={() => run('refreshGpus', { layout: false })}>
                            <Reicon name="refresh" class="size-3.5" />
                            Refresh GPUs
                        </Button>
                    {/snippet}
                    <Callout type="info" title="Detected GPUs" class="mb-5">
                        {#each sectionProps.gpu.servers as gpuServer, index (gpuServer.id)}
                            <div class={[index > 0 && 'mt-2']}>
                                <p class="font-medium text-neutral-700 dark:text-fg">
                                    <a href={gpuServer.url} class="underline">{gpuServer.name}</a>
                                    {#if gpuServer.checked}
                                        <span class="font-normal text-neutral-500 dark:text-fg-dim" data-relative-time>· checked
                                            {gpuServer.checked}</span>
                                    {/if}
                                </p>
                                <!-- components/server/gpu-list.blade.php -->
                                <div class="text-[12px] leading-5 text-neutral-600 dark:text-fg-dim">
                                    {#if gpuServer.gpus === null}
                                        <p>Not checked yet. Refresh to find GPUs.</p>
                                    {:else if gpuServer.gpus.length === 0}
                                        <p>No NVIDIA GPU found (<span class="font-mono">nvidia-smi</span> is not installed or shows no GPU).</p>
                                    {:else}
                                        <ul>
                                            {#each gpuServer.gpus as gpu (gpu.uuid)}
                                                <li>
                                                    <span class="font-mono font-medium text-neutral-950 dark:text-fg">{gpu.index}</span>
                                                    · {gpu.name} · {gpu.memoryGb} GB ·
                                                    <span class="font-mono">{gpu.uuid}</span>
                                                </li>
                                            {/each}
                                        </ul>
                                        {#if !gpuServer.toolkit}
                                            <p class="mt-1 text-warning-900 dark:text-warning">
                                                NVIDIA Container Toolkit not found. Containers cannot use these GPUs until you
                                                <a href="https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/latest/install-guide.html"
                                                    class="underline" target="_blank">install it</a> and restart Docker.
                                            </p>
                                        {/if}
                                    {/if}
                                </div>
                            </div>
                        {/each}
                    </Callout>
                    <div class="grid w-full gap-4 sm:grid-cols-2">
                        {@render toggle('isGpuEnabled', 'GPU access', bool('Enabled', 'Disabled', false))}
                    </div>
                    {#if snapshot.isGpuEnabled}
                        <form id="gpu-settings-form" onsubmit={(event) => { event.preventDefault(); run('submit'); }}
                            class="mt-5 flex w-full flex-col gap-4 border-t border-neutral-200 pt-5 dark:border-white/[0.07]">
                            <UnsavedBar dirty={gpuDirty} saving={busy === 'submit'} onsave={() => run('submit')} />
                            <div class="grid gap-4 sm:grid-cols-2">
                                <Input label="GPU driver" id="gpuDriver" disabled={!canUpdate} bind:value={form.gpuDriver} dirty={isDirty('gpuDriver')} />
                                <Input label="GPU count" placeholder="Empty means use all GPUs" helper="A number, or all." id="gpuCount"
                                    disabled={!canUpdate} bind:value={form.gpuCount} dirty={isDirty('gpuCount')} />
                            </div>
                            <Input label="GPU device ids" placeholder="0,2" id="gpuDeviceIds" disabled={!canUpdate}
                                bind:value={form.gpuDeviceIds} dirty={isDirty('gpuDeviceIds')}>
                                {#snippet helper()}
                                    Comma separated list of device ids. More info <a href="https://docs.docker.com/compose/gpu-support/#access-specific-devices" class="underline dark:text-white" target="_blank">here</a>.
                                {/snippet}
                            </Input>
                            <Textarea rows={6} label="GPU options" id="gpuOptions" placeholder="key=value" disabled={!canUpdate}
                                helper="Driver options. Use one key=value pair per line, or a YAML mapping."
                                bind:value={form.gpuOptions} dirty={isDirty('gpuOptions')} />
                        </form>
                    {/if}
                </SettingsSubsection>
            {/if}
        </SettingsSection>

        <SettingsSection id="advanced-proxy-section" title="Proxy" helper="How the proxy serves traffic for this application.">
            {#if sectionProps.labelsManagedByCoolify}
                <div class="grid w-full gap-4 sm:grid-cols-2">
                    {@render toggle('isGzipEnabled', 'Gzip compression', bool('Enabled', 'Disabled'),
                        'Some services compress data by default. In that case you do not need this.')}
                    {@render toggle('isStripprefixEnabled', 'Path prefixes', bool('Strip prefixes', 'Keep paths as-is'),
                        'Strip Prefix removes prefixes from paths, like /api/ to /.')}
                    {#if sectionProps.isTraefikProxy}
                        <Listbox id="certificateResolverMode" label="Certificate resolver" options={resolverOptions} disabled={!canUpdate}
                            bind:value={() => form.certificateResolverMode, (value: ListboxValue) => (form.certificateResolverMode = value as AdvancedForm['certificateResolverMode'])}
                            onchange={saveCertificateResolverMode}>
                            {#snippet helper()}
                                Traefik certificate resolver for this application's HTTPS routes. Choose <span class="font-bold">None</span> for domains that use certificates from Traefik's dynamic configuration (for example Cloudflare Origin CA certificates). Redeploy the application to apply the change.
                            {/snippet}
                        </Listbox>
                        {#if form.certificateResolverMode === 'custom'}
                            <form onsubmit={(event) => { event.preventDefault(); saveCertificateResolverMode(); }} class="w-full">
                                <UnsavedBar dirty={isDirty('certificateResolverName')} saving={busy === 'saveCertificateResolver'} onsave={() => run('saveCertificateResolver', { fields: { certificateResolverMode: form.certificateResolverMode, certificateResolverName: form.certificateResolverName } })} />
                                <Input id="certificateResolverName" label="Resolver name" placeholder="cloudflare" required disabled={!canUpdate}
                                    helper="Name of a certificate resolver defined in your Traefik configuration. Letters, numbers, hyphens, and underscores only."
                                    bind:value={form.certificateResolverName} dirty={isDirty('certificateResolverName')} error={errors.certificateResolverName} />
                            </form>
                        {/if}
                    {/if}
                </div>
            {:else}
                <Empty size="sm" title="Proxy behavior is managed through labels" iconName="globe"
                    description="Container labels are managed manually for this application. Switch label management back to Coolify to configure the proxy here.">
                    <AppLink class="button" href={sectionProps.generalUrl}>Go to Container labels</AppLink>
                </Empty>
            {/if}
        </SettingsSection>
    </div>
</div>

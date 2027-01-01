<script lang="ts">
    // livewire/project/cluster-application/partials/servers.blade.php (Sections\ClusterScalingSection): the servers of a
    // cluster application, its replicas, the load balancer, and the failover. The page polls while replicas deploy or
    // drain (pollInterval); the forms keep unsaved input then.
    import AppLink from '@/components/ui/AppLink.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxOption } from '@/components/ui/Listbox.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { savedForm } from '../savedForm.svelte';
    import { configurationChangedReload, sectionRequest, type SectionResource } from '../section';

    type ServerOption = { uuid: string; name: string; replicas: number; offline: boolean; description: string | null; disabled: boolean };
    type ReplicasForm = { replicas: number | string | null; selectedServerUuids: string[] };
    type LoadBalancerForm = { isStickySessionEnabled: boolean; stickySessionCookieName: string; stickySessionMaxAge: string | number | null };

    let { resource, sectionProps }: {
        resource: SectionResource;
        sectionProps: {
            cluster: { name: string; href: string } | null;
            servers: { uuid: string; name: string; href: string; replicas: number; offline: boolean }[];
            placements: number;
            replicas: {
                saved: number;
                max: number;
                deploying: number;
                blockedReason: string | null;
                isStackService: boolean;
                serverOptions: ServerOption[];
                form: ReplicasForm;
                url: string;
            } | null;
            loadBalancer: { unsupportedServers: string[]; minMaxAge: number; maxMaxAge: number; form: LoadBalancerForm; url: string } | null;
            failover: { isStackService: boolean; enabled: boolean; hasVolumeData: boolean; url: string } | null;
        };
    } = $props();

    const canUpdate = $derived(resource.canUpdate);
    const servers = $derived(sectionProps.servers);
    const placements = $derived(sectionProps.placements);
    const replicas = $derived(sectionProps.replicas);
    const loadBalancer = $derived(sectionProps.loadBalancer);
    const failover = $derived(sectionProps.failover);

    const replicasForm = savedForm<ReplicasForm>(() => sectionProps.replicas?.form ?? { replicas: 1, selectedServerUuids: [] });
    const loadBalancerForm = savedForm<LoadBalancerForm>(() => sectionProps.loadBalancer?.form ?? { isStickySessionEnabled: false, stickySessionCookieName: '', stickySessionMaxAge: '' });
    let replicasErrors = $state<Record<string, string>>({});
    let loadBalancerErrors = $state<Record<string, string>>({});
    let savingReplicas = $state(false);
    let savingLoadBalancer = $state(false);

    const hasReplicas = $derived(Number(replicasForm.values.replicas) >= 2);
    const supportsStickySessions = $derived(!loadBalancer?.unsupportedServers.length);
    // Like Livewire, the text and the locked servers follow the saved selection, not the unsaved one.
    const savedSelection = $derived(replicasForm.saved.selectedServerUuids);
    const stoppingReplicas = $derived(Math.max(0, placements - (replicas?.saved ?? placements)));
    const progress = $derived([
        replicas && replicas.deploying > 0 ? (replicas.deploying === 1 ? '1 replica is deploying' : `${replicas.deploying} replicas are deploying`) : null,
        stoppingReplicas > 0 ? (stoppingReplicas === 1 ? '1 replica is stopping' : `${stoppingReplicas} replicas are stopping`) : null,
    ].filter(Boolean).join('. '));

    const linkClass = 'font-medium text-black underline-offset-2 hover:underline dark:text-fg';

    const stickySessionOptions: ListboxOption[] = [
        { value: 'false', label: 'Disabled', description: 'Each request goes to the next replica' },
        { value: 'true', label: 'Enabled', description: 'A cookie keeps a visitor on one replica' },
    ];
    const failoverOptions: ListboxOption[] = [
        { value: 'true', label: 'Automatic' },
        { value: 'false', label: 'Manual' },
    ];

    function offlineText(serverReplicas: number): string {
        if (placements > serverReplicas) {
            return 'Offline. The replicas on other servers keep serving.';
        }
        return serverReplicas > 1
            ? 'Offline. Change the replicas or the selection to run them on another server.'
            : 'Offline. Move the application to another server to recover it.';
    }

    async function saveReplicas(): Promise<void> {
        if (!replicas || savingReplicas) {
            return;
        }
        savingReplicas = true;
        const sent = $state.snapshot(replicasForm.values) as ReplicasForm;
        const result = await sectionRequest(replicas.url, sent, { reload: configurationChangedReload });
        savingReplicas = false;
        replicasErrors = result.errors;
        if (result.ok) {
            replicasForm.commit(sent);
        } else {
            // Livewire Show::saveReplicas() loads the saved values again after an error.
            replicasForm.reset();
        }
    }

    async function saveLoadBalancer(): Promise<void> {
        if (!loadBalancer || savingLoadBalancer) {
            return;
        }
        savingLoadBalancer = true;
        const sent = $state.snapshot(loadBalancerForm.values) as LoadBalancerForm;
        const result = await sectionRequest(loadBalancer.url, { ...sent, stickySessionMaxAge: String(sent.stickySessionMaxAge ?? '') }, { reload: configurationChangedReload });
        savingLoadBalancer = false;
        loadBalancerErrors = result.errors;
        if (result.ok) {
            loadBalancerForm.commit(sent);
        }
    }

    // svelte-ignore state_referenced_locally
    let failoverValue = $state(String(sectionProps.failover?.enabled ?? true));
    $effect.pre(() => {
        failoverValue = String(sectionProps.failover?.enabled ?? true);
    });

    async function saveFailover(): Promise<void> {
        if (failover) {
            await sectionRequest(failover.url, { enabled: failoverValue === 'true' }, { reload: configurationChangedReload });
        }
    }
</script>

<SettingsSection id="cluster-application-servers" title="Runs on"
    helper="The cluster that places this application, and the servers that run it.">
    <dl class="flex flex-col gap-2 text-sm">
        <div class="flex gap-4">
            <dt class="w-20 shrink-0 text-neutral-500 dark:text-fg-dim">Cluster</dt>
            <dd class="min-w-0 truncate">
                {#if sectionProps.cluster}
                    <AppLink href={sectionProps.cluster.href} class={linkClass}>{sectionProps.cluster.name}</AppLink>
                {:else}
                    <span class="text-neutral-500 dark:text-fg-dim">None</span>
                {/if}
            </dd>
        </div>
        <div class="flex gap-4">
            <dt class="w-20 shrink-0 text-neutral-500 dark:text-fg-dim">{servers.length > 1 ? 'Servers' : 'Server'}</dt>
            <dd class="flex min-w-0 flex-col gap-1">
                {#each servers as server (server.uuid)}
                    <div class="min-w-0">
                        <div class="truncate">
                            <AppLink href={server.href} class={linkClass}>{server.name}</AppLink>
                            {#if server.replicas > 1}
                                <span class="text-neutral-500 dark:text-fg-dim">· {server.replicas} replicas</span>
                            {/if}
                        </div>
                        {#if server.offline}
                            <p class="text-xs text-error">{offlineText(server.replicas)}</p>
                        {/if}
                    </div>
                {:else}
                    <span class="text-neutral-500 dark:text-fg-dim">No server runs this application.</span>
                {/each}
            </dd>
        </div>
    </dl>
</SettingsSection>

{#if replicas}
    <SettingsSection id="cluster-application-replicas" title="Replicas"
        helper="Coolify spreads the replicas over the servers first: a server runs a second replica only when each allowed server runs one. Traffic goes to every healthy replica. To keep a visitor on one replica, turn on sticky sessions under Load balancer. A deploy updates one replica at a time. Store sessions and uploads outside the application before you use more than 1 replica.">
        <form onsubmit={(event) => { event.preventDefault(); void saveReplicas(); }} class="flex flex-col gap-4">
            {#if canUpdate}
                <UnsavedBar dirty={replicasForm.dirty} saving={savingReplicas} onsave={() => void saveReplicas()} onreset={replicasForm.reset} />
            {/if}
            <div class="w-full sm:w-1/2">
                <Input id="replicas" type="number" min="1" max={replicas.max} label="Replicas"
                    disabled={!canUpdate || replicas.blockedReason !== null}
                    helper={replicas.isStackService
                        ? 'The deploy.replicas of the Compose file sets it. A value that you save here stays until the file changes deploy.replicas. A new replica goes to the server with the fewest replicas, the least loaded one on a tie.'
                        : 'A new replica goes to the server with the fewest replicas, the least loaded one on a tie, and deploys the current version without a build. A removed replica stops after its open requests end.'}
                    bind:value={replicasForm.values.replicas} dirty={replicasForm.isDirty('replicas')} error={replicasErrors.replicas} />
            </div>
            {#if replicas.serverOptions.length > 0}
                <fieldset class="flex flex-col gap-3">
                    <div class="flex flex-col gap-1">
                        <!-- svelte-ignore node_invalid_placement_ssr -->
                        <legend class="text-sm font-medium text-black dark:text-fg">Servers for the replicas</legend>
                        <p class="text-xs text-neutral-500 dark:text-fg-dim">
                            {#if savedSelection.length === 0}
                                No server selected: Coolify uses any server of the cluster.
                            {:else}
                                {savedSelection.length} of {replicas.serverOptions.length} selected: scaling and moves use only these servers.
                            {/if}
                            One server can run more than one replica.
                        </p>
                    </div>
                    <div class="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
                        {#each replicas.serverOptions as option (option.uuid)}
                            {@const optionDisabled = !canUpdate || (option.disabled && !savedSelection.includes(option.uuid))}
                            <label for="replicaServer-{option.uuid}"
                                class={[
                                    'flex items-center gap-3 rounded-lg border border-neutral-200 bg-white p-3 transition-colors has-[:checked]:border-coollabs/40 has-[:checked]:bg-coollabs/[0.06] dark:border-white/[0.08] dark:bg-white/[0.03] dark:has-[:checked]:border-warning/40 dark:has-[:checked]:bg-warning/[0.07]',
                                    optionDisabled ? 'cursor-not-allowed opacity-55' : 'cursor-pointer hover:bg-neutral-50 dark:hover:bg-white/[0.05]',
                                ]}>
                                <input type="checkbox" id="replicaServer-{option.uuid}" bind:group={replicasForm.values.selectedServerUuids}
                                    value={option.uuid} disabled={optionDisabled}
                                    class="size-4 shrink-0 rounded border-neutral-300 text-coollabs focus:ring-0 focus-visible:ring-2 focus-visible:ring-coollabs dark:border-white/20 dark:bg-transparent dark:text-warning dark:focus-visible:ring-warning">
                                <div class="flex size-8 shrink-0 items-center justify-center rounded-md bg-neutral-100 text-neutral-500 ring-1 ring-neutral-200 dark:bg-white/[0.05] dark:text-fg-dim dark:ring-white/[0.07]">
                                    <Reicon name="servers" class="size-4" />
                                </div>
                                <span class="min-w-0 grow">
                                    <span class="flex items-center gap-2">
                                        <strong class="truncate text-[13px] font-semibold text-black dark:text-fg">{option.name}</strong>
                                        {#if option.offline}
                                            <span class="shrink-0 text-[11px] font-medium text-error">Offline</span>
                                        {/if}
                                    </span>
                                    <span class="block truncate text-xs text-neutral-500 dark:text-fg-dim">
                                        {option.description || (option.replicas === 0 ? 'No replica' : option.replicas === 1 ? '1 replica' : `${option.replicas} replicas`)}
                                    </span>
                                </span>
                            </label>
                        {/each}
                    </div>
                    {#if replicasErrors.selectedServerUuids}
                        <p class="text-xs text-error">{replicasErrors.selectedServerUuids}</p>
                    {/if}
                </fieldset>
            {/if}
        </form>
        {#if replicas.blockedReason !== null}
            <p class="mt-3 text-sm text-neutral-500 dark:text-fg-dim">{replicas.blockedReason}</p>
        {:else if progress !== ''}
            <div class="mt-3 flex items-center gap-2 text-sm text-neutral-600 dark:text-fg-dim" role="status">
                <Loading compact />
                <span>{progress}.</span>
            </div>
        {:else if placements !== replicas.saved}
            <!-- More placements than replicas is `progress` (stopping). -->
            <p class="mt-3 text-sm text-warning">{placements} {placements === 1 ? 'replica runs' : 'replicas run'}, {replicas.saved} {replicas.saved === 1 ? 'is' : 'are'} set.
                No server can run another one now.
            </p>
        {/if}
    </SettingsSection>
{/if}

{#if loadBalancer}
    <SettingsSection id="cluster-application-load-balancer" title="Load balancer"
        helper="How the ingress servers share the requests between the replicas. Ingress servers apply a change without a redeploy.">
        <form onsubmit={(event) => { event.preventDefault(); void saveLoadBalancer(); }} class="flex flex-col gap-4">
            {#if canUpdate}
                <UnsavedBar dirty={loadBalancerForm.dirty} saving={savingLoadBalancer} onsave={() => void saveLoadBalancer()} onreset={loadBalancerForm.reset} />
            {/if}
            {#if !supportsStickySessions}
                <Callout type="warning" title="Upgrade Sentinel to use sticky sessions">
                    Sticky sessions need Sentinel with ingress.sticky_sessions.v1 on every server of the cluster. Upgrade
                    Sentinel on {loadBalancer.unsupportedServers.join(', ')}. Until then, ingress sends the requests
                    to the replicas in turn.
                </Callout>
            {:else if !hasReplicas}
                <Callout type="info" title="Load balancer needs replicas">
                    Set more than one replica to keep each visitor on one replica.
                </Callout>
            {/if}
            <fieldset disabled={!supportsStickySessions || !hasReplicas} class="flex min-w-0 flex-col gap-4">
                <div class="grid gap-4 lg:grid-cols-2">
                    <Listbox id="isStickySessionEnabled" label="Sticky sessions" options={stickySessionOptions}
                        helper="Ingress sets a cookie, so that the requests of one visitor go to the same replica. Use it when a replica keeps sessions, uploads, or WebSocket state in its memory. When the replica of a visitor stops, the visitor goes to another one."
                        disabled={!canUpdate || !supportsStickySessions} error={loadBalancerErrors.isStickySessionEnabled}
                        bind:value={() => String(loadBalancerForm.values.isStickySessionEnabled), (value) => (loadBalancerForm.values.isStickySessionEnabled = value === 'true')} />
                </div>
                {#if loadBalancerForm.values.isStickySessionEnabled}
                    <div class="grid gap-4 lg:grid-cols-2">
                        <Input id="stickySessionCookieName" label="Cookie name" placeholder="Generated when you save"
                            helper="Lowercase letters, digits, - and _, starting with a letter. Empty generates a random name."
                            disabled={!canUpdate} bind:value={loadBalancerForm.values.stickySessionCookieName}
                            dirty={loadBalancerForm.isDirty('stickySessionCookieName')} error={loadBalancerErrors.stickySessionCookieName} />
                        <Input id="stickySessionMaxAge" type="number" min={loadBalancer.minMaxAge} max={loadBalancer.maxMaxAge}
                            label="Max age (seconds)" placeholder="Until the browser closes"
                            helper="How long the browser keeps the cookie. Empty keeps it until the browser closes."
                            disabled={!canUpdate} bind:value={loadBalancerForm.values.stickySessionMaxAge}
                            dirty={loadBalancerForm.isDirty('stickySessionMaxAge')} error={loadBalancerErrors.stickySessionMaxAge} />
                    </div>
                {/if}
            </fieldset>
        </form>
    </SettingsSection>
{/if}

{#if failover?.isStackService}
    <SettingsSection id="cluster-application-failover" title="Failover"
        helper="What Coolify does when the server of this service goes offline.">
        <p class="text-sm text-neutral-500 dark:text-fg-dim">This service uses the Failover setting of its stack.</p>
    </SettingsSection>
{:else if failover}
    <SettingsSection id="cluster-application-failover" title="Failover"
        helper="What Coolify does when the server of this application goes offline.">
        <div class="flex flex-col gap-3">
            <div class="w-full sm:w-1/2">
                <Listbox id="isFailoverEnabled" label="Automatic failover" options={failoverOptions} disabled={!canUpdate}
                    helper="When the server stays offline for the failover delay of the cluster and no other server reaches it, Coolify moves this application to another server. Choose Manual for a worker that must never run two times, such as a queue consumer or a bot with one connection: if only the connection to Coolify is down, the old copy can still run until the server comes back."
                    bind:value={() => failoverValue, (value) => (failoverValue = String(value))} onchange={saveFailover} />
            </div>
            {#if failover.hasVolumeData}
                <p class="text-sm text-warning">This application has volume data, so Coolify does not move it away from an offline
                    server. It runs again when the server comes back.</p>
            {/if}
        </div>
    </SettingsSection>
{/if}

<script lang="ts">
    // livewire/project/cluster-application/partials/ports.blade.php (Sections\ClusterPortsSection): the published ports
    // of a cluster application or cluster database, and its outbound traffic.
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxOption } from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import { configurationChangedReload, sectionRequest, type SectionResource } from '../section';

    type Port = { uuid: string; label: string; protocol: string; hostPort: number; containerPort: number; sources: string[] };

    let { resource, sectionProps }: {
        resource: SectionResource;
        sectionProps: {
            label: 'application' | 'database';
            supported: boolean;
            ports: Port[];
            servers: { name: string; ip: string; runsApplication: boolean }[];
            outbound: { enabled: boolean; blockingSupported: boolean } | null;
            urls: { publish: string; remove: string; outbound: string };
        };
    } = $props();

    const label = $derived(sectionProps.label);
    const ports = $derived(sectionProps.ports);
    const outbound = $derived(sectionProps.outbound);
    const gridClass = 'grid-cols-[minmax(0,10rem)_minmax(0,8rem)_minmax(0,1fr)_5rem]';
    const serverGridClass = 'grid-cols-[minmax(0,1fr)_minmax(0,10rem)_minmax(0,12rem)]';

    const protocolOptions: ListboxOption[] = [
        { value: 'tcp', label: 'TCP' },
        { value: 'udp', label: 'UDP' },
    ];
    const outboundOptions: ListboxOption[] = [
        { value: 'true', label: 'Allowed' },
        { value: 'false', label: 'Blocked' },
    ];

    const emptyPort = (): { protocol: string; containerPort: string | number | null; hostPort: string | number | null; sources: string } =>
        ({ protocol: 'tcp', containerPort: '', hostPort: '', sources: '' });
    let newPort = $state(emptyPort());
    let errors = $state<Record<string, string>>({});
    let publishing = $state(false);
    let publishOpen = $state(false);

    async function publish(): Promise<void> {
        publishing = true;
        const result = await sectionRequest(sectionProps.urls.publish, {
            newPortProtocol: newPort.protocol,
            newPortContainerPort: String(newPort.containerPort ?? ''),
            newPortHostPort: String(newPort.hostPort ?? ''),
            newPortSources: newPort.sources,
        }, { reload: configurationChangedReload });
        publishing = false;
        errors = result.errors;
        if (result.ok) {
            newPort = emptyPort();
            publishOpen = false;
        }
    }

    async function remove(uuid: string): Promise<true> {
        await sectionRequest(sectionProps.urls.remove, { uuid }, { reload: configurationChangedReload });

        return true;
    }

    // svelte-ignore state_referenced_locally
    let outboundValue = $state(String(sectionProps.outbound?.enabled ?? true));
    const resetOutbound = (): void => {
        outboundValue = String(sectionProps.outbound?.enabled ?? true);
    };
    $effect.pre(resetOutbound);

    async function saveOutbound(): Promise<void> {
        const result = await sectionRequest<{ failed?: boolean }>(sectionProps.urls.outbound, { enabled: outboundValue === 'true' }, { reload: configurationChangedReload });
        if (!result.ok || result.body?.failed) {
            resetOutbound();
        }
    }
</script>

{#snippet portsHelper()}
    Opens a TCP or UDP port of this {label} on every server of the cluster, without a redeploy. HTTP domains do not need a published port.<br><br><span class="font-bold dark:text-warning">An empty source list opens the port to everyone who can reach a server IP of the cluster.</span><br><br>A connection to a server that does not run the {label} goes over the cluster network, and the {label} sees the address of that server, not the address of the client. Point DNS at a server that runs it when the client address matters.
{/snippet}

{#snippet publishButton()}
    <button type="button" class="button button-highlighted">
        <Reicon name="plus" class="size-3.5" />
        Publish port
    </button>
{/snippet}

<div class="flex flex-col gap-6">
    {#if !sectionProps.supported}
        <Callout type="warning" title="Not every server can publish ports yet">
            Publishing ports needs the latest Sentinel on every server of the cluster. A server with an older
            Sentinel keeps the ports closed until it is upgraded.
        </Callout>
    {/if}

    <SettingsSection id="cluster-application-published-ports" title="Published ports" flush={ports.length > 0} helper={portsHelper}>
        {#snippet actions()}
            {#if resource.canUpdate}
                <ModalInput title="Publish port" closeOutside={false} content={publishButton} bind:open={publishOpen}>
                    <form onsubmit={(event) => { event.preventDefault(); void publish(); }} class="application-settings-form flex flex-col gap-4">
                        <div class="grid grid-cols-1 gap-4 sm:grid-cols-3">
                            <Listbox id="cluster-application-port-protocol" label="Protocol" portal options={protocolOptions}
                                bind:value={() => newPort.protocol, (value) => (newPort.protocol = String(value))} error={errors.newPortProtocol} />
                            <Input id="newPortContainerPort" type="number" label="Container port" placeholder="5432" required
                                helper="The port that the container listens on." bind:value={newPort.containerPort}
                                dirty={String(newPort.containerPort ?? '') !== ''} error={errors.newPortContainerPort} />
                            <Input id="newPortHostPort" type="number" label="Server port" placeholder="Container port"
                                helper="The port on the servers of the cluster. Empty uses the container port." bind:value={newPort.hostPort}
                                dirty={String(newPort.hostPort ?? '') !== ''} error={errors.newPortHostPort} />
                        </div>
                        <Textarea id="newPortSources" label="Allowed sources" rows={3} monospace
                            placeholder="203.0.113.10 198.51.100.0/24"
                            helper="One IPv4 address or CIDR on each line, at most 64. Empty allows every source."
                            bind:value={newPort.sources} dirty={newPort.sources !== ''} error={errors.newPortSources} />
                        <div class="flex justify-end pt-2">
                            <Button type="submit" isHighlighted loading={publishing}>Publish</Button>
                        </div>
                    </form>
                </ModalInput>
            {/if}
        {/snippet}

        {#if ports.length > 0}
            <div class="data-table-header {gridClass}">
                <span>Server port</span>
                <span>Container port</span>
                <span>Allowed sources</span>
                <span class="text-right">Actions</span>
            </div>
            <div class="data-table w-full">
                {#each ports as port (port.uuid)}
                    <div class="env-table-item">
                        <div class="data-table-row {gridClass} py-2!">
                            <span class="min-w-0 truncate font-mono text-[12px]">{port.protocol} {port.hostPort}</span>
                            <span class="min-w-0 truncate font-mono text-[12px]">→ {port.containerPort}</span>
                            <span class="min-w-0 truncate text-[12px]" title={port.sources.join(', ')}>
                                {#if port.sources.length === 0}
                                    <span class="text-warning">Everyone</span>
                                {:else}
                                    <span class="font-mono">{port.sources.join(', ')}</span>
                                {/if}
                            </span>
                            <div class="flex items-center justify-end gap-1">
                                {#if resource.canUpdate}
                                    <ModalConfirmation class="!w-auto shrink-0" title="Remove published port?" buttonTitle="Remove" isErrorButton
                                        actions={[`Port ${port.label} is closed on every server of the cluster.`]}
                                        confirmWithPassword={false} confirmWithText={false} step2ButtonText="Remove port"
                                        onsubmit={() => remove(port.uuid)}>
                                        {#snippet trigger()}
                                            <button type="button"
                                                class="icon-button shrink-0 text-red-500 hover:text-red-600 dark:text-red-400 dark:hover:text-red-300"
                                                title="Remove port" aria-label="Remove port {port.label}">
                                                <Reicon name="trash" class="size-3.5" />
                                            </button>
                                        {/snippet}
                                    </ModalConfirmation>
                                {/if}
                            </div>
                        </div>
                    </div>
                {/each}
            </div>
        {:else}
            <Empty size="sm" title="No published ports" iconName="network"
                description="Publish a port to connect to this {label} from outside the cluster." />
        {/if}
    </SettingsSection>

    {#if ports.length > 0 && sectionProps.servers.length > 0}
        <SettingsSection id="cluster-application-published-port-servers" title="Server addresses" flush
            helper="Every server of the cluster serves the published ports on its address.">
            <div class="data-table-header {serverGridClass}">
                <span>Server</span>
                <span>Address</span>
                <span>Client address</span>
            </div>
            <div class="data-table w-full">
                {#each sectionProps.servers as server (server.ip)}
                    <div class="data-table-row {serverGridClass} py-2!">
                        <span class="min-w-0 truncate text-[13px]">{server.name}</span>
                        <span class="min-w-0 truncate font-mono text-[12px]">{server.ip}</span>
                        <span class="min-w-0 truncate text-[12px] text-neutral-500 dark:text-fg-dim">
                            {server.runsApplication ? 'Kept' : 'Shows the address of this server'}
                        </span>
                    </div>
                {/each}
            </div>
        </SettingsSection>
    {/if}

    {#if outbound}
        <SettingsSection id="cluster-application-outbound" title="Outbound traffic"
            helper="Whether the containers can open connections outside the cluster: the internet, your LAN, and the server addresses. Connections to other applications of the cluster follow the traffic map. DNS and replies to incoming connections always work. Previews use this setting. The cluster firewall applies a change without a redeploy.">
            <div class="grid w-full gap-4 sm:grid-cols-2">
                <Listbox id="isOutboundEnabled" label="Outbound connections" options={outboundOptions}
                    disabled={!resource.canUpdate || (!outbound.blockingSupported && outbound.enabled)}
                    helper={outbound.blockingSupported ? null : 'Blocking outbound traffic needs the latest Sentinel on every server of the cluster.'}
                    bind:value={() => outboundValue, (value) => (outboundValue = String(value))} onchange={saveOutbound} />
            </div>
        </SettingsSection>
    {/if}
</div>

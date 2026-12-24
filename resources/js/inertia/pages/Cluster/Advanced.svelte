<script lang="ts">
    // livewire/node-cluster/sections/advanced.blade.php.
    import ClusterLayout from '@/components/cluster/ClusterLayout.svelte';
    import { SettingsForm, settingsFields, type ClusterFormField, type ClusterFormValues } from '@/components/cluster/SettingsForm.svelte';
    import type { ClusterPageProps } from '@/components/cluster/types';
    import { sectionRequest } from '@/components/resource/section';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxOption } from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';

    let { clusterLayout, canUpdate, actionUrl, form: savedForm, data }: ClusterPageProps & {
        form: ClusterFormValues;
        data: {
            networkActivated: boolean;
            cidrLocked: boolean;
            /** Null while automatic failover is not released. */
            failover: { offlineAfter: string; offlineAfterSeconds: number; startsAfter: string } | null;
            imageStorageLabel: string;
            registryCredentialOptions: ListboxOption[];
            httpsKey: { isRotating: boolean; canRotate: boolean; summary: string } | null;
            canRepairNetwork: boolean;
            operations: { uuid: string; title: string; status: string; statusType: StatusBadgeType; detail: string }[];
        };
    } = $props();

    const form = new SettingsForm(() => savedForm, () => actionUrl);

    const networkFields: ClusterFormField[] = ['cidr', 'wireguardInterface', 'wireguardPort'];
    const pressureFields: ClusterFormField[] = ['cpuPressureThreshold', 'memoryPressureThreshold', 'diskPressureThreshold', 'resourceStaleAfterMinutes'];
    const failoverFields: ClusterFormField[] = ['failoverDelaySeconds', 'isFailoverPaused'];
    const imageStorageFields: ClusterFormField[] = ['imageStorage', 'imageRepository', 'imageRegistryCredentialUuid'];
    const saveSettings = () => form.save('settings', settingsFields);
    const savePressurePolicy = () => form.save('pressure-policy', pressureFields);
    const saveFailover = () => form.save('failover', failoverFields);
    const saveImageStorage = () => form.save('image-storage', imageStorageFields);

    const cidrHelper = $derived(data.networkActivated ? 'The network is active, so the CIDR is locked.' : data.cidrLocked ? 'Remove all servers to change the CIDR.' : null);

    const storageOptions: ListboxOption[] = [
        { value: 'local', label: 'On the servers (recommended)', description: 'No setup. Each server copies an image from the server that has it, and only the missing layers move. An image is not available while the only server that has it is offline.' },
        { value: 'external', label: 'External registry', description: 'A registry of your team, for example GHCR, Docker Hub, or Harbor. It stays available when a server is offline.' },
    ];

    function submit(save: () => void): (event: SubmitEvent) => void {
        return (event) => {
            event.preventDefault();
            save();
        };
    }

    async function run(action: string): Promise<true> {
        await sectionRequest(`${actionUrl}/${action}`, {}, { reload: ['data', 'clusterLayout'] });
        return true;
    }
</script>

{#snippet rotatingBadge()}
    <StatusBadge status="Rotating" type="warning" />
{/snippet}

{#snippet rotateAction()}
    <ModalConfirmation title="Rotate the HTTPS key?" buttonTitle="Rotate key"
        actions={[
            'Coolify creates a new cluster key and sends the new key and the old key to every ingress server.',
            'The certificate issuer encrypts every certificate key and the ACME account again with the new key.',
            'The issuer then orders a new certificate for each domain, at most 5 each minute.',
            'When the issuer is done, ingress servers get only the new key.',
        ]}
        confirmWithText={false} confirmWithPassword={false}
        warningMessage="An ingress server that is offline during the rotation cannot serve HTTPS until it is online again and gets the new key."
        step2ButtonText="Rotate key" onsubmit={() => run('ingress-tls-key/rotate')} />
{/snippet}

{#snippet networkBadge()}
    <StatusBadge status={clusterLayout.network.label} type={clusterLayout.network.type} />
{/snippet}

{#snippet repairAction()}
    <ModalConfirmation title="Repair cluster network over SSH?" buttonTitle="Repair network over SSH"
        actions={[
            'Use this only when a network change cut the servers off from Coolify, so a normal sync cannot reach them.',
            'On each server, Coolify connects over SSH and restores the last WireGuard configuration and cluster firewall rules that worked.',
            'Only the Coolify cluster firewall table changes. Other firewall rules on the server stay as they are.',
            'Corrosion, the internal DNS, and Sentinel restart.',
            'Then run Sync network to apply the current settings again.',
        ]}
        confirmWithText={false} confirmWithPassword={false}
        warningMessage="The private network between the servers stops briefly. Firewall rules that you changed after the last successful sync are missing until the next sync."
        step2ButtonText="Repair network" onsubmit={() => run('network/repair')} />
{/snippet}

<ClusterLayout {clusterLayout} activeMenu="advanced">
    <SettingsSection id="node-cluster-private-network-section" title="Private network"
        helper="The private CIDR can change only while the cluster has no servers. The network settings are locked after activation.">
        <form onsubmit={submit(saveSettings)} class="flex flex-col gap-4">
            {#if canUpdate}
                <UnsavedBar dirty={form.isDirty(...networkFields)} saving={form.saving} onsave={saveSettings} />
            {/if}
            <div class="grid grid-cols-1 gap-4 md:grid-cols-3">
                <Input id="cidr" label="Private CIDR" required disabled={!canUpdate || data.cidrLocked} helper={cidrHelper}
                    bind:value={form.values.cidr} dirty={form.isDirty('cidr')} error={form.errors.cidr} />
                <Input id="wireguardInterface" label="WireGuard interface" required disabled={!canUpdate || data.networkActivated}
                    bind:value={form.values.wireguardInterface} dirty={form.isDirty('wireguardInterface')} error={form.errors.wireguardInterface} />
                <Input id="wireguardPort" type="number" min="1" max="65535" label="UDP port" required disabled={!canUpdate || data.networkActivated}
                    bind:value={form.values.wireguardPort} dirty={form.isDirty('wireguardPort')} error={form.errors.wireguardPort} />
            </div>
        </form>
    </SettingsSection>

    <SettingsSection id="node-cluster-deployment-limits-section" title="Deployment limits"
        helper="Block new deployments when a selected server is unavailable, its resource data is stale, or usage reaches a limit. A value of 100 blocks only when that resource is fully used. Running applications are not stopped.">
        <form onsubmit={submit(savePressurePolicy)} class="flex flex-col gap-4">
            {#if canUpdate}
                <UnsavedBar dirty={form.isDirty(...pressureFields)} saving={form.saving} onsave={savePressurePolicy} />
            {/if}
            <div class="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4">
                <Input id="cpuPressureThreshold" type="number" min="1" max="100" label="CPU limit (%)" required disabled={!canUpdate}
                    bind:value={form.values.cpuPressureThreshold} dirty={form.isDirty('cpuPressureThreshold')} error={form.errors.cpuPressureThreshold} />
                <Input id="memoryPressureThreshold" type="number" min="1" max="100" label="Memory limit (%)" required disabled={!canUpdate}
                    bind:value={form.values.memoryPressureThreshold} dirty={form.isDirty('memoryPressureThreshold')} error={form.errors.memoryPressureThreshold} />
                <Input id="diskPressureThreshold" type="number" min="1" max="100" label="Disk limit (%)" required disabled={!canUpdate}
                    bind:value={form.values.diskPressureThreshold} dirty={form.isDirty('diskPressureThreshold')} error={form.errors.diskPressureThreshold} />
                <Input id="resourceStaleAfterMinutes" type="number" min="1" max="60" label="Data max age (minutes)" required disabled={!canUpdate}
                    bind:value={form.values.resourceStaleAfterMinutes} dirty={form.isDirty('resourceStaleAfterMinutes')} error={form.errors.resourceStaleAfterMinutes} />
            </div>
        </form>
    </SettingsSection>

    {#if data.failover}
        <SettingsSection id="node-cluster-failover-section" title="Automatic failover"
            helper="When a server stays offline, Coolify moves its applications and stack services without volume data to other servers. A server counts as offline about {data.failover.offlineAfter} after it stops reporting, and Coolify sends the unreachable notification. Then it waits the delay below. It does not move anything while another server still reaches the offline server. Databases and applications with volume data stay until the server comes back.">
            <form onsubmit={submit(saveFailover)} class="flex flex-col gap-4">
                {#if canUpdate}
                    <UnsavedBar dirty={form.isDirty(...failoverFields)} saving={form.saving} onsave={saveFailover} />
                {/if}
                <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
                    <Input id="failoverDelaySeconds" type="number" min="0" max="86400" label="Failover delay (seconds)" required disabled={!canUpdate}
                        helper="Failover starts about {data.failover.startsAfter} after a server stops reporting: {data.failover.offlineAfterSeconds} seconds until it counts as offline, plus this delay. 0 to 86400."
                        bind:value={form.values.failoverDelaySeconds} dirty={form.isDirty('failoverDelaySeconds')} error={form.errors.failoverDelaySeconds} />
                    <Listbox id="isFailoverPaused" label="Status" disabled={!canUpdate}
                        helper="Pause it for planned work, such as a reboot of several servers. Sentinel upgrades need no pause."
                        options={[{ value: 'false', label: 'On' }, { value: 'true', label: 'Paused' }]}
                        bind:value={() => String(form.values.isFailoverPaused), (value) => (form.values.isFailoverPaused = value === 'true')}
                        error={form.errors.isFailoverPaused} />
                </div>
            </form>
        </SettingsSection>
    {/if}

    <SettingsSection id="node-cluster-image-storage-section" title="Image storage"
        helper="Where the images of Git applications are stored. By default they stay on the servers: each server copies an image from the server that has it.">
        <form onsubmit={submit(saveImageStorage)} class="flex flex-col gap-4">
            {#if canUpdate}
                <UnsavedBar dirty={form.isDirty(...imageStorageFields)} saving={form.saving} onsave={saveImageStorage} />
            {/if}
            <p class="text-sm text-neutral-600 dark:text-fg-dim">
                Now: <span class="font-medium text-black dark:text-fg">{data.imageStorageLabel}</span>
            </p>
            <Listbox id="imageStorage" label="Storage" required disabled={!canUpdate} options={storageOptions}
                bind:value={form.values.imageStorage} error={form.errors.imageStorage} />
            <div style={form.values.imageStorage === 'external' ? undefined : 'display: none;'} class="grid gap-4 lg:grid-cols-2">
                <Input id="imageRepository" label="Repository" placeholder="ghcr.io/your-org/coolify-builds" disabled={!canUpdate}
                    helper="One repository for every application of the cluster. Each build gets the tag <application>-<build>. Coolify does not delete old tags."
                    bind:value={form.values.imageRepository} dirty={form.isDirty('imageRepository')} error={form.errors.imageRepository} />
                <Listbox id="imageRegistryCredentialUuid" label="Registry credential" disabled={!canUpdate} options={data.registryCredentialOptions}
                    helper="The login that pushes and pulls. It needs write access to the repository. Add one in Keys & Tokens, Registry Credentials."
                    bind:value={form.values.imageRegistryCredentialUuid} error={form.errors.imageRegistryCredentialUuid} />
            </div>
        </form>
    </SettingsSection>

    {#if data.httpsKey}
        <SettingsSection id="node-cluster-https-key-section" title="HTTPS key"
            helper="The cluster key encrypts the private keys of the certificates and the ACME account. Only ingress servers get it. Rotate it after an ingress server was compromised, or after you removed the ingress role from a server that you do not trust."
            badges={data.httpsKey.isRotating ? rotatingBadge : undefined} actions={data.httpsKey.canRotate ? rotateAction : undefined}>
            <p class="text-sm text-neutral-600 dark:text-fg-dim">{data.httpsKey.summary}</p>
        </SettingsSection>
    {/if}

    <SettingsSection id="node-cluster-troubleshooting-section" title="Troubleshooting" flush
        helper="Recent network operations of this cluster. A repair over SSH shows here only when the network is degraded or failed, or a server cannot reach Coolify."
        badges={clusterLayout.network.hasStatus ? networkBadge : undefined} actions={data.canRepairNetwork ? repairAction : undefined}>
        <div class="border-b border-neutral-200 px-4 py-2.5 text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:text-fg-faint">Recent operations</div>
        {#each data.operations as operation (operation.uuid)}
            <div class="flex min-h-12 items-center justify-between gap-3 border-b border-neutral-200 px-4 py-2 last:border-b-0 dark:border-white/[0.07]">
                <div class="min-w-0">
                    <p class="truncate text-[13px] font-medium text-black dark:text-fg">{operation.title}</p>
                    <p class="truncate text-[11px] text-neutral-500 dark:text-fg-dim">{operation.detail}</p>
                </div>
                <StatusBadge status={operation.status} type={operation.statusType} />
            </div>
        {:else}
            <p class="px-4 py-3 text-[13px] text-neutral-500 dark:text-fg-dim">No operations yet.</p>
        {/each}
    </SettingsSection>
</ClusterLayout>

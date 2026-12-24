<script lang="ts">
    // livewire/node-cluster/sections/general.blade.php.
    import ClusterLayout from '@/components/cluster/ClusterLayout.svelte';
    import { SettingsForm, settingsFields, type ClusterFormValues } from '@/components/cluster/SettingsForm.svelte';
    import type { ClusterPageProps } from '@/components/cluster/types';
    import { sectionRequest } from '@/components/resource/section';
    import Button from '@/components/ui/Button.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';

    let { clusterLayout, canUpdate, actionUrl, form: savedForm, data }: ClusterPageProps & {
        form: ClusterFormValues;
        data: { overview: { label: string; value: string }[] };
    } = $props();

    const form = new SettingsForm(() => savedForm, () => actionUrl);
    const save = () => form.save('settings', settingsFields);
    let syncing = $state(false);

    async function syncNetwork(): Promise<void> {
        syncing = true;
        await sectionRequest(`${actionUrl}/network/reconcile`, {}, { reload: ['data', 'clusterLayout'] });
        syncing = false;
    }
</script>

{#snippet syncAction()}
    <Button onclick={syncNetwork} loading={syncing}>
        <Reicon name="refresh" class="size-3.5" />
        Sync network
    </Button>
{/snippet}

<ClusterLayout {clusterLayout} activeMenu="general">
    <SettingsSection id="node-cluster-overview-section" title="Overview" helper="Private network state of the servers in this cluster."
        actions={canUpdate ? syncAction : undefined}>
        <dl class="grid gap-x-6 gap-y-5 sm:grid-cols-2 lg:grid-cols-4">
            <div>
                <dt class="text-xs font-medium text-neutral-500 dark:text-fg-dim">Status</dt>
                <dd class="mt-1">
                    {#if clusterLayout.network.hasStatus}
                        <StatusBadge status={clusterLayout.network.label} type={clusterLayout.network.type} />
                    {:else}
                        <span class="text-sm text-neutral-500 dark:text-fg-dim">No servers yet</span>
                    {/if}
                </dd>
            </div>
            {#each data.overview as detail (detail.label)}
                <div>
                    <dt class="text-xs font-medium text-neutral-500 dark:text-fg-dim">{detail.label}</dt>
                    <dd class="mt-1 text-sm font-medium text-neutral-950 dark:text-fg">{detail.value}</dd>
                </div>
            {/each}
        </dl>
    </SettingsSection>

    <form onsubmit={(event) => { event.preventDefault(); save(); }} class="flex flex-col gap-6">
        {#if canUpdate}
            <UnsavedBar dirty={form.isDirty('name', 'description')} saving={form.saving} onsave={save} />
        {/if}

        <SettingsSection id="node-cluster-general-section" title="General">
            <div class="grid grid-cols-1 gap-4 md:grid-cols-2">
                <Input id="name" label="Name" required disabled={!canUpdate} bind:value={form.values.name} dirty={form.isDirty('name')} error={form.errors.name} />
                <Input id="description" label="Description" disabled={!canUpdate} bind:value={form.values.description} dirty={form.isDirty('description')} error={form.errors.description} />
            </div>
        </SettingsSection>
    </form>
</ClusterLayout>

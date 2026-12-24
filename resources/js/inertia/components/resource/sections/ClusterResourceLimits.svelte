<script lang="ts">
    // livewire/project/cluster-application/partials/resource-limits.blade.php (Sections\ClusterResourceLimitsSection):
    // the CPU and memory limits and reservations of a cluster application or cluster database.
    import Input from '@/components/ui/Input.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { savedForm } from '../savedForm.svelte';
    import { configurationChangedReload, sectionRequest, type SectionResource } from '../section';

    type LimitsForm = Record<'cpuLimit' | 'cpuReservation' | 'memoryLimitMb' | 'memoryReservationMb', string | number | null>;

    let { resource, sectionProps }: {
        resource: SectionResource;
        sectionProps: { form: LimitsForm; url: string };
    } = $props();

    const form = savedForm<LimitsForm>(() => sectionProps.form);
    const disabled = $derived(!resource.canUpdate);
    const helper = 'Optional runtime limit and scheduling reservation. Empty values mean unlimited. Redeploy to apply changes.';
    let errors = $state<Record<string, string>>({});
    let saving = $state(false);

    async function save(): Promise<void> {
        if (saving) {
            return;
        }
        saving = true;
        const sent = $state.snapshot(form.values) as LimitsForm;
        const result = await sectionRequest(sectionProps.url, sent, { reload: configurationChangedReload });
        saving = false;
        errors = result.errors;
        if (result.ok) {
            form.commit(sent);
        }
    }
</script>

<form onsubmit={(event) => { event.preventDefault(); void save(); }} class="flex flex-col gap-6">
    {#if resource.canUpdate}
        <UnsavedBar dirty={form.dirty} {saving} onsave={() => void save()} onreset={form.reset} />
    {/if}

    <SettingsSection id="cluster-application-cpu-limits" title="CPU" {helper}>
        <div class="grid gap-4 sm:grid-cols-2">
            <Input id="cpuLimit" type="number" min="0.01" max="1024" step="0.01" label="CPU limit (cores)" {disabled}
                helper="The most CPU the application can use, for example 0.5 for half a core."
                bind:value={form.values.cpuLimit} dirty={form.isDirty('cpuLimit')} error={errors.cpuLimit} />
            <Input id="cpuReservation" type="number" min="0.01" max="1024" step="0.01" label="CPU reservation (cores)" {disabled}
                helper="Cores that Coolify keeps free for this application when it picks a server. When the server is busy, an application with more reserved cores also gets a bigger share of the CPU."
                bind:value={form.values.cpuReservation} dirty={form.isDirty('cpuReservation')} error={errors.cpuReservation} />
        </div>
    </SettingsSection>

    <SettingsSection id="cluster-application-memory-limits" title="Memory" {helper}>
        <div class="grid gap-4 sm:grid-cols-2">
            <Input id="memoryReservationMb" type="number" min="4" max="1048576" label="Memory reservation (MiB)" {disabled}
                helper="Capacity reserved for placement and soft runtime memory pressure."
                bind:value={form.values.memoryReservationMb} dirty={form.isDirty('memoryReservationMb')} error={errors.memoryReservationMb} />
            <Input id="memoryLimitMb" type="number" min="4" max="1048576" label="Memory limit (MiB)" {disabled}
                helper="Maximum memory available to the container."
                bind:value={form.values.memoryLimitMb} dirty={form.isDirty('memoryLimitMb')} error={errors.memoryLimitMb} />
        </div>
    </SettingsSection>
</form>

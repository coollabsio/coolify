<script lang="ts">
    // livewire/project/shared/resource-limits.blade.php (Sections\ResourceLimitsSection): the CPU and memory limits
    // of an application or database.
    import { router } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import Input from '@/components/ui/Input.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { sectionRequest, type SectionResource } from '../section';

    type LimitsForm = {
        limitsCpus: string | null;
        limitsCpuset: string | null;
        limitsCpuShares: string | number | null;
        limitsMemory: string | null;
        limitsMemorySwap: string | null;
        limitsMemorySwappiness: string | number | null;
        limitsMemoryReservation: string | null;
    };

    let { sectionProps }: {
        resource: SectionResource;
        sectionProps: { canUpdate: boolean; form: LimitsForm; url: string };
    } = $props();

    // svelte-ignore state_referenced_locally
    let form = $state<LimitsForm>({ ...sectionProps.form });
    // svelte-ignore state_referenced_locally
    let snapshot = $state<LimitsForm>({ ...sectionProps.form });
    let saving = $state(false);

    $effect.pre(() => {
        const next = sectionProps.form;
        untrack(() => {
            form = { ...next };
            snapshot = { ...next };
        });
    });

    const isDirty = (field: keyof LimitsForm): boolean => String(form[field] ?? '') !== String(snapshot[field] ?? '');
    const formDirty = $derived((Object.keys(form) as (keyof LimitsForm)[]).some(isDirty));
    const disabled = $derived(!sectionProps.canUpdate);

    async function save(): Promise<void> {
        saving = true;
        const sent = { ...form };
        // A failed validation answers with the input after the defaults (like the Livewire properties). Nothing was
        // saved, so the snapshot stays and the form stays dirty.
        const result = await sectionRequest<{ form?: LimitsForm }>(sectionProps.url, sent, { reload: [] });
        saving = false;
        if (result.body?.form) {
            form = { ...result.body.form };
        } else if (result.ok) {
            router.reload({ only: ['sectionProps'] });
        }
    }
</script>

<form onsubmit={(event) => { event.preventDefault(); save(); }} class="application-settings-form flex flex-col gap-6">
    <UnsavedBar dirty={formDirty} {saving} onsave={save} />

    <SettingsSection id="cpu-limits-section" title="CPU"
        helper="Limit CPU capacity, affinity, and scheduling priority for this container.">
        {#snippet actions()}
            <a class="button" target="_blank" rel="noopener noreferrer"
                href="https://docs.docker.com/engine/containers/resource_constraints/#cpu">
                Docker CPU constraints
                <Reicon name="external-link" class="size-3.5" />
            </a>
        {/snippet}
        <div class="grid gap-4 md:grid-cols-3">
            <Input id="limitsCpus" {disabled} placeholder="1.5" label="CPU limit"
                helper="Set to 0 to use all available CPUs. Decimal values such as 0.5 are supported."
                bind:value={form.limitsCpus} dirty={isDirty('limitsCpus')} />
            <Input id="limitsCpuset" {disabled} placeholder="0-2" label="CPU set"
                helper="Restrict execution to specific cores, for example 0-2 or 0,1,3. Leave empty for all cores."
                bind:value={form.limitsCpuset} dirty={isDirty('limitsCpuset')} />
            <Input id="limitsCpuShares" {disabled} placeholder="1024" label="CPU weight"
                helper="Relative CPU scheduling weight. Docker uses 1024 by default."
                bind:value={form.limitsCpuShares} dirty={isDirty('limitsCpuShares')} />
        </div>
    </SettingsSection>

    <SettingsSection id="memory-limits-section" title="Memory"
        helper="Set hard and soft memory limits, swap allowance, and swappiness.">
        <div class="grid gap-4 sm:grid-cols-2">
            <Input id="limitsMemoryReservation" {disabled} label="Memory reservation"
                helper="Soft reservation used when the host is under memory pressure. Use values such as 256m or 1g."
                bind:value={form.limitsMemoryReservation} dirty={isDirty('limitsMemoryReservation')} />
            <Input id="limitsMemory" {disabled} label="Memory limit"
                helper="Maximum memory available to the container. Set to 0 for unlimited."
                bind:value={form.limitsMemory} dirty={isDirty('limitsMemory')} />
            <Input id="limitsMemorySwap" {disabled} label="Memory and swap limit"
                helper="Combined memory and swap allowance. Use values such as 512m or 2g."
                bind:value={form.limitsMemorySwap} dirty={isDirty('limitsMemorySwap')} />
            <Input id="limitsMemorySwappiness" {disabled} type="number" min="0" max="100" label="Swappiness"
                helper="Controls how aggressively anonymous memory is swapped. Enter a value from 0 to 100."
                bind:value={form.limitsMemorySwappiness} dirty={isDirty('limitsMemorySwappiness')} />
        </div>
        <p class="mt-4 text-xs leading-5 text-neutral-500 dark:text-fg-dim">
            Accepted units are <code class="font-mono">b</code>, <code class="font-mono">k</code>,
            <code class="font-mono">m</code>, and <code class="font-mono">g</code>.
        </p>
    </SettingsSection>
</form>

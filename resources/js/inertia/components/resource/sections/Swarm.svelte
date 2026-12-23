<script lang="ts">
    // livewire/project/application/swarm.blade.php (Sections\SwarmSection): the deprecated Swarm replicas and
    // placement of an application on a Swarm server. Node placement saves at once (instantSave), the rest with Save.
    import { untrack } from 'svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import DeprecatedBadge from '@/components/ui/DeprecatedBadge.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxOption } from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { sectionRequest, type SectionResource } from '../section';

    type SwarmForm = {
        swarmReplicas: number | string;
        swarmPlacementConstraints: string | null;
        isSwarmOnlyWorkerNodes: boolean;
    };

    let { sectionProps }: {
        resource: SectionResource;
        sectionProps: { canUpdate: boolean; deprecation: string; form: SwarmForm; url: string };
    } = $props();

    // svelte-ignore state_referenced_locally
    let form = $state<SwarmForm>({ ...sectionProps.form });
    // svelte-ignore state_referenced_locally
    let snapshot = $state<SwarmForm>({ ...sectionProps.form });
    let saving = $state(false);

    $effect.pre(() => {
        const next = sectionProps.form;
        untrack(() => {
            form = { ...next };
            snapshot = { ...next };
        });
    });

    const isDirty = (field: keyof SwarmForm): boolean => String(form[field] ?? '') !== String(snapshot[field] ?? '');
    const formDirty = $derived((Object.keys(form) as (keyof SwarmForm)[]).some(isDirty));
    const disabled = $derived(!sectionProps.canUpdate);

    const placementOptions: ListboxOption[] = [
        { value: 'true', label: 'Worker nodes only' },
        { value: 'false', label: 'Manager and worker nodes' },
    ];

    async function save(): Promise<void> {
        saving = true;
        await sectionRequest(sectionProps.url, { ...form }, { reload: ['sectionProps', 'layout'] });
        saving = false;
    }
</script>

<form onsubmit={(event) => { event.preventDefault(); save(); }} class="application-settings-form flex flex-col gap-6">
    <UnsavedBar dirty={formDirty} {saving} onsave={save} />

    <SettingsSection title="Swarm configuration" description="Legacy placement and replica settings for Docker Swarm deployments.">
        {#snippet actions()}
            <DeprecatedBadge />
        {/snippet}

        <Callout type="warning" title="Deprecated">
            {sectionProps.deprecation}
        </Callout>

        <div class="mt-4 grid gap-4 lg:grid-cols-2">
            <Input id="swarmReplicas" label="Replicas" required {disabled}
                bind:value={form.swarmReplicas} dirty={isDirty('swarmReplicas')} />
            <Listbox id="isSwarmOnlyWorkerNodes" label="Node placement" options={placementOptions} {disabled}
                bind:value={() => String(form.isSwarmOnlyWorkerNodes), (value) => (form.isSwarmOnlyWorkerNodes = value === 'true')}
                onchange={save} />
            <div class="lg:col-span-2">
                <Textarea id="swarmPlacementConstraints" rows={8} label="Custom placement constraints" {disabled}
                    placeholder={"placement:\n    constraints:\n        - 'node.role == worker'"}
                    bind:value={form.swarmPlacementConstraints} dirty={isDirty('swarmPlacementConstraints')} />
            </div>
        </div>
    </SettingsSection>
</form>

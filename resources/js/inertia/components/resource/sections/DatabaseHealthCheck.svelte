<script lang="ts">
    // livewire/project/database/health.blade.php (Sections\DatabaseHealthCheckSection): the Docker healthcheck of a
    // standalone database.
    import { router } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Input from '@/components/ui/Input.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { sectionRequest, type SectionResource } from '../section';

    type HealthForm = {
        healthCheckEnabled: boolean;
        healthCheckInterval: string | number;
        healthCheckTimeout: string | number;
        healthCheckRetries: string | number;
        healthCheckStartPeriod: string | number;
    };

    let { sectionProps }: {
        resource: SectionResource;
        sectionProps: { canUpdate: boolean; form: HealthForm; urls: { save: string; toggle: string } };
    } = $props();

    // svelte-ignore state_referenced_locally
    let form = $state<HealthForm>({ ...sectionProps.form });
    // svelte-ignore state_referenced_locally
    let snapshot = $state<HealthForm>({ ...sectionProps.form });
    let saving = $state(false);
    let toggling = $state(false);
    let errors = $state<Partial<Record<keyof HealthForm, string>>>({});

    $effect.pre(() => {
        const next = sectionProps.form;
        untrack(() => {
            form = { ...next };
            snapshot = { ...next };
        });
    });

    const isDirty = (field: keyof HealthForm): boolean => String(form[field] ?? '') !== String(snapshot[field] ?? '');
    const formDirty = $derived((Object.keys(form) as (keyof HealthForm)[]).some(isDirty));
    const disabled = $derived(!sectionProps.canUpdate);

    /** A failed validation answers `fieldErrors` and keeps the input; a save reloads the section and the checker. */
    async function send(url: string): Promise<void> {
        const result = await sectionRequest<{ fieldErrors?: Partial<Record<keyof HealthForm, string>> }>(url, { ...form }, { reload: [] });
        errors = result.body?.fieldErrors ?? {};
        if (result.ok && !result.body?.fieldErrors) {
            router.reload({ only: ['sectionProps', 'layout'] });
        }
    }

    async function save(): Promise<void> {
        saving = true;
        await send(sectionProps.urls.save);
        saving = false;
    }

    async function toggle(): Promise<true> {
        toggling = true;
        await send(sectionProps.urls.toggle);
        toggling = false;

        return true;
    }
</script>

{#snippet actions()}
    {#if !snapshot.healthCheckEnabled}
        <ModalConfirmation title="Enable healthcheck?" buttonTitle="Enable healthcheck"
            actions={['Enable healthcheck for this database.']}
            warningMessage="A failing probe marks the database unhealthy. Review the healthcheck guide before enabling it."
            step2ButtonText="Enable healthcheck" confirmWithText={false} confirmWithPassword={false}
            isHighlightedButton onsubmit={toggle} />
    {:else}
        <Button authDisabled={disabled} {disabled} loading={toggling} onclick={toggle}>Disable healthcheck</Button>
    {/if}
{/snippet}

<form onsubmit={(event) => { event.preventDefault(); save(); }} class="application-settings-form flex flex-col gap-6">
    <UnsavedBar dirty={formDirty} {saving} onsave={save} />

    <SettingsSection title="Healthcheck" description="Define how Docker checks this database and reports its health." {actions}>
        {#if !snapshot.healthCheckEnabled}
            <Callout type="warning" title="Healthcheck disabled">
                Docker is not running a healthcheck probe, so Coolify cannot report a healthy or unhealthy state.
            </Callout>
        {/if}

        <div class={[!snapshot.healthCheckEnabled && 'mt-4', 'grid gap-4 sm:grid-cols-2 xl:grid-cols-4']}>
            <Input id="healthCheckInterval" {disabled} min="1" type="number" placeholder="15" label="Interval (seconds)" required
                bind:value={form.healthCheckInterval} dirty={isDirty('healthCheckInterval')} error={errors.healthCheckInterval} />
            <Input id="healthCheckTimeout" {disabled} min="1" type="number" placeholder="5" label="Timeout (seconds)" required
                bind:value={form.healthCheckTimeout} dirty={isDirty('healthCheckTimeout')} error={errors.healthCheckTimeout} />
            <Input id="healthCheckRetries" {disabled} min="1" type="number" placeholder="5" label="Retries" required
                bind:value={form.healthCheckRetries} dirty={isDirty('healthCheckRetries')} error={errors.healthCheckRetries} />
            <Input id="healthCheckStartPeriod" {disabled} min="0" type="number" placeholder="5" label="Start period (seconds)" required
                bind:value={form.healthCheckStartPeriod} dirty={isDirty('healthCheckStartPeriod')} error={errors.healthCheckStartPeriod} />
        </div>
    </SettingsSection>
</form>

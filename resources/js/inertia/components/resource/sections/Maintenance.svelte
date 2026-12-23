<script lang="ts">
    // livewire/project/shared/maintenance.blade.php (Sections\MaintenanceSection): maintenance mode of an
    // application or service, and its custom maintenance page.
    import { router } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import Button from '@/components/ui/Button.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { sectionRequest, type SectionResource } from '../section';

    let { sectionProps }: {
        resource: SectionResource;
        sectionProps: {
            canUpdate: boolean;
            isSupported: boolean;
            isMaintenanceEnabled: boolean;
            maintenancePage: string | null;
            maxKb: number;
            urls: { toggle: string; save: string; reset: string };
        };
    } = $props();

    // svelte-ignore state_referenced_locally
    let page = $state(sectionProps.maintenancePage ?? '');
    // svelte-ignore state_referenced_locally
    let saved = $state(sectionProps.maintenancePage ?? '');
    let saving = $state(false);
    let resetting = $state(false);
    let error = $state<string | null>(null);

    $effect.pre(() => {
        const next = sectionProps.maintenancePage ?? '';
        untrack(() => {
            page = next;
            saved = next;
        });
    });

    const dirty = $derived(page !== saved);
    const enabled = $derived(sectionProps.isMaintenanceEnabled);

    async function save(): Promise<void> {
        saving = true;
        // A failed validation answers `fieldErrors` and keeps the input; a save reloads the section.
        const result = await sectionRequest<{ fieldErrors?: { maintenancePage?: string } }>(sectionProps.urls.save, { maintenancePage: page }, { reload: [] });
        saving = false;
        error = result.body?.fieldErrors?.maintenancePage ?? null;
        if (result.ok && !result.body?.fieldErrors) {
            router.reload({ only: ['sectionProps'] });
        }
    }

    async function reset(): Promise<void> {
        resetting = true;
        await sectionRequest(sectionProps.urls.reset);
        resetting = false;
    }

    async function toggle(): Promise<true> {
        await sectionRequest(sectionProps.urls.toggle);

        return true;
    }
</script>

{#snippet badges()}
    <!-- The inline wrapper puts the badge text on the same line as the title text. -->
    <span>
        {#if enabled}
            <StatusBadge label="On" type="success" />
        {:else}
            <StatusBadge label="Off" type="neutral" />
        {/if}
    </span>
{/snippet}

{#snippet actions()}
    {#key enabled}
        <ModalConfirmation confirmWithText={false} confirmWithPassword={false} isErrorButton={!enabled}
            title={enabled ? 'Disable maintenance mode?' : 'Enable maintenance mode?'}
            buttonTitle={enabled ? 'Disable maintenance' : 'Enable maintenance'}
            step2ButtonText={enabled ? 'Disable maintenance' : 'Enable maintenance'}
            warningMessage={enabled
                ? 'Visitors can reach this resource again right away.'
                : 'Visitors cannot reach this resource until you disable maintenance mode.'}
            actions={enabled
                ? ['All domains of this resource serve the resource again.']
                : ['All domains of this resource show the maintenance page with a 503 status.', 'The containers keep running.']}
            onsubmit={toggle} />
    {/key}
{/snippet}

<form onsubmit={(event) => { event.preventDefault(); save(); }}>
    <UnsavedBar {dirty} {saving} onsave={save} onreset={() => (page = saved)} />
    <SettingsSection id="maintenance-section" title="Maintenance mode"
        badges={sectionProps.isSupported ? badges : undefined}
        actions={sectionProps.isSupported && sectionProps.canUpdate ? actions : undefined}
        helper="Show a maintenance page with a 503 status on all domains of this resource. The containers keep running, and the change applies without a redeploy.">
        {#if sectionProps.isSupported}
            <div class="flex flex-col gap-4">
                <Textarea id="maintenancePage" rows={10} monospace bind:value={page} {dirty} {error} disabled={!sectionProps.canUpdate}
                    label="Custom maintenance page (HTML)"
                    placeholder="Leave empty to use the Coolify default maintenance page."
                    helper={`One self-contained HTML file (max ${sectionProps.maxKb} KB) with inline CSS and images.`} />
                {#if sectionProps.canUpdate}
                    <div class="flex gap-2">
                        <Button loading={resetting} onclick={reset}>Reset to default</Button>
                    </div>
                {/if}
            </div>
        {:else}
            <p class="text-sm text-neutral-500 dark:text-neutral-400">Maintenance mode needs a Traefik or Caddy proxy on a
                server that is not part of a Docker Swarm.</p>
        {/if}
    </SettingsSection>
</form>

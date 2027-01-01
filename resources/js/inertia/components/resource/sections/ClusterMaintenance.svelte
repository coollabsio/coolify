<script lang="ts">
    // livewire/project/cluster-application/partials/maintenance.blade.php (Sections\ClusterMaintenanceSection): maintenance
    // mode of a cluster application (decision 0052), and its custom maintenance page.
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { savedForm } from '../savedForm.svelte';
    import { configurationChangedReload, sectionRequest, type SectionResource } from '../section';

    let { resource, sectionProps }: {
        resource: SectionResource;
        sectionProps: {
            isMaintenanceEnabled: boolean;
            blockedReason: string | null;
            unsupportedServers: string[];
            hasDomain: boolean;
            form: { maintenancePage: string };
            maxKb: number;
            urls: { toggle: string; save: string; reset: string };
        };
    } = $props();

    const form = savedForm(() => sectionProps.form);
    const enabled = $derived(sectionProps.isMaintenanceEnabled);
    let errors = $state<Record<string, string>>({});
    let saving = $state(false);
    let resetting = $state(false);

    async function send(url: string, data: Record<string, unknown> = {}): Promise<boolean> {
        const result = await sectionRequest(url, data, { reload: configurationChangedReload });
        errors = result.errors;

        return result.ok;
    }

    async function save(): Promise<void> {
        if (saving) {
            return;
        }
        saving = true;
        const sent = { ...form.values };
        if (await send(sectionProps.urls.save, sent)) {
            form.commit(sent);
        }
        saving = false;
    }

    async function restoreDefault(): Promise<void> {
        resetting = true;
        if (await send(sectionProps.urls.reset)) {
            form.values.maintenancePage = '';
            form.commit({ maintenancePage: '' });
        }
        resetting = false;
    }

    async function toggle(): Promise<true> {
        await send(sectionProps.urls.toggle);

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
            disabled={sectionProps.blockedReason !== null} disabledTooltip={sectionProps.blockedReason}
            title={enabled ? 'Disable maintenance mode?' : 'Enable maintenance mode?'}
            buttonTitle={enabled ? 'Disable maintenance' : 'Enable maintenance'}
            step2ButtonText={enabled ? 'Disable maintenance' : 'Enable maintenance'}
            warningMessage={enabled
                ? 'Visitors can reach this application again right away.'
                : 'Visitors cannot reach this application until you disable maintenance mode.'}
            actions={enabled
                ? ['All domains of this application serve the application again.']
                : ['All domains of this application show the maintenance page with a 503 status.', 'The containers keep running.']}
            onsubmit={toggle} />
    {/key}
{/snippet}

<form onsubmit={(event) => { event.preventDefault(); void save(); }}>
    {#if resource.canUpdate}
        <UnsavedBar dirty={form.dirty} {saving} onsave={() => void save()} onreset={form.reset} />
    {/if}
    <SettingsSection id="maintenance-section" title="Maintenance mode" {badges} actions={resource.canUpdate ? actions : undefined}
        helper="Show a maintenance page with a 503 status on all domains of this application. The containers keep running, and the change applies without a redeploy.">
        <div class="flex flex-col gap-4">
            {#if sectionProps.unsupportedServers.length > 0}
                <Callout type="warning" title="Upgrade Sentinel to use maintenance mode">
                    Maintenance mode needs Sentinel with ingress.maintenance.v1 on every server of the cluster. Upgrade
                    Sentinel on {sectionProps.unsupportedServers.join(', ')}.
                </Callout>
            {/if}
            {#if !sectionProps.hasDomain}
                <Callout type="info" title="Maintenance mode needs a domain">
                    The maintenance page shows on the domains of this application. Add a domain on the Domains page first.
                </Callout>
            {/if}
            {#if errors.isMaintenanceEnabled}
                <p class="text-xs text-error">{errors.isMaintenanceEnabled}</p>
            {/if}
            <Textarea id="maintenancePage" rows={10} monospace bind:value={form.values.maintenancePage} dirty={form.dirty}
                error={errors.maintenancePage} disabled={!resource.canUpdate}
                label="Custom maintenance page (HTML)"
                placeholder="Leave empty to use the Coolify default maintenance page."
                helper={`One self-contained HTML file (max ${sectionProps.maxKb} KB) with inline CSS and images. Every server of the cluster keeps a copy for each domain, so the limit is smaller than on a single server.`} />
            {#if resource.canUpdate}
                <div class="flex gap-2">
                    <Button loading={resetting} onclick={restoreDefault}>Reset to default</Button>
                </div>
            {/if}
        </div>
    </SettingsSection>
</form>

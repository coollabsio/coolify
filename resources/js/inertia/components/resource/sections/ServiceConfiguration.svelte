<script lang="ts">
    // The General section of a service (Sections\ServiceConfigurationSection): livewire/project/service/stack-form.blade.php
    // (name, description, network, template fields, the Compose dialog, the Details dialog) and the "Compose resources"
    // list of livewire/project/service/configuration.blade.php.
    import { router } from '@inertiajs/svelte';
    import CanvasViewToggle from '@/components/projects/CanvasViewToggle.svelte';
    import ComposeEditor, { type ServiceCompose } from '@/components/service-configuration/ComposeEditor.svelte';
    import ResourceDetails, { type ResourceDetailsData } from '@/components/service-configuration/ResourceDetails.svelte';
    import StackResourceCard from '@/components/service-configuration/StackResourceCard.svelte';
    import type { StackResource } from '@/components/service-configuration/types';
    import Empty from '@/components/ui/Empty.svelte';
    import Helper from '@/components/ui/Helper.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import SettingsSubsection from '@/components/ui/SettingsSubsection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import ReadonlyNotice from '@/components/project-config/ReadonlyNotice.svelte';
    import type { ConfigLink } from '@/components/resource/types';
    import { onTeamEvent } from '@/lib/realtime';
    import { sectionRequest, type SectionResource } from '../section';
    import { onPropReload } from '@/lib/propReload';

    type Field = {
        key: string;
        serviceName: string;
        name: string;
        value: string | null;
        isPassword: boolean;
        required: boolean;
        customHelper: string | null;
        isLocked: boolean;
    };
    type Form = { name: string; description: string | null; connectToDockerNetwork: boolean };

    let { sectionProps }: {
        resource: SectionResource;
        sectionProps: {
            canUpdate: boolean;
            /** ConfigLinkProps::of(): the read-only notice of StackForm. */
            configLink?: ConfigLink | null;
            isPasswordHiddenForMember: boolean;
            parserVersion: string | null;
            form: Form;
            fields: Field[];
            compose: ServiceCompose | null;
            details: ResourceDetailsData;
            documentationUrl: string;
            resources: StackResource[];
            urls: { save: string; network: string; validateCompose: string; labelEscape: string };
        };
    } = $props();

    // Livewire Configuration listens to these to refresh the list; ResourceCard to refresh its status. ResourceLayout
    // reloads the section on ServiceChecked.
    onTeamEvent('ServiceStatusChanged', ['sectionProps']);
    onTeamEvent('ApplicationConfigurationChanged', ['sectionProps']);
    // ResourceCard listens to serviceResourceStatusesChanged of the heading's 10 s poll (ResourceLayout checkStatus).
    $effect(() => {
        const refresh = () => router.reload({ only: ['sectionProps'] });
        window.addEventListener('service-resource-statuses-changed', refresh);
        return () => window.removeEventListener('service-resource-statuses-changed', refresh);
    });

    const values = (fields: Field[]): Record<string, string> => Object.fromEntries(fields.map((field) => [field.key, field.value ?? '']));
    const snapshotOf = () => ({ name: sectionProps.form.name, description: sectionProps.form.description ?? '', fields: values(sectionProps.fields) });

    // svelte-ignore state_referenced_locally
    let snapshot = $state(snapshotOf());
    // svelte-ignore state_referenced_locally
    let name = $state(snapshot.name);
    // svelte-ignore state_referenced_locally
    let description = $state(snapshot.description);
    // svelte-ignore state_referenced_locally
    let fieldValues = $state<Record<string, string>>({ ...snapshot.fields });
    // svelte-ignore state_referenced_locally
    let network = $state(sectionProps.form.connectToDockerNetwork);
    let saving = $state(false);

    // A reload (after a save or a broadcast) brings the saved values: Livewire syncData(false) after a save.
    let lastProps = JSON.stringify(snapshotOf());
    $effect(() => {
        const next = snapshotOf();
        const key = JSON.stringify(next);
        if (key !== lastProps) {
            lastProps = key;
            snapshot = next;
            name = next.name;
            description = next.description;
            fieldValues = { ...next.fields };
        }
    });
    onPropReload('sectionProps', () => (network = sectionProps.form.connectToDockerNetwork));

    const dirty = $derived(name !== snapshot.name || description !== snapshot.description
        || Object.entries(fieldValues).some(([key, value]) => value !== (snapshot.fields[key] ?? '')));

    let viewMode = $state<'table' | 'grid'>(localStorage.getItem('service-compose-resources-view') === 'grid' ? 'grid' : 'table');
    function setViewMode(mode: 'table' | 'grid'): void {
        viewMode = mode;
        localStorage.setItem('service-compose-resources-view', mode);
    }

    /** StackForm::submit(), or saveCompose($raw) with the file of the Compose dialog. */
    async function save(dockerComposeRaw: string | null = null): Promise<void> {
        saving = true;
        await sectionRequest(sectionProps.urls.save, {
            name,
            description,
            dockerComposeRaw: dockerComposeRaw ?? sectionProps.compose?.raw ?? null,
            connectToDockerNetwork: network,
            fields: Object.fromEntries(sectionProps.fields.filter((field) => !field.isLocked).map((field) => [field.key, sectionProps.isPasswordHiddenForMember ? null : fieldValues[field.key]])),
        }, { reload: ['sectionProps', 'layout'] });
        saving = false;
    }

    function onsubmit(event: SubmitEvent): void {
        event.preventDefault();
        void save();
    }

    function reset(): void {
        name = snapshot.name;
        description = snapshot.description;
        fieldValues = { ...snapshot.fields };
    }

    async function saveNetwork(value: boolean): Promise<void> {
        network = value;
        await sectionRequest(sectionProps.urls.network, { connectToDockerNetwork: value }, { reload: ['sectionProps', 'layout'] });
    }

    const hasResources = $derived(sectionProps.resources.length > 0);
</script>

<form {onsubmit} class="application-settings-form flex flex-col gap-6">
    <ReadonlyNotice configLink={sectionProps.configLink} />
    <UnsavedBar {dirty} {saving} onsave={() => save()} onreset={reset} />

    <SettingsSection title="Service details" description="Manage the identity, Compose configuration, and network of this service.">
        {#snippet actions()}
            <div class="flex items-center gap-2">
                {#if sectionProps.parserVersion !== null}
                    <StatusBadge label={`Parser ${sectionProps.parserVersion}`} type="neutral" />
                {/if}
                {#if sectionProps.compose && sectionProps.canUpdate}
                    <ComposeEditor compose={sectionProps.compose} urls={sectionProps.urls} onsave={(raw) => save(raw)} />
                {/if}
                <ModalInput title="Resource details" buttonTitle="Details">
                    <ResourceDetails details={sectionProps.details} />
                </ModalInput>
            </div>
        {/snippet}

        <div class="grid gap-4 lg:grid-cols-2">
            <Input id="name" required label="Service name" placeholder="My WordPress site" bind:value={name}
                disabled={!sectionProps.canUpdate} dirty={name !== snapshot.name} />
            <Input id="description" label="Description" bind:value={description}
                disabled={!sectionProps.canUpdate} dirty={description !== snapshot.description} />
        </div>
        <SettingsSubsection id="service-network-section" title="Network" helper="Control whether this Compose stack joins Coolify's predefined network.">
            <Listbox id="connectToDockerNetwork" label="Predefined network" disabled={!sectionProps.canUpdate}
                value={network ? 'true' : 'false'}
                options={[
                    { value: 'false', label: 'Use the stack network only' },
                    { value: 'true', label: 'Connect to the predefined Coolify network' },
                ]}
                onchange={(value) => saveNetwork(value === 'true')} />
        </SettingsSubsection>
    </SettingsSection>

    {#if sectionProps.fields.length > 0}
        <SettingsSection title="Service configuration" description="Template-specific values exposed by this service.">
            <div class="grid gap-4 lg:grid-cols-2">
                {#each sectionProps.fields as field (field.key)}
                    <div>
                        <div class="mb-1.5 flex items-center gap-1.5 text-[12px] font-medium">
                            <span>{field.serviceName ? `${field.serviceName} · ` : ''}{field.name}</span>
                            <Helper helper={field.customHelper ?? `Variable name: ${field.key}`} />
                        </div>
                        {#if field.isLocked}
                            <Input disabled value="Locked (shown once)" />
                        {:else if sectionProps.isPasswordHiddenForMember}
                            <Input disabled value="Hidden (only admins can view)" />
                        {:else}
                            <Input type={field.isPassword ? 'password' : 'text'} required={field.required} id={`fields.${field.key}.value`}
                                bind:value={fieldValues[field.key]} disabled={!sectionProps.canUpdate}
                                dirty={fieldValues[field.key] !== (snapshot.fields[field.key] ?? '')} />
                        {/if}
                    </div>
                {/each}
            </div>
        </SettingsSection>
    {/if}
</form>

<div class="mt-8">
    <SettingsSection id="compose-resources-section" title="Compose resources" description="Applications and databases defined in this service." flush>
        {#snippet actions()}
            {#if hasResources}
                <CanvasViewToggle {viewMode} onchange={setViewMode} />
            {/if}
            <a class="button" target="_blank" href={sectionProps.documentationUrl}>
                Documentation
                <Reicon name="external-link" />
            </a>
        {/snippet}

        <div class={viewMode === 'grid' ? 'grid grid-cols-1 gap-3 p-3 sm:grid-cols-2' : 'overflow-x-auto rounded-lg'}>
            {#if hasResources}
                <div style:display={viewMode === 'table' ? null : 'none'}
                    class="grid min-w-[48rem] grid-cols-[minmax(14rem,1fr)_minmax(12rem,1fr)_12rem_5rem] gap-3 border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
                    <div>Resource</div>
                    <div>Image</div>
                    <div class="justify-self-start">Status</div>
                    <span class="text-right">Actions</span>
                </div>
            {:else}
                <div class="p-4 sm:col-span-2">
                    <Empty title="No compose resources" description="No applications or databases are defined in this Docker Compose file." iconName="grid" />
                </div>
            {/if}

            {#each sectionProps.resources as resource (`${resource.type}-${resource.id}`)}
                <StackResourceCard {resource} {viewMode} />
            {/each}
        </div>
    </SettingsSection>
</div>

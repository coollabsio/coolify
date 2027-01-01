<script lang="ts">
    // livewire/project/cluster-application/partials/database-general.blade.php (Sections\ClusterDatabaseGeneralSection): the
    // General page of a cluster database.
    import { untrack } from 'svelte';
    import DatabaseFiles, { type DatabaseFilesData } from '@/components/cluster-general/DatabaseFiles.svelte';
    import DatabaseSsl, { type DatabaseSslData } from '@/components/cluster-general/DatabaseSsl.svelte';
    import FormInput from '@/components/cluster-general/FormInput.svelte';
    import InternalDnsName, { type InternalDnsNameData } from '@/components/cluster-general/InternalDnsName.svelte';
    import { SavedForm, type FormValues } from '@/components/cluster-general/savedForm.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import CopyInput from '@/components/ui/CopyInput.svelte';
    import Input from '@/components/ui/Input.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import SettingsSubsection from '@/components/ui/SettingsSubsection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import type { SectionResource } from '../section';

    let { sectionProps }: {
        resource: SectionResource;
        sectionProps: {
            canUpdate: boolean;
            /** The Read secrets level: without it, no secret is in the props. */
            canViewSecrets: boolean;
            typeLabel: string;
            port: number;
            wasDeployed: boolean;
            /** name, description, databaseImage, and databaseCredentials.<key>. */
            details: FormValues;
            credentials: { key: string; label: string; isSecret: boolean; isFile: boolean }[];
            /** The variables that are shown once. */
            lockedCredentials: string[];
            internalHostname: string | null;
            databaseUrl: string | null;
            dns: InternalDnsNameData;
            ssl: DatabaseSslData;
            /** Null for an engine without a custom configuration and init scripts. */
            files: DatabaseFilesData | null;
            urls: Record<'save' | 'dns' | 'ssl' | 'sslHostNames' | 'regenerateSsl' | 'regenerateCa' | 'config' | 'initScriptAdd' | 'initScriptSave' | 'initScriptDelete', string>;
        };
    } = $props();

    const HIDDEN = 'Hidden (needs the Read secrets level)';
    const LOCKED = 'Locked (shown once)';

    const form = new SavedForm(untrack(() => sectionProps.details));
    $effect(() => {
        const next = sectionProps.details;
        untrack(() => form.follow(next));
    });

    const readOnly = $derived(!sectionProps.canUpdate);
    const typeLabel = $derived(sectionProps.typeLabel);
    const urlLabel = $derived(`${typeLabel} URL (internal)`);

    const save = () => form.save(sectionProps.urls.save);
</script>

<form onsubmit={(event) => { event.preventDefault(); save(); }} class="flex flex-col gap-6">
    {#if sectionProps.canUpdate}
        <UnsavedBar dirty={form.dirty} saving={form.saving} onsave={save} />
    {/if}

    <SettingsSection id="database-details-section" title="Database details"
        description="Manage the identity, container image, and credentials of this {typeLabel} database.">
        <div class="grid gap-4 lg:grid-cols-2">
            <FormInput {form} id="name" label="Name" required disabled={readOnly} />
            <FormInput {form} id="description" label="Description" disabled={readOnly} />
            <div class="lg:col-span-2">
                <FormInput {form} id="databaseImage" label="Image" required disabled={readOnly}
                    helper="Use a published {typeLabel} image. Redeploy the database to use a new image." />
            </div>
        </div>
        <SettingsSubsection id="credentials-section" title="Credentials"
            helper="Coolify gives these values to the container as environment variables. Redeploy the database to apply a change.">
            {#if sectionProps.wasDeployed}
                <Callout type="warning" title="Keep credentials synchronized">
                    The database reads these values only when it creates its data directory. Changing values here does not
                    update {typeLabel}. Update {typeLabel} first, then synchronize the values
                    here and redeploy, so other applications keep working.
                </Callout>
            {/if}
            <div class="{sectionProps.wasDeployed ? 'mt-4 ' : ''}grid gap-4 lg:grid-cols-2">
                {#each sectionProps.credentials as credential (credential.key)}
                    {#if !sectionProps.canViewSecrets}
                        <Input label={credential.label} disabled value={HIDDEN} />
                    {:else if sectionProps.lockedCredentials.includes(credential.key)}
                        <Input label={credential.label} disabled value={LOCKED}
                            helper="The {credential.key} variable is locked. Change it in Environment Variables." />
                    {:else}
                        <FormInput {form} id="databaseCredentials.{credential.key}" label={credential.label}
                            type={credential.isSecret ? 'password' : 'text'} required disabled={readOnly}
                            helper="Environment variable {credential.key}{credential.isFile ? `, delivered as the secret file /run/secrets/${credential.key}` : ''}." />
                    {/if}
                {/each}
            </div>
        </SettingsSubsection>
    </SettingsSection>
</form>

<InternalDnsName dns={sectionProps.dns} url={sectionProps.urls.dns} canUpdate={sectionProps.canUpdate} />

<SettingsSection id="access-section" title="Access" description="How applications in the cluster connect to this database.">
    <SettingsSubsection id="connection-section" title="Connection" helper="Only other workloads in the cluster can reach the internal hostname." first>
        <div class="space-y-5">
            {#if !sectionProps.canViewSecrets}
                <Input label={urlLabel} disabled value={HIDDEN} />
            {:else if sectionProps.lockedCredentials.length}
                <Input label={urlLabel} disabled value={LOCKED} helper="A credential variable is locked, so the URL that contains it is not shown." />
            {:else if sectionProps.databaseUrl}
                <Input label={urlLabel} type="password" readonly copyable value={sectionProps.databaseUrl}
                    helper="Built from the saved credentials. Redeploy after a change." />
            {:else}
                <Input label={urlLabel} readonly value="Pending" helper="The internal hostname is assigned when the database is placed on a server." />
            {/if}
            <div class="grid gap-4 sm:grid-cols-2">
                <CopyInput label="Internal hostname" text={sectionProps.internalHostname ?? 'Pending'} />
                <CopyInput label="Port" text={String(sectionProps.port)} />
            </div>
        </div>
    </SettingsSubsection>
</SettingsSection>

<DatabaseSsl ssl={sectionProps.ssl} {typeLabel} port={sectionProps.port} urls={sectionProps.urls} canUpdate={sectionProps.canUpdate} />

{#if sectionProps.files}
    <DatabaseFiles files={sectionProps.files} {typeLabel} urls={sectionProps.urls} canUpdate={sectionProps.canUpdate} canViewSecrets={sectionProps.canViewSecrets} />
{/if}

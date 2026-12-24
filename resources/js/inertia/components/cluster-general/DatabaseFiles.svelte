<script lang="ts" module>
    import type { InitScriptData } from './InitScript.svelte';

    export type DatabaseFilesData = {
        hasConfig: boolean;
        hasInitScripts: boolean;
        configHelper: string;
        /** Every server has a Sentinel with `capability`. */
        supported: boolean;
        capability: string;
        initScriptsPath: string;
        databaseConfig: string;
        initScripts: InitScriptData[];
    };
</script>

<script lang="ts">
    // livewire/project/cluster-application/database-configuration.blade.php (App\Support\ClusterDatabaseFiles).
    import { untrack } from 'svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import FormInput from './FormInput.svelte';
    import FormTextarea from './FormTextarea.svelte';
    import InitScript from './InitScript.svelte';
    import { SavedForm } from './savedForm.svelte';

    let { files, typeLabel, urls, canUpdate, canViewSecrets }: {
        files: DatabaseFilesData;
        typeLabel: string;
        urls: Record<'config' | 'initScriptAdd' | 'initScriptSave' | 'initScriptDelete', string>;
        canUpdate: boolean;
        canViewSecrets: boolean;
    } = $props();

    const HIDDEN = 'Hidden (needs the Read secrets level)';
    const config = new SavedForm(untrack(() => ({ databaseConfig: files.databaseConfig })));
    $effect(() => {
        const next = { databaseConfig: files.databaseConfig };
        untrack(() => config.follow(next));
    });

    let addOpen = $state(false);
    let newScript = $state.raw(new SavedForm({ newScriptFilename: '', newScriptContent: '' }));

    async function addScript(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        if (await newScript.save(urls.initScriptAdd)) {
            addOpen = false;
            newScript = new SavedForm({ newScriptFilename: '', newScriptContent: '' });
        }
    }
</script>

<div class="flex flex-col gap-6">
    {#if files.hasConfig}
        <SettingsSection id="database-configuration-section" title="Configuration"
            description="Override the {typeLabel} configuration of this container.">
            {#if !files.supported}
                <Callout type="warning" title="Upgrade Sentinel to use a custom configuration">
                    A custom configuration needs Sentinel with {files.capability} on the server of the database. A deploy with a configuration fails until then.
                </Callout>
            {/if}
            {#if !canViewSecrets}
                <Input label="Custom {typeLabel} configuration" disabled value={HIDDEN} />
            {:else}
                <form onsubmit={(event) => { event.preventDefault(); config.save(urls.config); }} class="application-settings-form flex flex-col gap-4">
                    <FormTextarea form={config} id="databaseConfig" label="Custom {typeLabel} configuration" rows={10} monospace
                        disabled={!canUpdate} helper={files.configHelper} />
                    {#if canUpdate}
                        <div class="flex justify-end">
                            <Button type="submit" isHighlighted loading={config.saving}>Save</Button>
                        </div>
                    {/if}
                </form>
            {/if}
        </SettingsSection>
    {/if}

    {#if files.hasInitScripts}
        <SettingsSection id="database-init-scripts-section" title="Initialization scripts" flush actions={addAction}
            description="Run SQL or shell files in order when PostgreSQL creates a new data directory. They do not run on a database with data.">
            {#if !files.supported}
                <div class="px-4 pt-4">
                    <Callout type="warning" title="Upgrade Sentinel to use init scripts">
                        Init scripts need Sentinel with {files.capability} on the server of the database.
                    </Callout>
                </div>
            {/if}
            <div class="divide-y divide-neutral-200 dark:divide-border-subtle">
                {#if !canViewSecrets}
                    <Empty title={HIDDEN} description="Initialization scripts can contain credentials." />
                {:else}
                    {#each files.initScripts as script (script.key)}
                        <InitScript {script} {canUpdate} urls={{ save: urls.initScriptSave, delete: urls.initScriptDelete }} />
                    {:else}
                        <Empty title="No initialization scripts" description="Add a SQL file to run when PostgreSQL creates its data directory." />
                    {/each}
                {/if}
            </div>
        </SettingsSection>
    {/if}
</div>

{#snippet addAction()}
    {#if canUpdate && canViewSecrets}
        <ModalInput title="New initialization script" closeOutside={false} bind:open={addOpen}>
            {#snippet content()}
                <button type="button" class="button button-highlighted">
                    <Reicon name="plus" class="size-3.5" />
                    Add script
                </button>
            {/snippet}
            <form onsubmit={addScript} class="application-settings-form flex flex-col gap-4">
                <FormInput form={newScript} id="newScriptFilename" label="Filename" placeholder="01_create_test_db.sql" required
                    helper="Mounted at {files.initScriptsPath}/<filename>. Letters, digits, _, . and -." />
                <FormTextarea form={newScript} id="newScriptContent" label="Content" rows={12} monospace placeholder="CREATE DATABASE test;" required />
                <div class="flex justify-end pt-2">
                    <Button type="submit" isHighlighted>Add script</Button>
                </div>
            </form>
        </ModalInput>
    {/if}
{/snippet}

<script lang="ts" module>
    export type SqliteConnectData = {
        files: string;
        mountPath: string;
        applicationOptions: { value: string; label: string }[];
        connections: { id: number; name: string; link: string | null; mountPath: string }[];
        composeConnections: { id: number; name: string; link: string | null }[];
    };
</script>

<script lang="ts">
    // livewire/project/database/sqlite/connect-application.blade.php (Livewire Sqlite\ConnectApplication): mount the
    // data volume of a SQLite database into an application on the same server. Rendered inside the General form, so
    // no <form> here: the button is type=button and Enter in the mount path is handled explicitly.
    import { router } from '@inertiajs/svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import CopyButton from '@/components/ui/CopyButton.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { sectionRequest } from '@/components/resource/section';

    let { sqlite, canUpdate, urls }: {
        sqlite: SqliteConnectData;
        canUpdate: boolean;
        urls: { connect: string; unlink: string };
    } = $props();

    let applicationUuid = $state<string | null>('');
    // svelte-ignore state_referenced_locally
    let mountPath = $state(sqlite.mountPath);
    let errors = $state<Record<string, string>>({});
    let compose = $state<{ snippet: string; applicationName: string } | null>(null);
    let busy = $state<string | null>(null);

    async function connect(): Promise<void> {
        compose = null;
        busy = 'connect';
        const result = await sectionRequest<{ composeSnippet?: string | null; composeApplicationName?: string | null; redirect?: string }>(
            urls.connect, { applicationUuid: applicationUuid ?? '', mountPath }, { reload: [] },
        );
        busy = null;
        errors = result.errors;
        if (result.body?.redirect) {
            router.visit(result.body.redirect);
        } else if (result.body?.composeSnippet) {
            compose = { snippet: result.body.composeSnippet, applicationName: result.body.composeApplicationName ?? '' };
        }
    }

    async function unlink(id: number): Promise<void> {
        busy = `unlink-${id}`;
        await sectionRequest(urls.unlink, { id });
        busy = null;
    }
</script>

<div>
    <SettingsSection title="Connect application"
        description="Mount the data volume of this database into an application on the same server. Keep the data in a Docker volume as the database files are writable by every user, so with a bind mount every user on the host can read and change them.">
        {#if sqlite.connections.length || sqlite.composeConnections.length}
            <div class="mb-4 divide-y divide-neutral-200 rounded-lg border border-neutral-200 dark:divide-white/[0.08] dark:border-white/[0.08]">
                {#each sqlite.connections as connection (connection.id)}
                    <div class="flex items-center justify-between gap-3 px-3 py-2 text-[13px]">
                        <span class="min-w-0 truncate">
                            <a href={connection.link} class="font-medium underline-offset-2 hover:underline">{connection.name}</a>
                            <span class="text-neutral-500 dark:text-fg-dim">at {connection.mountPath}</span>
                        </span>
                        <Button class="!px-2.5 !text-xs" authDisabled={!canUpdate} loading={busy === `unlink-${connection.id}`}
                            onclick={() => unlink(connection.id)}>
                            Unlink
                        </Button>
                    </div>
                {/each}
                {#each sqlite.composeConnections as application (application.id)}
                    <div class="flex items-center justify-between gap-3 px-3 py-2 text-[13px]">
                        <span class="min-w-0 truncate">
                            <a href={application.link} class="font-medium underline-offset-2 hover:underline">{application.name}</a>
                            <span class="text-neutral-500 dark:text-fg-dim">in its compose file</span>
                        </span>
                        <span class="shrink-0 text-xs text-neutral-500 dark:text-fg-dim">Remove it from the compose file to unlink</span>
                    </div>
                {/each}
            </div>
        {/if}
        {#if sqlite.applicationOptions.length === 0}
            <p class="text-[13px] leading-5 text-neutral-500 dark:text-fg-dim">
                No applications are deployed on this server yet.
            </p>
        {:else}
            <div class="flex flex-col gap-4">
                <div class="grid gap-4 lg:grid-cols-2">
                    <Listbox searchable id="applicationUuid" label="Application" required bind:value={applicationUuid as never}
                        options={sqlite.applicationOptions} placeholder="Select an application"
                        searchPlaceholder="Search applications…" searchEmptyText="No matching applications" error={errors.applicationUuid}
                        helper="Docker Compose applications mount the volume from their compose file. Coolify shows the lines to add." />
                    <Input id="mountPath" label="Mount path" required placeholder="/var/lib/sqlite" bind:value={mountPath}
                        disabled={!canUpdate} error={errors.mountPath}
                        onkeydown={(event) => { if (event.key === 'Enter') { event.preventDefault(); connect(); } }}
                        helper="Any directory inside the application container. The database files ({sqlite.files}) will be available there." />
                </div>

                <div class="flex justify-end">
                    <Button authDisabled={!canUpdate} loading={busy === 'connect'} onclick={connect}>
                        Mount volume
                    </Button>
                </div>

                {#if compose}
                    <Callout type="info" title="Add the volume to the compose file of {compose.applicationName}">
                        <p>Add these lines to the service that uses the database, then redeploy. Start this database
                            first: Docker Compose does not create external volumes.</p>
                        <div class="relative mt-2">
                            <pre
                                class="overflow-auto rounded-md bg-white p-3 pr-10 font-mono text-xs leading-5 text-neutral-700 ring-1 ring-neutral-200 dark:bg-black/20 dark:text-neutral-300 dark:ring-white/[0.08]">{compose.snippet}</pre>
                            <CopyButton value={compose.snippet} label="Copy compose lines" class="absolute top-2 right-2" />
                        </div>
                    </Callout>
                {/if}
            </div>
        {/if}
    </SettingsSection>
</div>

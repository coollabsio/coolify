<script lang="ts">
    // livewire/project/database/{postgresql,mysql,mariadb,mongodb,redis,keydb,dragonfly,clickhouse,influxdb,sqlite}/general.blade.php
    // (Sections\DatabaseGeneralSection): the General page of a standalone database. Like Livewire, the public access
    // and the log drain switches save the whole form.
    import { page, router } from '@inertiajs/svelte';
    import { onMount, untrack, type Snippet } from 'svelte';
    import Connection, { type ConnectionData } from '@/components/database-general/Connection.svelte';
    import InitScript, { type InitScriptData } from '@/components/database-general/InitScript.svelte';
    import ResourceDetails, { type ResourceDetailsData } from '@/components/database-general/ResourceDetails.svelte';
    import SqliteConnect, { type SqliteConnectData } from '@/components/database-general/SqliteConnect.svelte';
    import LogViewer from '@/components/server-proxy/LogViewer.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import ProcessDialog from '@/components/ui/ProcessDialog.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import SettingsSubsection from '@/components/ui/SettingsSubsection.svelte';
    import ExperimentalBadge from '@/components/ui/ExperimentalBadge.svelte';
    import TableLoading from '@/components/ui/table/Loading.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { getEcho } from '@/lib/echo';
    import { toast } from '@/lib/toast';
    import { sectionRequest, type SectionResource } from '../section';

    type Kind = 'postgresql' | 'mysql' | 'mariadb' | 'mongodb' | 'redis' | 'keydb' | 'dragonfly' | 'clickhouse' | 'influxdb' | 'sqlite';
    type Values = Record<string, string | number | boolean | null>;

    import ReadonlyNotice from '@/components/project-config/ReadonlyNotice.svelte';
    import type { ConfigLink } from '@/components/resource/types';

    let { resource, sectionProps }: {
        resource: SectionResource;
        sectionProps: {
            kind: Kind;
            canUpdate: boolean;
            canSave: boolean;
            hidden: boolean;
            startedAt: boolean;
            serverMissing: boolean;
            values: Values;
            redis: { version6: boolean; usernameLocked: boolean; passwordLocked: boolean; usernameShared: boolean; passwordShared: boolean } | null;
            connection: ConnectionData | null;
            initScripts: InitScriptData[] | null;
            anonymousDataVolume: string | null;
            sqlite: SqliteConnectData | null;
            details: ResourceDetailsData;
            proxyLogs: { container: string; timezone: string | null; maxLines: number; canExportRawLogs: boolean; urls: Record<'logs' | 'copy' | 'download', string> } | null;
            /** ConfigLinkProps::of(): the read-only notice of a resource that coolify.json manages. */
            configLink?: ConfigLink | null;
            urls: Record<'save' | 'public' | 'logDrain' | 'ssl' | 'regenerateSsl' | 'initScriptAdd' | 'initScriptSave' | 'initScriptDelete' | 'sqliteConnect' | 'sqliteUnlink' | 'keepDataVolume', string>;
        };
    } = $props();

    const HIDDEN = 'Hidden (only admins can view)';
    const names: Record<Kind, string> = {
        postgresql: 'PostgreSQL', mysql: 'MySQL', mariadb: 'MariaDB', mongodb: 'MongoDB', redis: 'Redis / Valkey',
        keydb: 'KeyDB', dragonfly: 'Dragonfly', clickhouse: 'ClickHouse', influxdb: 'InfluxDB', sqlite: 'SQLite',
    };
    const imageHelpers: Partial<Record<Kind, string>> = {
        postgresql: 'Use a published PostgreSQL image from Docker Hub.',
        mysql: 'Use a published MySQL image from Docker Hub.',
        mariadb: 'Use a published MariaDB image from Docker Hub.',
        mongodb: 'Use a published MongoDB image from Docker Hub.',
        redis: 'Use a published Redis or Valkey image from Docker Hub, for example valkey/valkey:9-alpine or redis:8.',
        keydb: 'Use a published eqalpha/keydb image from Docker Hub.',
        clickhouse: 'Use a published clickhouse/clickhouse-server image from Docker Hub.',
        influxdb: 'Use a published InfluxDB 2.x image from Docker Hub, for example influxdb:2.10-alpine. InfluxDB 3 is not supported.',
        sqlite: 'Use a published peakimages/sqlite image from Docker Hub.',
    };
    const ports: Record<Kind, string> = {
        postgresql: '5432', mysql: '3306', mariadb: '3306', mongodb: '27017', redis: '6379', keydb: '6379',
        dragonfly: '6379', clickhouse: '8123', influxdb: '8086', sqlite: '',
    };
    /** The custom configuration field of the types that have one. */
    const configFields: Partial<Record<Kind, { field: string; helper: string; label: string; textareaHelper?: string | Snippet; placeholder?: string }>> = {
        postgresql: { field: 'postgresConf', helper: 'Override the PostgreSQL configuration used by this container.', label: 'Custom PostgreSQL configuration' },
        mysql: { field: 'mysqlConf', helper: 'Override the MySQL configuration used by this container.', label: 'Custom MySQL configuration' },
        mariadb: { field: 'mariadbConf', helper: 'Override the MariaDB configuration used by this container.', label: 'Custom MariaDB configuration' },
        mongodb: { field: 'mongoConf', helper: 'Override the MongoDB configuration used by this container.', label: 'Custom MongoDB configuration' },
        redis: {
            field: 'redisConf',
            helper: 'Override only the Redis / Valkey directives you need. All other defaults remain active.',
            label: 'Custom Redis / Valkey configuration',
            textareaHelper: 'Coolify automatically applies requirepass using the password above. If you override requirepass here, keep both values identical.',
            placeholder: '# maxmemory 256mb\n    # maxmemory-policy allkeys-lru\n    # timeout 300',
        },
        keydb: {
            field: 'keydbConf',
            helper: 'Override only the KeyDB directives you need. All other defaults remain active.',
            label: 'Custom KeyDB configuration',
            textareaHelper: keydbConfigLink,
        },
    };

    const kind = $derived(sectionProps.kind);
    const name = $derived(names[kind]);
    const canUpdate = $derived(sectionProps.canUpdate);
    const hidden = $derived(sectionProps.hidden);
    const startedAt = $derived(sectionProps.startedAt);
    const port = $derived(ports[kind]);
    const config = $derived(configFields[kind]);

    // The Livewire properties and their last server snapshot (wire:dirty). A reload of the props (status events,
    // other saves) does not replace values that the user is editing.
    // svelte-ignore state_referenced_locally
    let values = $state<Values>({ ...sectionProps.values });
    // svelte-ignore state_referenced_locally
    let snapshot = $state<Values>({ ...sectionProps.values });
    let errors = $state<Record<string, string>>({});
    let saving = $state(false);
    let publicBusy = $state(false);
    let proxyLogsOpen = $state(false);

    const same = (a: unknown, b: unknown): boolean => (a ?? '') === (b ?? '') || String(a ?? '') === String(b ?? '');
    const isDirty = (field: string): boolean => !same(values[field], snapshot[field]);
    const dirty = $derived(Object.keys(values).some((field) => !same(values[field], snapshot[field])));
    const isPublic = $derived(Boolean(snapshot.isPublic));
    const publicPortBlank = $derived(snapshot.publicPort === null || snapshot.publicPort === '' || snapshot.publicPort === undefined);

    // The listboxes bind strings ('true' / 'false').
    let publicChoice = $state('false');
    let logDrainChoice = $state('false');
    $effect(() => {
        publicChoice = values.isPublic ? 'true' : 'false';
        logDrainChoice = values.isLogDrainEnabled ? 'true' : 'false';
    });

    onMount(() => {
        if (sectionProps.serverMissing) {
            toast('error', 'Error', 'Database destination server is not configured.');
        }
    });

    // StatusInfo (HasDatabaseStatusInfo::getListeners()): DatabaseStatusChanged on the user channel and ServiceChecked on
    // the team channel reload the status-dependent state (SSL and connection). General::databaseProxyStopped(): the
    // stopped TCP proxy brings back the saved public access fields.
    $effect(() => {
        const echo = getEcho();
        const auth = untrack(() => (page.props.auth ?? {}) as { user?: { id: number } | null; team?: { id: number } | null });
        const teamId = resource.teamId ?? auth.team?.id;
        if (!echo) {
            return;
        }
        const refresh = () => router.reload({ only: ['sectionProps'] });
        const proxyStopped = () => router.reload({
            only: ['sectionProps'],
            onSuccess: () => {
                for (const field of ['isPublic', 'publicPort', 'publicPortTimeout']) {
                    if (field in sectionProps.values) {
                        values[field] = sectionProps.values[field];
                        snapshot[field] = sectionProps.values[field];
                    }
                }
            },
        });
        const userChannel = auth.user ? echo.private(`user.${auth.user.id}`) : null;
        const teamChannel = teamId !== undefined ? echo.private(`team.${teamId}`) : null;
        userChannel?.listen('DatabaseStatusChanged', refresh);
        teamChannel?.listen('ServiceChecked', refresh);
        teamChannel?.listen('DatabaseProxyStopped', proxyStopped);
        return () => {
            userChannel?.stopListening('DatabaseStatusChanged', refresh);
            teamChannel?.stopListening('ServiceChecked', refresh);
            teamChannel?.stopListening('DatabaseProxyStopped', proxyStopped);
        };
    });

    function text(field: string): string {
        const value = values[field];
        return value === null || value === undefined ? '' : String(value);
    }

    function setText(field: string, value: string): void {
        values[field] = value;
    }

    async function save(): Promise<void> {
        const sent = { ...values };
        snapshot = { ...sent };
        saving = true;
        const result = await sectionRequest<{ values?: Values }>(sectionProps.urls.save, sent, { reload: ['sectionProps', 'layout'] });
        saving = false;
        errors = result.errors;
        if (result.ok && result.body?.values) {
            values = { ...values, ...result.body.values };
            snapshot = { ...snapshot, ...result.body.values };
        }
    }

    /** Livewire instantSave(): the access switch saves the whole form and starts or stops the TCP proxy. */
    async function togglePublic(choice: unknown): Promise<void> {
        const previous = Boolean(values.isPublic);
        const next = choice === 'true';
        values.isPublic = next;
        const sent = { ...values };
        publicBusy = true;
        const result = await sectionRequest<{ isPublic?: boolean }>(sectionProps.urls.public, sent, { reload: ['sectionProps', 'layout'] });
        publicBusy = false;
        errors = result.errors;
        const saved = typeof result.body?.isPublic === 'boolean' ? result.body.isPublic : previous;
        values.isPublic = saved;
        if (result.ok || Object.keys(result.errors).length) {
            snapshot = { ...sent, isPublic: saved };
        }
        publicChoice = saved ? 'true' : 'false';
    }

    /** Livewire instantSaveAdvanced(): the log drain switch saves the whole form. */
    async function toggleLogDrain(choice: unknown): Promise<void> {
        const previous = Boolean(values.isLogDrainEnabled);
        values.isLogDrainEnabled = choice === 'true';
        const sent = { ...values };
        const result = await sectionRequest<{ isLogDrainEnabled?: boolean }>(sectionProps.urls.logDrain, sent);
        errors = result.errors;
        const saved = typeof result.body?.isLogDrainEnabled === 'boolean' ? result.body.isLogDrainEnabled : previous;
        values.isLogDrainEnabled = saved;
        if (result.ok && saved !== previous) {
            snapshot = { ...sent, isLogDrainEnabled: saved };
        } else {
            snapshot.isLogDrainEnabled = saved;
        }
        logDrainChoice = saved ? 'true' : 'false';
    }

    // The "+ Add" dialog of the initialization scripts.
    let addOpen = $state(false);
    let newFilename = $state('');
    let newContent = $state('');
    let newErrors = $state<Record<string, string>>({});

    async function addInitScript(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        const result = await sectionRequest<{ saved?: boolean }>(sectionProps.urls.initScriptAdd, { new_filename: newFilename, new_content: newContent });
        newErrors = result.errors;
        if (result.body?.saved) {
            newFilename = '';
            newContent = '';
        }
    }

    async function keepDataVolume(): Promise<true> {
        await sectionRequest(sectionProps.urls.keepDataVolume);
        return true;
    }
</script>

{#snippet keydbConfigLink()}
    <a target="_blank" class="underline" href="https://raw.githubusercontent.com/Snapchat/KeyDB/unstable/keydb.conf">View the default KeyDB configuration</a>
{/snippet}

{#snippet field(id: string, label: string, options: { type?: 'text' | 'password' | 'number'; required?: boolean; readonly?: boolean; disabled?: boolean; helper?: string | null; placeholder?: string | null } = {})}
    <Input {id} {label} type={options.type ?? 'text'} required={options.required ?? false} readonly={options.readonly ?? false}
        disabled={(options.disabled ?? false) || !canUpdate} helper={options.helper ?? null} placeholder={options.placeholder ?? null}
        bind:value={() => text(id), (value) => setText(id, String(value ?? ''))}
        dirty={isDirty(id)} error={errors[id] ?? null} />
{/snippet}

{#snippet hiddenField(label: string)}
    <Input {label} disabled value={HIDDEN} />
{/snippet}

{#snippet detailsActions()}
    {#if kind === 'sqlite'}
        <ExperimentalBadge />
    {/if}
    <ModalInput title="Resource details" buttonTitle="Details">
        <ResourceDetails details={sectionProps.details} />
    </ModalInput>
{/snippet}

{#snippet accessActions()}
    {#if isPublic && sectionProps.proxyLogs}
        {@const proxyLogs = sectionProps.proxyLogs}
        <ProcessDialog title="Proxy logs" closeWithX size="xl" bind:open={proxyLogsOpen}>
            {#snippet content()}
                {#if proxyLogsOpen}
                    <LogViewer container={proxyLogs.container} timezone={proxyLogs.timezone} maxLines={proxyLogs.maxLines} urls={proxyLogs.urls} canExportRawLogs={proxyLogs.canExportRawLogs} />
                {/if}
            {/snippet}
            <Button onclick={() => (proxyLogsOpen = true)}>View logs</Button>
        </ProcessDialog>
    {/if}
{/snippet}

{#snippet credentialsCallout()}
    <Callout type="warning" title="Keep credentials synchronized">
        Changing values here does not update {name}. Update {name} first, then synchronize the values here so
        backups and other automations continue working.
    </Callout>
{/snippet}

{#snippet credentials()}
    {#if kind === 'postgresql'}
        <SettingsSubsection id="credentials-section" title="Credentials" helper="Keep these values aligned with the credentials configured inside PostgreSQL.">
            {#if startedAt}{@render credentialsCallout()}{/if}
            <div class="{startedAt ? 'mt-4 ' : ''}grid gap-4 lg:grid-cols-2">
                {@render field('postgresUser', 'Username', { placeholder: 'If empty: postgres' })}
                {#if hidden}
                    {@render hiddenField('Password')}
                {:else}
                    {@render field('postgresPassword', 'Password', { type: 'password', required: true })}
                {/if}
                {@render field('postgresDb', 'Initial database', {
                    placeholder: 'If empty, it will match the username.',
                    readonly: startedAt,
                    helper: startedAt ? 'You can only change this in the database.' : null,
                })}
            </div>
        </SettingsSubsection>
        <SettingsSubsection id="initialization-section" title="Initialization" helper="Configure the options used when PostgreSQL creates its initial data directory.">
            <div class="grid gap-4 lg:grid-cols-2">
                {@render field('postgresInitdbArgs', 'Initial database arguments', {
                    placeholder: 'Leave empty to use the image default.',
                    helper: 'Used only on the first start, when PostgreSQL creates the data directory. To apply a change later, delete the data volume or edit the files in the database.',
                })}
                {@render field('postgresHostAuthMethod', 'Host authentication method', {
                    placeholder: 'Leave empty to use the image default.',
                    helper: 'Used only on the first start, when PostgreSQL creates the data directory. To apply a change later, delete the data volume or edit the files in the database.',
                })}
            </div>
        </SettingsSubsection>
    {:else if kind === 'mysql' || kind === 'mariadb'}
        {@const prefix = kind}
        <SettingsSubsection id="credentials-section" title="Credentials" helper="Keep these values aligned with the credentials configured inside {name}.">
            {#if startedAt}{@render credentialsCallout()}{/if}
            <div class="{startedAt ? 'mt-4 ' : ''}grid gap-4 lg:grid-cols-2">
                {#if hidden}
                    {@render hiddenField('Root password')}
                {:else}
                    {@render field(`${prefix}RootPassword`, 'Root password', { type: 'password', required: startedAt })}
                {/if}
                {@render field(`${prefix}User`, 'Normal user', { required: true })}
                {#if hidden}
                    {@render hiddenField('Normal user password')}
                {:else}
                    {@render field(`${prefix}Password`, 'Normal user password', { type: 'password', required: true })}
                {/if}
                {@render field(`${prefix}Database`, 'Initial database', {
                    placeholder: 'If empty, it will match the normal user.',
                    readonly: startedAt,
                    helper: startedAt ? 'You can only change this in the database.' : null,
                })}
            </div>
        </SettingsSubsection>
    {:else if kind === 'mongodb'}
        <SettingsSubsection id="credentials-section" title="Credentials" helper="Keep these values aligned with the credentials configured inside MongoDB.">
            {#if startedAt}{@render credentialsCallout()}{/if}
            <div class="{startedAt ? 'mt-4 ' : ''}grid gap-4 lg:grid-cols-2">
                {@render field('mongoInitdbRootUsername', startedAt ? 'Initial username' : 'Username', { placeholder: 'If empty: root', required: !startedAt })}
                {#if hidden}
                    {@render hiddenField('Password')}
                {:else}
                    {@render field('mongoInitdbRootPassword', startedAt ? 'Initial password' : 'Password', { type: 'password', required: true })}
                {/if}
                {@render field('mongoInitdbDatabase', startedAt ? 'Initial database' : 'Database', {
                    placeholder: 'If empty, it will match the username.',
                    readonly: startedAt,
                    required: !startedAt,
                    helper: startedAt ? 'You can only change this in the database.' : null,
                })}
            </div>
        </SettingsSubsection>
    {:else if kind === 'redis' && sectionProps.redis}
        {@const redis = sectionProps.redis}
        <SettingsSubsection id="credentials-section" title="Credentials" helper="Keep these values aligned with the credentials configured inside Redis / Valkey.">
            <Callout type="warning" title={startedAt ? 'Keep credentials synchronized' : 'Verify the initial credentials'}>
                {#if startedAt}
                    Changing values here does not update Redis. Update Redis first, then synchronize the values here so
                    automations continue working.
                {:else}
                    These values can only be changed here before the first start.
                {/if}
            </Callout>
            <div class="mt-4 grid gap-4 lg:grid-cols-2">
                {#if redis.version6 && redis.usernameLocked}
                    <Input label="Username" disabled value="Locked (shown once)" helper="REDIS_USERNAME is locked. Its value is never shown again." />
                {:else if redis.version6}
                    {@render field('redisUsername', 'Username', {
                        required: !startedAt,
                        helper: startedAt ? 'You can only change this in the database.' : 'Shared REDIS_USERNAME values make this field read-only.',
                        disabled: !startedAt && redis.usernameShared,
                    })}
                {/if}
                {#if hidden}
                    {@render hiddenField('Password')}
                {:else if redis.passwordLocked}
                    <Input label="Password" disabled value="Locked (shown once)" helper="REDIS_PASSWORD is locked. Its value is never shown again." />
                {:else}
                    {@render field('redisPassword', 'Password', {
                        type: 'password',
                        required: !startedAt,
                        helper: startedAt ? 'You can only change this in the database.' : 'Shared REDIS_PASSWORD values make this field read-only.',
                        disabled: !startedAt && redis.passwordShared,
                    })}
                {/if}
            </div>
        </SettingsSubsection>
    {:else if kind === 'keydb' || kind === 'dragonfly'}
        {@const passwordField = `${kind}Password`}
        <SettingsSubsection id="credentials-section" title="Credentials"
            helper={kind === 'keydb' ? 'Keep this value aligned with the password configured inside KeyDB.' : 'Keep these values aligned with the credentials configured inside Dragonfly.'}>
            {#if startedAt}
                {#if hidden}
                    {@render hiddenField('Password')}
                {:else}
                    {@render field(passwordField, 'Password', { type: 'password', required: true, readonly: true, helper: 'You can only change this in the database.' })}
                {/if}
            {:else}
                <Callout type="warning" title="Verify the initial credentials">
                    You can only change this password here before the first start. Later changes must be made inside the
                    database.
                </Callout>
                <div class="mt-4">
                    {#if hidden}
                        {@render hiddenField('Password')}
                    {:else}
                        {@render field(passwordField, 'Password', { type: 'password', required: true })}
                    {/if}
                </div>
            {/if}
        </SettingsSubsection>
    {:else if kind === 'clickhouse'}
        <SettingsSubsection id="credentials-section" title="Credentials" helper="Keep these values aligned with the credentials configured inside ClickHouse.">
            {#if !startedAt}
                <Callout type="warning" title="Verify the initial credentials">
                    You can only change these credentials here before the first start. Later changes must be made inside
                    the database.
                </Callout>
            {/if}
            <div class="{!startedAt ? 'mt-4 ' : ''}grid gap-4 lg:grid-cols-2">
                {@render field('clickhouseAdminUser', startedAt ? 'Initial username' : 'Username', { placeholder: 'If empty: clickhouse', readonly: startedAt, required: true })}
                {#if hidden}
                    {@render hiddenField('Password')}
                {:else}
                    {@render field('clickhouseAdminPassword', startedAt ? 'Initial password' : 'Password', {
                        type: 'password',
                        required: true,
                        readonly: startedAt,
                        helper: startedAt ? 'You can only change this in the database.' : null,
                    })}
                {/if}
            </div>
        </SettingsSubsection>
    {:else if kind === 'influxdb'}
        <SettingsSubsection id="credentials-section" title="Credentials" helper="InfluxDB creates the user, organization, bucket, and admin token from these values on the first start.">
            {#if !startedAt}
                <Callout type="warning" title="Verify the initial credentials">
                    You can only change these values here before the first start. Later changes must be made inside
                    InfluxDB. Backups and restores use the admin token and bucket from the first start.
                </Callout>
            {/if}
            <div class="{!startedAt ? 'mt-4 ' : ''}grid gap-4 lg:grid-cols-2">
                {@render field('influxdbAdminUser', startedAt ? 'Initial username' : 'Username', { readonly: startedAt, required: true })}
                {#if hidden}
                    {@render hiddenField('Password')}
                    {@render hiddenField('Admin token')}
                {:else}
                    {@render field('influxdbAdminPassword', startedAt ? 'Initial password' : 'Password', {
                        type: 'password',
                        required: true,
                        readonly: startedAt,
                        helper: startedAt ? 'You can only change this in InfluxDB.' : null,
                    })}
                    {@render field('influxdbAdminToken', startedAt ? 'Initial admin token' : 'Admin token', {
                        type: 'password',
                        required: true,
                        readonly: startedAt,
                        helper: 'The operator token for the HTTP API. Backups and restores use it.',
                    })}
                {/if}
                {@render field('influxdbOrg', startedAt ? 'Initial organization' : 'Organization', { readonly: startedAt, required: true })}
                {@render field('influxdbBucket', startedAt ? 'Initial bucket' : 'Bucket', {
                    readonly: startedAt,
                    required: true,
                    helper: 'Scheduled backups and restores use this bucket.',
                })}
            </div>
        </SettingsSubsection>
    {:else if kind === 'sqlite'}
        <SettingsSubsection id="database-files-section" title="Database files" helper="Applications use these databases by mounting the data volume.">
            <div class="grid gap-4 lg:grid-cols-2">
                {@render field('sqliteDatabases', 'File names', {
                    placeholder: 'database.sqlite',
                    required: true,
                    helper: 'Comma-separated file names. Missing files are created in the data volume on the next start. Removing a name does not delete its file. Backups restore into the first file.',
                })}
            </div>
        </SettingsSubsection>
    {/if}
{/snippet}

{#snippet dockerOptions()}
    {#if hidden}
        {@render hiddenField('Custom Docker options')}
    {:else}
        {@render field('customDockerRunOptions', 'Custom Docker options', {
            helper: 'Add supported docker run options used when the container starts. Unsupported options can interfere with Coolify automation.',
            placeholder: '--cap-add SYS_ADMIN --device=/dev/fuse',
        })}
    {/if}
{/snippet}

{#snippet logDelivery()}
    <SettingsSubsection id="log-delivery-section" title="Log delivery" helper="Forward container logs to the drain configured on the server.">
        <Listbox id="isLogDrainEnabled" label="Log drain" bind:value={logDrainChoice as never} disabled={!canUpdate}
            options={[{ value: 'false', label: 'Do not forward logs' }, { value: 'true', label: 'Forward logs to the server drain' }]}
            onchange={toggleLogDrain} />
    </SettingsSubsection>
{/snippet}

<div class="application-settings-form{kind === 'postgresql' ? ' flex flex-col gap-6' : ''}">
    <form onsubmit={(event) => { event.preventDefault(); save(); }} class="flex flex-col gap-6">
        <ReadonlyNotice configLink={sectionProps.configLink} />
        <UnsavedBar {dirty} {saving} onsave={save} />

        {#if kind === 'clickhouse' && sectionProps.anonymousDataVolume}
            {@const volume = sectionProps.anonymousDataVolume}
            <Callout type="danger" title="Current data is not in the data volume">
                <p>Because of a bug in older Coolify versions, a file mount removed the data volume. This database
                    keeps its current data in the unnamed Docker volume <code>{volume}</code>.
                    Starting or restarting it is blocked, because it would use the data volume and the current data
                    would seem lost.</p>
                <p class="mt-2">An admin can click "Keep current data" to use this volume as the data volume. The previous data
                    volume is not used anymore, but stays on the server. It can contain data from before the file
                    mount was added.</p>
                {#if canUpdate}
                    <div class="mt-3">
                        <ModalConfirmation title="Keep current data?" buttonTitle="Keep current data"
                            actions={[
                                `Use the unnamed volume ${volume} as the data volume of this database.`,
                                'Starts and restarts are allowed again and keep the current data.',
                                'The previous data volume stays on the server and is not used anymore.',
                            ]} confirmWithText={false} confirmWithPassword={false}
                            step2ButtonText="Keep current data" onsubmit={keepDataVolume} />
                    </div>
                {/if}
            </Callout>
        {/if}

        <SettingsSection id="database-details-section" title="Database details"
            description={kind === 'sqlite'
                ? 'Manage the identity, container image, and database files of this SQLite database.'
                : `Manage the identity, container image, and credentials of this ${name} database.`}
            actions={detailsActions}>
            <div class="grid gap-4 lg:grid-cols-2">
                {@render field('name', 'Name')}
                {@render field('description', 'Description')}
                <div class="lg:col-span-2">
                    {@render field('image', 'Image', { required: true, helper: imageHelpers[kind] ?? null })}
                </div>
            </div>
            {@render credentials()}
        </SettingsSection>

        {#if kind === 'sqlite' && sectionProps.sqlite}
            <SqliteConnect sqlite={sectionProps.sqlite} {canUpdate}
                urls={{ connect: sectionProps.urls.sqliteConnect, unlink: sectionProps.urls.sqliteUnlink }} />
        {/if}

        {#if kind !== 'sqlite'}
            <SettingsSection id="access-section" title="Access"
                description="How applications and clients connect to this database, and whether it is reachable from the internet."
                actions={accessActions}>
                <SettingsSubsection id="connection-section" title="Connection" helper="Use these URLs to connect to the database." first>
                    {#if sectionProps.connection}
                        <Connection connection={sectionProps.connection} {hidden} {canUpdate}
                            urls={{ ssl: sectionProps.urls.ssl, regenerateSsl: sectionProps.urls.regenerateSsl }} />
                    {/if}
                </SettingsSubsection>
                <SettingsSubsection id="public-access-section" title="Public access" helper="Expose this database through the managed TCP proxy." class="relative">
                    <TableLoading loading={publicBusy} text="Updating public access..." />
                    <div class="grid gap-4 lg:grid-cols-2">
                        <div>
                            <Listbox id="isPublic" label="Access" bind:value={publicChoice as never} disabled={!canUpdate}
                                options={[
                                    { value: 'false', label: 'Private' },
                                    { value: 'true', label: publicPortBlank ? 'Public through TCP proxy (set public port first)' : 'Public through TCP proxy', disabled: publicPortBlank },
                                ]}
                                onchange={togglePublic} />
                        </div>
                        {@render field('publicPort', 'Public port', { type: 'number', placeholder: port, disabled: isPublic })}
                        {@render field('publicPortTimeout', 'Proxy timeout', { type: 'number', placeholder: '3600', disabled: isPublic, helper: 'Timeout in seconds. The default is 3600.' })}
                        {@render field('portsMappings', 'Port mappings', {
                            placeholder: `3000:${port}`,
                            helper: `Comma-separated host-to-container mappings, for example 3000:${port}.`,
                        })}
                    </div>
                </SettingsSubsection>
            </SettingsSection>
        {/if}

        <SettingsSection id="container-section" title="Container"
            description={config ? 'Docker options, configuration, and log forwarding for the database container.' : 'Docker options and log forwarding for the database container.'}>
            {@render dockerOptions()}
            {#if config}
                <SettingsSubsection id="configuration-section" title="Configuration" helper={config.helper}>
                    {#if hidden}
                        {@render hiddenField(config.label)}
                    {:else}
                        <Textarea id={config.field} label={config.label} rows={10} placeholder={config.placeholder ?? ''}
                            helper={config.textareaHelper ?? null} disabled={!canUpdate}
                            bind:value={() => text(config.field), (value) => setText(config.field, String(value ?? ''))}
                            dirty={isDirty(config.field)} error={errors[config.field] ?? null} />
                    {/if}
                </SettingsSubsection>
            {/if}
            {@render logDelivery()}
        </SettingsSection>
    </form>

    {#if kind === 'postgresql'}
        <SettingsSection id="initialization-scripts-section" title="Initialization scripts"
            description="Run SQL files in order when PostgreSQL initializes for the first time." flush>
            {#snippet actions()}
                {#if canUpdate}
                    <ModalInput buttonTitle="+ Add" title="New initialization script" bind:open={addOpen}>
                        <form class="flex w-full flex-col gap-4" onsubmit={addInitScript}>
                            <Input placeholder="create_test_db.sql" id="new_filename" label="Filename" required bind:value={newFilename} error={newErrors.new_filename ?? null} />
                            <Textarea rows={16} placeholder="CREATE DATABASE test;" id="new_content" label="Content" required bind:value={newContent} error={newErrors.new_content ?? null} />
                            <div class="flex justify-end border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                                <Button type="submit">Add script</Button>
                            </div>
                        </form>
                    </ModalInput>
                {/if}
            {/snippet}
            <div class="divide-y divide-neutral-200 dark:divide-border-subtle">
                {#if hidden}
                    <Empty title="Hidden (only admins can view)" description="Initialization scripts can contain credentials." />
                {:else}
                    {#each sectionProps.initScripts ?? [] as script (script.filename)}
                        <InitScript {script} urls={{ save: sectionProps.urls.initScriptSave, delete: sectionProps.urls.initScriptDelete }} />
                    {:else}
                        <Empty title="No initialization scripts" description="Add a SQL file to run during the first PostgreSQL initialization." />
                    {/each}
                {/if}
            </div>
        </SettingsSection>
    {/if}
</div>

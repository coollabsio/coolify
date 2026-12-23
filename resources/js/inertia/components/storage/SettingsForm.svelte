<script lang="ts" module>
    import type { DomainParts } from '@/components/ui/DomainInput.svelte';
    import type { ListboxOption } from '@/components/ui/Listbox.svelte';

    /** StorageShowController::formState(): the Livewire properties of Livewire\Storage\Form. */
    export type StorageForm = {
        name: string | null;
        description: string | null;
        endpoint: string;
        endpointParts: DomainParts;
        serverParts: { host: string; port: string | number | null; path: string };
        bucket: string | null;
        region: string;
        usePathStyleEndpoint: boolean;
        usePathStyleEndpointChanged: boolean;
        skipTlsVerification: boolean;
        key: string;
        /** A new secret; the saved one never comes to the browser. */
        secret: string;
        hasSavedSecret: boolean;
        privateKeyId: number | null;
        sftpAuth: string;
        isUsable: boolean | null;
    };

    export type StorageInfo = { uuid: string; name: string; type: string; typeLabel: string; isS3: boolean; defaultPort: number | null };
    export type HostKey = { fingerprint: string | null; saved: boolean };
    export type PrivateKeyOption = ListboxOption & { publicKey: string | null };
</script>

<script lang="ts">
    // livewire/storage/form.blade.php (Livewire\Storage\Form): the settings of a backup storage. Save and
    // "Validate connection" post the form to StorageShowController. Like Livewire, the endpoint and the SFTP login
    // listboxes send the form at once ($commit / live), so they do not count as unsaved changes.
    import { requestJson, showToasts, type ServerToast } from '@/components/server/api';
    import Button from '@/components/ui/Button.svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import CopyInput from '@/components/ui/CopyInput.svelte';
    import DomainInput from '@/components/ui/DomainInput.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';

    let { storage, form: initialForm, hostKey: initialHostKey, privateKeys, virtualHostedStyleHostSuffixes, can, urls, onsaved }: {
        storage: StorageInfo;
        form: StorageForm;
        hostKey: HostKey;
        privateKeys: PrivateKeyOption[];
        virtualHostedStyleHostSuffixes: string[];
        can: { update: boolean; validateConnection: boolean };
        urls: { update: string; testConnection: string; resetHostKey: string };
        /** After a save: the new name and the connection status. */
        onsaved: (name: string | null, isUsable: boolean | null) => void;
    } = $props();

    const clone = (value: StorageForm): StorageForm => JSON.parse(JSON.stringify(value));

    // svelte-ignore state_referenced_locally
    let form = $state(clone(initialForm));
    // The form as the server last saw it (the Livewire snapshot that wire:dirty compares with).
    // svelte-ignore state_referenced_locally
    let snapshot = $state(clone(initialForm));
    // svelte-ignore state_referenced_locally
    let hostKey = $state(initialHostKey);
    // updatedEndpointParts(): the URL parts replace the endpoint once the user changes them.
    let endpointPartsChanged = $state(false);
    let saving = $state(false);
    let testing = $state(false);
    let resetting = $state(false);

    const isSftp = $derived(storage.type === 'sftp');
    const hidden = $derived(!can.update);
    const publicKey = $derived(form.sftpAuth === 'key' ? (privateKeys.find((key) => key.value === form.privateKeyId)?.publicKey ?? null) : null);

    // A number input binds '' as null, so the ports compare as text.
    const parts = (value: Record<string, unknown>) => Object.fromEntries(Object.entries(value).map(([key, part]) => [key, String(part ?? '')]));
    const tracked = (value: StorageForm) => JSON.stringify([value.name ?? '', value.description ?? '', parts(value.endpointParts), parts(value.serverParts), value.bucket ?? '', value.region, value.key, value.secret,
        value.usePathStyleEndpoint, value.skipTlsVerification, value.sftpAuth, value.privateKeyId]);
    const dirty = $derived(tracked(form) !== tracked(snapshot));
    const isDirty = (field: 'name' | 'description' | 'bucket' | 'region' | 'key' | 'secret'): boolean => (form[field] ?? '') !== (snapshot[field] ?? '');

    function setStatus(isUsable: boolean | null): void {
        form.isUsable = isUsable;
        window.dispatchEvent(new CustomEvent('storage-status-changed', { detail: { isUsable } }));
    }

    /** A Livewire request sends every deferred change, so the server snapshot is the whole form after it. */
    function commit(): Record<string, unknown> {
        snapshot = clone(form);
        return {
            name: form.name,
            description: form.description,
            endpointParts: endpointPartsChanged ? form.endpointParts : null,
            serverParts: form.serverParts,
            bucket: form.bucket,
            region: form.region,
            usePathStyleEndpoint: form.usePathStyleEndpoint,
            skipTlsVerification: form.skipTlsVerification,
            key: form.key,
            secret: form.secret,
            sftpAuth: form.sftpAuth,
            privateKeyId: form.privateKeyId,
        };
    }

    /** updatedEndpointParts(): the URL style follows the provider until the user changes it. */
    function endpointChanged(): void {
        endpointPartsChanged = true;
        if (!form.usePathStyleEndpointChanged) {
            const { scheme, host } = form.endpointParts;
            let hostname = '';
            try {
                hostname = new URL(`${scheme}://${host.trim()}`).hostname.toLowerCase();
            } catch {
                hostname = host.trim().toLowerCase();
            }
            form.usePathStyleEndpoint = !virtualHostedStyleHostSuffixes.some((suffix) => hostname === suffix || hostname.endsWith(`.${suffix}`));
        }
        commit();
    }

    async function save(): Promise<void> {
        const data = commit();
        saving = true;
        const body = await requestJson<{ ok: boolean; name?: string; isUsable?: boolean; hasSavedSecret?: boolean; usePathStyleEndpoint?: boolean; form?: StorageForm; hostKey: HostKey; toasts: ServerToast[] }>(
            urls.update, { method: 'POST', data },
        );
        saving = false;
        if (!body) {
            return;
        }
        hostKey = body.hostKey;
        if (body.ok) {
            form.secret = '';
            form.hasSavedSecret = body.hasSavedSecret ?? form.hasSavedSecret;
            form.usePathStyleEndpoint = body.usePathStyleEndpoint ?? form.usePathStyleEndpoint;
            form.isUsable = body.isUsable ?? true;
            snapshot = clone(form);
            onsaved(body.name ?? form.name, form.isUsable);
            window.dispatchEvent(new CustomEvent('name-changed', { detail: { uuid: storage.uuid, name: body.name } }));
        } else if (body.form) {
            // The model is refreshed after the rollback, so the form shows the saved values again.
            form = clone(body.form);
            snapshot = clone(body.form);
            endpointPartsChanged = false;
        }
        showToasts(body.toasts);
    }

    async function testConnection(): Promise<void> {
        const data = commit();
        testing = true;
        const body = await requestJson<{ isUsable: boolean | null; usePathStyleEndpoint: boolean | null; hostKey?: HostKey; toasts: ServerToast[] }>(
            urls.testConnection, { method: 'POST', data },
        );
        testing = false;
        if (!body) {
            return;
        }
        if (body.usePathStyleEndpoint !== null) {
            form.usePathStyleEndpoint = body.usePathStyleEndpoint;
            snapshot.usePathStyleEndpoint = body.usePathStyleEndpoint;
        }
        if (body.hostKey) {
            hostKey = body.hostKey;
        }
        setStatus(body.isUsable);
        showToasts(body.toasts);
    }

    async function resetHostKey(): Promise<void> {
        commit();
        resetting = true;
        const body = await requestJson<{ isUsable: boolean; hostKey: HostKey; toasts: ServerToast[] }>(urls.resetHostKey, { method: 'POST' });
        resetting = false;
        if (!body) {
            return;
        }
        hostKey = body.hostKey;
        setStatus(false);
        showToasts(body.toasts);
    }
</script>

<form class="application-settings-form" onsubmit={(event) => { event.preventDefault(); save(); }}>
    <UnsavedBar {dirty} {saving} onsave={save} />

    <SettingsSection title="General"
        description="{storage.isS3 ? 'S3-compatible destination' : `${storage.typeLabel} destination`} used by database and volume backups.">
        {#snippet actions()}
            {#if can.validateConnection}
                <Button type="button" onclick={testConnection} loading={testing}>
                    <Reicon name="check-circle" class="size-3.5" />
                    Validate connection
                </Button>
            {/if}
        {/snippet}

        <div class="grid gap-4 lg:grid-cols-2">
            <Input id="name" label="Name" bind:value={form.name} disabled={!can.update} dirty={isDirty('name')} />
            <Input id="description" label="Description" bind:value={form.description} disabled={!can.update} dirty={isDirty('description')} />
            <Input label="Type" value={storage.typeLabel} disabled
                helper="The type cannot change after creation. Create a new storage for another type." />
            <div></div>
            {#if storage.isS3}
                <div class="lg:col-span-2">
                    {#if can.update}
                        <div>
                            <DomainInput id="endpointParts" bind:parts={form.endpointParts} hostLabel="Host"
                                hostPlaceholder="minio.internal or 192.168.1.50" onchange={endpointChanged} />
                        </div>
                    {:else}
                        <Input label="Endpoint" value={form.endpoint} disabled />
                    {/if}
                </div>
                <Input id="bucket" label="Bucket" required bind:value={form.bucket} disabled={!can.update} dirty={isDirty('bucket')} />
                <Input id="region" label="Region" required bind:value={form.region} disabled={!can.update} dirty={isDirty('region')} />
                {#if hidden}
                    <Input label="Access key" disabled value="Hidden (only admins can view)" />
                    <Input label="Secret key" disabled value="Hidden (only admins can view)" />
                {:else}
                    <Input id="key" type="password" label="Access key" required bind:value={form.key} dirty={isDirty('key')} />
                    <Input id="secret" type="password" label="Secret key" required={!form.hasSavedSecret} bind:value={form.secret} dirty={isDirty('secret')}
                        placeholder={form.hasSavedSecret ? 'Saved. Leave empty to keep it.' : ''} />
                {/if}
                <Checkbox id="usePathStyleEndpoint" label="Use path-style URLs" bind:checked={form.usePathStyleEndpoint} disabled={!can.update}
                    onchange={() => (form.usePathStyleEndpointChanged = true)}
                    helper="Turn this off for providers that only accept virtual-hosted-style URLs (bucket.endpoint). Coolify turns it off for Alibaba Cloud OSS, Tencent Cloud COS, and Volcengine TOS, and when the provider rejects path-style URLs." />
                <Checkbox id="skipTlsVerification" label="Skip TLS certificate verification" bind:checked={form.skipTlsVerification} disabled={!can.update}
                    helper="Turn this on only for an endpoint with a self-signed or private CA certificate. Coolify and the backup helper then accept any certificate, so an attacker on the network path can read or change your backups. Browsers that download files from this storage must still trust the certificate." />
            {:else}
                <div class="lg:col-span-2">
                    {#if storage.type === 'webdav'}
                        {#if can.update}
                            <DomainInput id="endpointParts" bind:parts={form.endpointParts} hostLabel="Host" onchange={() => { endpointPartsChanged = true; }}
                                hostPlaceholder="cloud.example.com" portPlaceholder="443"
                                pathPlaceholder="/remote.php/dav/files/USER/backups"
                                pathHelper="The path of the backup directory on the WebDAV server, for example /remote.php/dav/files/USER/backups for Nextcloud." />
                        {:else}
                            <Input label="URL" value={form.endpoint} disabled />
                        {/if}
                    {:else}
                        <!-- livewire/storage/server-endpoint-fields.blade.php -->
                        <div class="grid gap-4 sm:grid-cols-[minmax(0,1fr)_8rem]">
                            <div class="min-w-0">
                                <div class="mb-1.5 flex h-4 w-full items-center gap-1.5">
                                    <label for="serverParts-host" class="mb-0! flex items-center gap-1.5 leading-4">
                                        Host <span class="text-helper">*</span>
                                    </label>
                                </div>
                                <input id="serverParts-host" type="text" class="input" bind:value={form.serverParts.host}
                                    placeholder="backup.example.com or 192.168.1.50" autocomplete="off" required disabled={!can.update} />
                            </div>
                            <div class="min-w-0">
                                <div class="mb-1.5 flex h-4 w-full items-center gap-1.5">
                                    <label for="serverParts-port" class="mb-0! flex items-center gap-1.5 leading-4">Port</label>
                                </div>
                                <input id="serverParts-port" type="number" class="input" bind:value={form.serverParts.port}
                                    placeholder={String(storage.defaultPort ?? '')} min="1" max="65535" inputmode="numeric" disabled={!can.update} />
                            </div>
                            <div class="min-w-0 sm:col-span-2">
                                <div class="mb-1.5 flex h-4 w-full items-center gap-1.5">
                                    <label for="serverParts-path" class="mb-0! flex items-center gap-1.5 leading-4">Directory</label>
                                </div>
                                <input id="serverParts-path" type="text" class="input" bind:value={form.serverParts.path}
                                    placeholder="backups/coolify" autocomplete="off" disabled={!can.update} />
                                <p class="mt-1 text-[12px] text-neutral-500 dark:text-fg-dim">
                                    Absolute path from the root of the server, also without a leading slash. For example, home/backups on a
                                    Hetzner Storage Box, where only home is writable. Leave it empty to use the login directory.
                                </p>
                            </div>
                        </div>
                    {/if}
                </div>
                {#if hidden}
                    <Input label="Username" disabled value="Hidden (only admins can view)" />
                    <Input label="Password" disabled value="Hidden (only admins can view)" />
                {:else if isSftp}
                    <Input id="key" label="Username" required autocomplete="off" bind:value={form.key} dirty={isDirty('key')} />
                    <div class="lg:col-span-2">
                        <!-- livewire/storage/sftp-login-fields.blade.php -->
                        <div class="grid gap-4 lg:grid-cols-2">
                            <Listbox required id="sftpAuth" label="Authentication" bind:value={form.sftpAuth} onchange={() => { commit(); }} options={[
                                { value: 'key', label: 'Private key' },
                                { value: 'password', label: 'Password' },
                            ]} />
                            {#if form.sftpAuth === 'key'}
                                <Listbox required id="privateKeyId" label="Private key" bind:value={form.privateKeyId} onchange={() => { commit(); }}
                                    options={privateKeys} placeholder="Select a private key"
                                    emptyText="No private keys yet. Add one under Keys & Tokens." />
                                {#if publicKey}
                                    <div class="lg:col-span-2">
                                        <CopyInput label="Public key" text={publicKey} />
                                        <p class="mt-1 text-[12px] text-neutral-500 dark:text-fg-dim">
                                            Add this line to ~/.ssh/authorized_keys of the user on the SFTP server.
                                        </p>
                                    </div>
                                {/if}
                            {:else}
                                <Input id="secret" type="password" label="Password" required={!form.hasSavedSecret} bind:value={form.secret} dirty={isDirty('secret')}
                                    placeholder={form.hasSavedSecret ? 'Saved. Leave empty to keep it.' : ''} />
                            {/if}
                        </div>
                    </div>
                {:else}
                    <Input id="key" label="Username" required autocomplete="off" bind:value={form.key} dirty={isDirty('key')} />
                    <Input id="secret" type="password" label="Password" required={!form.hasSavedSecret} bind:value={form.secret} dirty={isDirty('secret')}
                        placeholder={form.hasSavedSecret ? 'Saved. Leave empty to keep it.' : ''} />
                {/if}
                {#if isSftp}
                    <div class="flex items-end gap-2 lg:col-span-2">
                        <Input label="Host key fingerprint" disabled value={hostKey.fingerprint ?? 'Not saved yet. Validate the connection to save it.'}
                            helper="Coolify saves the host key of the server when you validate the connection, and refuses the server when the key changes. Backups do not save a new key. Reset it only when you know why the key changed." />
                        {#if can.update && hostKey.saved}
                            <Button type="button" onclick={resetHostKey} loading={resetting}>Reset host key</Button>
                        {/if}
                    </div>
                {/if}
            {/if}
        </div>
    </SettingsSection>
</form>

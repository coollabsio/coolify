<script lang="ts" module>
    import type { ListboxOption } from '@/components/ui/Listbox.svelte';

    export type CreateStorageProps = {
        url: string;
        /** The team the form was opened for. The server refuses the form after a team switch. */
        teamId: number;
        types: ListboxOption[];
        virtualHostedStyleHostSuffixes: string[];
    };

    export type PrivateKeyOption = ListboxOption & { publicKey: string | null };
</script>

<script lang="ts">
    // livewire/storage/create.blade.php: the "New storage" form. StorageController::store() validates it,
    // tests the connection, and redirects to the new storage. Like Livewire, a failure is only an error toast,
    // without field errors. With `onredirect` (the "New S3 storage" dialog of the global search) the form is sent as
    // JSON, so a failure keeps the dialog open, and `onredirect` opens the new storage.
    import { router, useForm } from '@inertiajs/svelte';
    import { sendSourceAction } from '@/components/source/api';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import CopyButton from '@/components/ui/CopyButton.svelte';
    import DomainInput from '@/components/ui/DomainInput.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';

    let { create, privateKeys, onredirect }: {
        create: CreateStorageProps;
        privateKeys: PrivateKeyOption[] | undefined;
        onredirect?: (url: string) => void;
    } = $props();

    const form = useForm({
        // svelte-ignore state_referenced_locally (the team at the time the page opened)
        teamId: create.teamId,
        type: 's3',
        name: '',
        description: '',
        region: 'us-east-1',
        key: '',
        secret: '',
        bucket: '',
        endpointParts: { scheme: 'https', host: '', port: '' as string | number | null, path: '' },
        serverParts: { host: '', port: '' as string | number | null, path: '' },
        usePathStyleEndpoint: true,
        skipTlsVerification: false,
        sftpAuth: 'password',
        privateKeyId: null as number | null,
    });

    // The URL style follows the provider until the user changes it (S3Storage::detectPathStyleEndpoint).
    let usePathStyleEndpointChanged = false;

    const publicKey = $derived(
        form.type === 'sftp' && form.sftpAuth === 'key'
            ? (privateKeys?.find((key) => key.value === form.privateKeyId)?.publicKey ?? null)
            : null,
    );

    function typeChanged(type: string | number): void {
        if (type === 'sftp' && privateKeys === undefined) {
            router.reload({ only: ['privateKeys'] });
        }
    }

    function endpointChanged(): void {
        if (usePathStyleEndpointChanged) {
            return;
        }
        const { scheme, host } = form.endpointParts;
        let hostname = '';
        try {
            hostname = new URL(`${scheme}://${host.trim()}`).hostname.toLowerCase();
        } catch {
            hostname = host.trim().toLowerCase();
        }
        form.usePathStyleEndpoint = !create.virtualHostedStyleHostSuffixes.some(
            (suffix) => hostname === suffix || hostname.endsWith(`.${suffix}`),
        );
    }

    let sending = $state(false);
    const processing = $derived(form.processing || sending);

    // Livewire\Storage\Create: a failed create of another type than S3 (not a validation error) clears the S3-only fields.
    function resetS3Fields(): void {
        form.bucket = '';
        form.region = 'us-east-1';
        form.skipTlsVerification = false;
    }

    async function sendJson(redirect: (url: string) => void): Promise<void> {
        sending = true;
        const answer = await sendSourceAction(create.url, form.data());
        sending = false;
        if (typeof answer?.body.redirect === 'string') {
            redirect(answer.body.redirect);
        } else if (answer?.body.resetS3Fields === true) {
            resetS3Fields();
        }
    }

    function submit(event: SubmitEvent): void {
        event.preventDefault();
        if (processing) {
            return;
        }
        if (onredirect) {
            void sendJson(onredirect);
            return;
        }
        form.post(create.url, {
            preserveScroll: true,
            preserveState: true,
            onSuccess: (page) => {
                if ((page as { flash?: Record<string, unknown> }).flash?.resetS3Fields) {
                    resetS3Fields();
                }
            },
        });
    }
</script>

<div class="w-full">
    <div class="mb-4">For more details, please visit the <a class="underline dark:text-brand-light"
            href="https://coolify.io/docs/knowledge-base/s3/introduction" target="_blank">Coolify Docs</a>.</div>
    <form class="flex flex-col gap-2" onsubmit={submit}>
        <div class="w-64">
            <Listbox required id="type" label="Type" options={create.types} bind:value={form.type} onchange={typeChanged} />
        </div>
        <div class="flex gap-2">
            <Input required label="Name" id="name" bind:value={form.name} />
            <Input label="Description" id="description" bind:value={form.description} />
        </div>
        {#if form.type === 's3'}
            <div>
                <DomainInput id="endpointParts" bind:parts={form.endpointParts} hostLabel="Host"
                    hostPlaceholder="minio.internal or 192.168.1.50" onchange={endpointChanged} />
            </div>
            <div class="flex gap-2">
                <Input required label="Bucket" id="bucket" bind:value={form.bucket} />
                <Input required helper="Region only required for AWS. Leave it as-is for other providers."
                    label="Region" id="region" bind:value={form.region} />
            </div>
            <div class="flex gap-2">
                <Input required type="password" label="Access Key" id="key" bind:value={form.key} />
                <Input required type="password" label="Secret Key" id="secret" bind:value={form.secret} />
            </div>
            <div class="w-64">
                <Checkbox id="usePathStyleEndpoint" label="Use path-style URLs" bind:checked={form.usePathStyleEndpoint}
                    onchange={() => (usePathStyleEndpointChanged = true)}
                    helper="Turn this off for providers that only accept virtual-hosted-style URLs (bucket.endpoint). Coolify turns it off for Alibaba Cloud OSS, Tencent Cloud COS, and Volcengine TOS, and when the provider rejects path-style URLs." />
                <Checkbox id="skipTlsVerification" label="Skip TLS certificate verification" bind:checked={form.skipTlsVerification}
                    helper="Turn this on only for an endpoint with a self-signed or private CA certificate. Coolify and the backup helper then accept any certificate, so an attacker on the network path can read or change your backups. Browsers that download files from this storage must still trust the certificate." />
            </div>
        {:else}
            {#if form.type === 'webdav'}
                <DomainInput id="endpointParts" bind:parts={form.endpointParts} hostLabel="Host"
                    hostPlaceholder="cloud.example.com" portPlaceholder="443"
                    pathPlaceholder="/remote.php/dav/files/USER/backups"
                    pathHelper="The path of the backup directory on the WebDAV server, for example /remote.php/dav/files/USER/backups for Nextcloud." />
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
                            placeholder="backup.example.com or 192.168.1.50" autocomplete="off" required />
                    </div>
                    <div class="min-w-0">
                        <div class="mb-1.5 flex h-4 w-full items-center gap-1.5">
                            <label for="serverParts-port" class="mb-0! flex items-center gap-1.5 leading-4">Port</label>
                        </div>
                        <input id="serverParts-port" type="number" class="input" bind:value={form.serverParts.port}
                            placeholder={form.type === 'sftp' ? '22' : '21'} min="1" max="65535" inputmode="numeric" />
                    </div>
                    <div class="min-w-0 sm:col-span-2">
                        <div class="mb-1.5 flex h-4 w-full items-center gap-1.5">
                            <label for="serverParts-path" class="mb-0! flex items-center gap-1.5 leading-4">Directory</label>
                        </div>
                        <input id="serverParts-path" type="text" class="input" bind:value={form.serverParts.path}
                            placeholder="backups/coolify" autocomplete="off" />
                        <p class="mt-1 text-[12px] text-neutral-500 dark:text-fg-dim">
                            Absolute path from the root of the server, also without a leading slash. For example, home/backups on a
                            Hetzner Storage Box, where only home is writable. Leave it empty to use the login directory.
                        </p>
                    </div>
                </div>
            {/if}
            {#if form.type === 'sftp'}
                <Input required label="Username" id="key" bind:value={form.key} />
                <!-- livewire/storage/sftp-login-fields.blade.php -->
                <div class="grid gap-4 lg:grid-cols-2">
                    <Listbox required id="sftpAuth" label="Authentication" bind:value={form.sftpAuth} options={[
                        { value: 'key', label: 'Private key' },
                        { value: 'password', label: 'Password' },
                    ]} />
                    {#if form.sftpAuth === 'key'}
                        <Listbox required id="privateKeyId" label="Private key" bind:value={form.privateKeyId}
                            options={privateKeys ?? []} placeholder="Select a private key"
                            emptyText="No private keys yet. Add one under Keys & Tokens." />
                        {#if publicKey}
                            <div class="lg:col-span-2">
                                <!-- components/forms/copy-input.blade.php -->
                                <div class="w-full">
                                    <label for="storage-public-key" class="flex gap-1 items-center mb-1 text-sm font-medium text-black dark:text-white">Public key</label>
                                    <div class="relative">
                                        <input id="storage-public-key" type="text" value={publicKey}
                                            class="input input-with-copy-button bg-white dark:bg-coolgray-100 dark:read-only:bg-coolgray-100 dark:read-only:text-white"
                                            readonly onfocus={(event) => event.currentTarget.select()} />
                                        <CopyButton value={publicKey} class="absolute top-1/2 right-2 -translate-y-1/2" />
                                    </div>
                                </div>
                                <p class="mt-1 text-[12px] text-neutral-500 dark:text-fg-dim">
                                    Add this line to ~/.ssh/authorized_keys of the user on the SFTP server.
                                </p>
                            </div>
                        {/if}
                    {:else}
                        <Input type="password" label="Password" id="secret" required bind:value={form.secret} />
                    {/if}
                </div>
            {:else}
                <div class="flex gap-2">
                    <Input required label="Username" id="key" bind:value={form.key} />
                    <Input required type="password" label="Password" id="secret" bind:value={form.secret} />
                </div>
            {/if}
            <p class="text-xs text-neutral-500 dark:text-fg-dim">Backups keep their full path on the server
                (for example data/coolify/backups/...) below this directory. Coolify connects from its own
                container to check, restore, download, and delete backups, and from each server to upload them.
            </p>
        {/if}

        <button type="submit" class={['button mt-4', processing && 'is-loading']} disabled={processing}>
            {#if processing}
                <span class="inline-flex shrink-0 items-center gap-1.5">
                    <svg class="size-3.5 shrink-0 animate-spin" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                        <circle class="opacity-25" cx="12" cy="12" r="9" stroke="currentColor" stroke-width="3" />
                        <path class="opacity-75" d="M21 12a9 9 0 0 0-9-9" stroke="currentColor" stroke-width="3" stroke-linecap="round" />
                    </svg>
                </span>
            {/if}
            Validate Connection & Continue
        </button>
    </form>
</div>

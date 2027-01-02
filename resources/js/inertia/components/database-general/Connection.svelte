<script lang="ts" module>
    export type ConnectionData = {
        label: string;
        credentialLocked: boolean;
        internalUrl: string | null;
        publicUrl: string | null;
        showPublicUrlPlaceholder: boolean;
        isExited: boolean;
        ssl: {
            enabled: boolean;
            mode: string | null;
            modeOptions: { value: string; label: string }[];
            modeHelper: string | null;
            validUntil: string | null;
            validUntilState: 'expired' | 'expiring' | 'valid' | null;
        } | null;
    };
</script>

<script lang="ts">
    // livewire/project/database/status-info.blade.php with components/database-status-info.blade.php
    // (App\Traits\HasDatabaseStatusInfo): the connection URLs and the SSL settings of a database.
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import { sectionRequest } from '@/components/resource/section';
    import { onPropReload } from '@/lib/propReload';

    let { connection, hidden, canUpdate, urls }: {
        connection: ConnectionData;
        /** isPasswordHiddenForMember. */
        hidden: boolean;
        canUpdate: boolean;
        urls: { ssl: string; regenerateSsl: string };
    } = $props();

    const urlHelper = 'If you change the user/password/port, this could be different. This is with the default values.';
    const ssl = $derived(connection.ssl);

    // The Livewire properties enableSsl / sslMode; a reload of the props replaces them.
    // svelte-ignore state_referenced_locally
    let enableSsl = $state<string>(connection.ssl?.enabled ? 'true' : 'false');
    // svelte-ignore state_referenced_locally
    let sslMode = $state<string | null>(connection.ssl?.mode ?? null);
    onPropReload('sectionProps', () => {
        enableSsl = ssl?.enabled ? 'true' : 'false';
        sslMode = ssl?.mode ?? null;
    });

    async function saveSsl(): Promise<void> {
        await sectionRequest(urls.ssl, { enableSsl: enableSsl === 'true', sslMode });
    }

    async function regenerate(): Promise<true> {
        await sectionRequest(urls.regenerateSsl);
        return true;
    }
</script>

<div>
    <div class="space-y-5">
        {#if hidden}
            <Input label="{connection.label} URL (internal)" disabled value="Hidden (only admins can view)" />
            <Input label="{connection.label} URL (public)" disabled value="Hidden (only admins can view)" />
        {:else if connection.credentialLocked}
            <Input label="{connection.label} URL (internal)" disabled value="Locked (shown once)"
                helper="A credential variable is locked, so the URL that contains it is not shown." />
        {:else}
            <Input id="dbUrl" label="{connection.label} URL (internal)" helper={urlHelper} type="password" readonly copyable
                value={connection.internalUrl ?? ''} disabled={!canUpdate} />
            {#if connection.publicUrl}
                <Input id="dbUrlPublic" label="{connection.label} URL (public)" helper={urlHelper} type="password" readonly copyable
                    value={connection.publicUrl} disabled={!canUpdate} />
            {:else if connection.showPublicUrlPlaceholder}
                <Input label="{connection.label} URL (public)" helper={urlHelper} readonly
                    value="Starting the database will generate this." disabled={!canUpdate} />
            {/if}
        {/if}

        {#if ssl}
            <div class="border-t border-neutral-200 pt-5 dark:border-white/[0.06]">
                <div class="mb-4 flex items-center justify-between gap-3">
                    <div>
                        <h3 class="text-sm font-semibold text-black dark:text-fg">SSL configuration</h3>
                        <p class="mt-1 text-xs text-neutral-500 dark:text-fg-dim">
                            Encryption settings can only be changed while the database is stopped.
                        </p>
                    </div>
                    {#if ssl.enabled && ssl.validUntil}
                        <ModalConfirmation title="Regenerate SSL Certificates" buttonTitle="Regenerate SSL Certificates"
                            actions={[
                                'The SSL certificate of this database will be regenerated.',
                                'You must restart the database after regenerating the certificate to start using the new certificate.',
                            ]}
                            confirmWithText={false} confirmWithPassword={false} onsubmit={regenerate} />
                    {/if}
                </div>
                {#if ssl.enabled && ssl.validUntil}
                    <div class="mb-4 text-sm text-neutral-600 dark:text-fg-dim">Valid until:
                        {#if ssl.validUntilState === 'expired'}
                            <span class="text-red-500">{ssl.validUntil} - Expired</span>
                        {:else if ssl.validUntilState === 'expiring'}
                            <span class="text-red-500">{ssl.validUntil} - Expiring
                                soon</span>
                        {:else}
                            <span>{ssl.validUntil}</span>
                        {/if}
                    </div>
                {/if}
                <div class="grid gap-4 sm:grid-cols-2">
                    <Listbox id="enableSsl" label="SSL" bind:value={enableSsl as never}
                        disabled={!connection.isExited || !canUpdate}
                        options={[{ value: 'true', label: 'Enabled' }, { value: 'false', label: 'Disabled' }]}
                        onchange={saveSsl} />
                    {#if ssl.modeOptions.length}
                        <Listbox id="sslMode" label="SSL mode" helper={ssl.modeHelper} bind:value={sslMode as never}
                            disabled={enableSsl !== 'true' || !connection.isExited || !canUpdate}
                            options={ssl.modeOptions}
                            onchange={saveSsl} />
                    {/if}
                </div>
            </div>
        {/if}
    </div>
</div>

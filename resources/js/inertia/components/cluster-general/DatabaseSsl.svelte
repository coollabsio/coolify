<script lang="ts" module>
    import type { ListboxOption } from '@/components/ui/Listbox.svelte';

    export type DatabaseSslData = {
        enableSsl: boolean;
        sslMode: string | null;
        sslHostNames: string;
        /** The public CA certificate of the cluster. */
        caCertificatePem: string;
        /** Empty for an engine without SSL modes. */
        modeOptions: ListboxOption[];
        /** Null while SSL is off. */
        validUntil: string | null;
        validUntilState: 'expired' | 'expiring' | 'valid' | null;
        certificateNames: string[];
        hasCa: boolean;
        caValidUntil: string | null;
        canRegenerateCa: boolean;
        /** Null when the engine serves TLS on its plain port. */
        tlsPort: number | null;
        httpsPort: number | null;
    };
</script>

<script lang="ts">
    // livewire/project/cluster-application/database-ssl.blade.php (App\Support\ClusterDatabaseSsl).
    import { untrack } from 'svelte';
    import { sectionRequest } from '@/components/resource/section';
    import Button from '@/components/ui/Button.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import SettingsSubsection from '@/components/ui/SettingsSubsection.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import FormInput from './FormInput.svelte';
    import { SavedForm } from './savedForm.svelte';

    let { ssl, typeLabel, port, urls, canUpdate }: {
        ssl: DatabaseSslData;
        typeLabel: string;
        port: number;
        urls: Record<'ssl' | 'sslHostNames' | 'regenerateSsl' | 'regenerateCa', string>;
        canUpdate: boolean;
    } = $props();

    const reload = ['sectionProps', 'layout'];
    const hostNames = new SavedForm(untrack(() => ({ sslHostNames: ssl.sslHostNames })));
    let enableSsl = $state<unknown>('false');
    let sslMode = $state<unknown>(null);
    let errors = $state<Record<string, string>>({});

    function showSaved(): void {
        enableSsl = String(ssl.enableSsl);
        sslMode = ssl.sslMode;
    }
    showSaved();
    $effect(() => {
        const next = { sslHostNames: ssl.sslHostNames };
        showSaved();
        untrack(() => hostNames.follow(next));
    });

    /** Livewire instantSaveSSL(): each selection saves both. */
    async function saveMode(): Promise<void> {
        const result = await sectionRequest<{ saved?: boolean }>(urls.ssl, { enableSsl: enableSsl === 'true', sslMode }, { reload });
        errors = result.errors;
        if (!result.body?.saved) {
            showSaved();
        }
    }

    async function regenerate(url: string): Promise<true> {
        await sectionRequest(url, {}, { reload });
        return true;
    }

    /** Livewire downloadCaCertificate(). The page has the certificate already. */
    function downloadCa(): void {
        const url = URL.createObjectURL(new Blob([ssl.caCertificatePem], { type: 'application/x-x509-ca-cert' }));
        const link = document.createElement('a');
        link.href = url;
        link.download = 'coolify-ca.crt';
        link.click();
        setTimeout(() => URL.revokeObjectURL(url), 1000);
    }
</script>

<SettingsSection id="ssl-section" title="SSL configuration"
    description="Encrypt the connections to this {typeLabel} database with a certificate of the CA of the cluster. Redeploy the database to apply a change.">
    <div class="mb-4 flex flex-wrap items-center justify-between gap-3">
        {#if ssl.validUntil}
            <div class="text-sm text-neutral-600 dark:text-fg-dim">Valid until:
                {#if ssl.validUntilState === 'expired'}
                    <span class="text-red-500">{ssl.validUntil} - Expired</span>
                {:else if ssl.validUntilState === 'expiring'}
                    <span class="text-red-500">{ssl.validUntil} - Expiring soon</span>
                {:else}
                    <span>{ssl.validUntil}</span>
                {/if}
            </div>
            {#if canUpdate}
                <ModalConfirmation title="Regenerate SSL Certificates" buttonTitle="Regenerate SSL Certificates"
                    actions={[
                        'The SSL certificate of this database will be regenerated.',
                        'You must redeploy the database after regenerating the certificate to start using the new certificate.',
                    ]}
                    confirmWithText={false} confirmWithPassword={false} onsubmit={() => regenerate(urls.regenerateSsl)} />
            {/if}
        {/if}
    </div>
    <div class="grid gap-4 sm:grid-cols-2">
        <Listbox id="enableSsl" label="SSL" disabled={!canUpdate} bind:value={enableSsl as never} error={errors.enableSsl}
            options={[{ value: 'true', label: 'Enabled' }, { value: 'false', label: 'Disabled' }]} onchange={saveMode} />
        {#if ssl.modeOptions.length}
            <Listbox id="sslMode" label="SSL mode" helper="Choose the SSL verification mode for {typeLabel} connections"
                disabled={!canUpdate || !ssl.enableSsl} bind:value={sslMode as never} error={errors.sslMode}
                options={ssl.modeOptions} onchange={saveMode} />
        {/if}
    </div>

    <form onsubmit={(event) => { event.preventDefault(); hostNames.save(urls.sslHostNames); }} class="mt-4 flex flex-col gap-2">
        <div class="flex items-end gap-2">
            <div class="flex-1">
                <FormInput form={hostNames} id="sslHostNames" label="SSL host names" disabled={!canUpdate}
                    placeholder="db.example.com, 203.0.113.10"
                    helper="Other DNS names or IP addresses that clients use to connect, separated by commas. The certificate always has the internal DNS name and the IP addresses of the server of the database. A client that connects with another name must use verify-ca." />
            </div>
            {#if canUpdate}
                <Button type="submit">Save</Button>
            {/if}
        </div>
    </form>

    {#if ssl.enableSsl && ssl.tlsPort !== null}
        <div class="mt-3 text-sm text-neutral-600 dark:text-fg-dim">
            TLS port: {ssl.tlsPort}{#if ssl.httpsPort !== null}, HTTPS port: {ssl.httpsPort}{/if}.
            The plain port {port} stays open. A client in the cluster needs a firewall rule for the TLS port.
        </div>
    {/if}

    {#if ssl.certificateNames.length}
        <div class="mt-3 text-xs text-neutral-500 dark:text-fg-dim">
            Names of the certificate: {ssl.certificateNames.join(', ')}
        </div>
    {/if}

    <SettingsSubsection id="ca-certificate-section" title="CA certificate"
        helper="One CA of the cluster signs the certificates of its databases. Clients use it with verify-ca or verify-full. It is public data. Each application of the cluster gets it at /etc/ssl/certs/coolify-ca.crt at its next deploy.">
        {#if ssl.hasCa}
            <div class="mb-3 flex flex-wrap items-center justify-between gap-3">
                <div class="text-sm text-neutral-600 dark:text-fg-dim">Valid until:
                    <span>{ssl.caValidUntil}</span>
                </div>
                <div class="flex gap-2">
                    <Button onclick={downloadCa}>Download</Button>
                    {#if ssl.canRegenerateCa}
                        <ModalConfirmation title="Regenerate CA Certificate" buttonTitle="Regenerate CA Certificate" isErrorButton
                            actions={[
                                'A new CA certificate replaces the CA certificate of the cluster.',
                                'Each database of the cluster with SSL gets a new certificate. Redeploy each of them to use it.',
                                'Clients that trust the old CA certificate must get the new one.',
                            ]}
                            confirmWithText={false} confirmWithPassword={false} onsubmit={() => regenerate(urls.regenerateCa)} />
                    {/if}
                </div>
            </div>
            <Textarea id="caCertificatePem" label="PEM certificate" rows={8} monospace readonly value={ssl.caCertificatePem} />
        {:else}
            <div class="text-sm text-neutral-600 dark:text-fg-dim">
                The cluster has no CA certificate yet. Coolify creates it when you enable SSL on the first database of the cluster.
            </div>
        {/if}
    </SettingsSubsection>
</SettingsSection>

<script lang="ts">
    // livewire/server/proxy/certificates-show.blade.php with livewire/server/proxy/certificates.blade.php
    // (Livewire\Server\Proxy\Certificates): the certificates of Traefik's acme.json, read over SSH after the page
    // loads, their delete dialogs, and the acme.json backups.
    import { router } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import { postAction, succeeded, type ActionAnswer } from '@/components/server-proxy/action';
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import type { ServerLayoutData } from '@/components/server/types';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import SkeletonTable from '@/components/ui/skeleton/Table.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import RowAction from '@/components/ui/table/RowAction.svelte';
    import RowActions from '@/components/ui/table/RowActions.svelte';
    import type { ConfirmationPayload } from '@/lib/confirmation';

    type Certificate = {
        id: string;
        resolver: string;
        main_domain: string;
        sans: string[];
        store: string | null;
        expires_at: string | null;
        in_use: boolean | null;
        key_type: string | null;
        canRenewAsP384: boolean;
    };
    type Backup = { name: string; created_at: string; size: number; sizeLabel: string };
    type Answer = ActionAnswer<{ certificates?: Certificate[]; backups?: Backup[] }>;

    let { serverLayout, isFunctional, isTraefik, pending, requestsP384, canUpdate, canManageProxy, keepBackups, urls }: {
        serverLayout: ServerLayoutData;
        isFunctional: boolean;
        isTraefik: boolean;
        pending: boolean;
        /** Server::proxyRequestsP384Certificates(): false shows the "Request P-384 certificates" callout. */
        requestsP384: boolean | null;
        canUpdate: boolean;
        canManageProxy: boolean;
        keepBackups: number;
        urls: Record<'load' | 'delete' | 'deleteUnused' | 'restoreBackup' | 'deleteBackup' | 'renew' | 'proxy', string>;
    } = $props();

    let certificates = $state<Certificate[]>([]);
    let loaded = $state(false);
    let loading = $state(false);
    let backups = $state<Backup[]>([]);

    const unusedCertificates = $derived(certificates.filter((certificate) => certificate.in_use === false));

    function apply(answer: Answer | null): void {
        if (answer?.certificates) {
            certificates = answer.certificates;
        }
        if (answer?.backups) {
            backups = answer.backups;
        }
    }

    async function load(): Promise<void> {
        loading = true;
        certificates = [];
        const answer = await postAction<{ certificates?: Certificate[]; backups?: Backup[] }>(urls.load);
        loading = false;
        loaded = true;
        apply(answer);
    }

    // x-init="$wire.loadTraefikCertificates()".
    $effect(() => {
        if (untrack(() => isFunctional && isTraefik)) {
            untrack(() => load());
        }
    });

    async function act(url: string, data: Record<string, unknown>): Promise<true> {
        const answer = await postAction<{ certificates?: Certificate[]; backups?: Backup[] }>(url, data);
        apply(answer);
        // A changed acme.json needs a proxy restart: show the callout and the navbar warning (refreshServerShow).
        if (succeeded(answer) && url !== urls.deleteBackup && url !== urls.renew) {
            router.reload({ only: ['pending', 'serverLayout'] });
        }
        return true;
    }
</script>

<ServerLayout {serverLayout} activeMenu="proxy" activeSubMenu="certificates">
    {#if isFunctional && isTraefik}
        <div class="w-full">
            <div class="application-settings-form flex w-full flex-col gap-6">
                {#if pending}
                    <Callout type="warning" title="Restart required">
                        Restart the proxy to apply TLS certificate changes.
                    </Callout>
                {/if}
                {#if requestsP384 === false}
                    <Callout type="warning" title="Request P-384 certificates">
                        To renew certificates as P-384, first change the configuration on the
                        <AppLink class="font-medium underline" href={urls.proxy}>Proxy</AppLink>
                        page.
                    </Callout>
                {/if}
                <SettingsSection id="server-proxy-certificates-section" title="TLS certificates"
                    helper="Review certificates stored in Traefik's acme.json file. Traefik renews every certificate in this file, also when no route uses its domain any more. Deleting an entry removes it from local ACME storage. It does not revoke the certificate at the certificate authority. If a route still uses the domain, Traefik requests a new certificate after the restart.">
                    {#snippet actions()}
                        {#if unusedCertificates.length > 0 && canUpdate}
                            <ModalConfirmation title="Delete Unused TLS Certificates?" isErrorButton
                                buttonTitle="Delete unused ({unusedCertificates.length})"
                                actions={[
                                    'Save the current acme.json as a backup that you can restore below.',
                                    `Delete ${unusedCertificates.length} certificates that no route and no resource on this server uses: ${unusedCertificates.map((certificate) => certificate.main_domain).join(', ')}.`,
                                ]}
                                warningMessage="The proxy keeps using the certificates until you restart it. If a route still uses a domain, Traefik requests a new certificate after the restart. You can restore the backup below to undo this."
                                step2ButtonText="Delete Certificates" confirmWithPassword={false} confirmWithText={false}
                                onsubmit={() => act(urls.deleteUnused, {})} />
                        {/if}
                        <Button type="button" {loading} onclick={load}>Refresh</Button>
                    {/snippet}

                    {#if loading}
                        <div class="overflow-hidden rounded-lg ring-1 ring-neutral-200 dark:ring-white/[0.08]">
                            <SkeletonTable flush rows={4} />
                        </div>
                    {:else}
                        <div>
                            {#if loaded && certificates.length === 0}
                                <Empty size="sm" title="No TLS certificates found" description="Traefik's ACME storage does not contain certificate entries."
                                    iconName="shield-star" />
                            {:else if certificates.length > 0}
                                <div class="overflow-hidden rounded-lg ring-1 ring-neutral-200 dark:ring-white/[0.08]">
                                    <div class="overflow-x-auto">
                                        <table class="w-full min-w-3xl">
                                            <thead>
                                                <tr>
                                                    <th>Domain</th>
                                                    <th>Resolver</th>
                                                    <th>Alternative names</th>
                                                    <th>Key</th>
                                                    <th>Expires</th>
                                                    <th class="text-right">Actions</th>
                                                </tr>
                                            </thead>
                                            <tbody>
                                                {#each certificates as certificate (certificate.id)}
                                                    <tr>
                                                        <td class="font-medium text-neutral-950 dark:text-fg">
                                                            <div class="flex flex-col items-start gap-1">
                                                                {certificate.main_domain}
                                                                {#if certificate.in_use === false}
                                                                    <StatusBadge label="Not used" type="warning" size="sm"
                                                                        title="No route and no resource on this server uses this domain. Traefik renews the certificate until you delete it." />
                                                                {/if}
                                                            </div>
                                                        </td>
                                                        <td>
                                                            <span class="font-mono text-xs">{certificate.resolver}</span>
                                                            {#if certificate.store}
                                                                <span class="text-xs text-neutral-500 dark:text-fg-dim">
                                                                    ({certificate.store})
                                                                </span>
                                                            {/if}
                                                        </td>
                                                        <td>
                                                            {#if certificate.sans.length > 0}
                                                                <div class="flex max-w-md flex-wrap gap-1">
                                                                    {#each certificate.sans as domain (domain)}
                                                                        <span
                                                                            class="rounded bg-neutral-100 px-1.5 py-0.5 font-mono text-xs text-neutral-700 dark:bg-white/[0.06] dark:text-fg-dim">
                                                                            {domain}
                                                                        </span>
                                                                    {/each}
                                                                </div>
                                                            {:else}
                                                                <span class="text-neutral-500 dark:text-fg-dim">None</span>
                                                            {/if}
                                                        </td>
                                                        <td>
                                                            <div class="flex flex-col items-start gap-1">
                                                                <span class="font-mono text-xs">{certificate.key_type ?? 'Unknown'}</span>
                                                                {#if certificate.canRenewAsP384 && canManageProxy}
                                                                    <ModalConfirmation title="Renew as P-384?"
                                                                        actions={[
                                                                            `Delete the certificate for ${certificate.main_domain} and restart the proxy, so that Traefik requests a P-384 certificate.`,
                                                                            "Restore the old certificate when Let's Encrypt does not issue a new one within 5 minutes, for example because of a rate limit.",
                                                                        ]}
                                                                        warningMessage="Sites on this server are unavailable for a few seconds while the proxy restarts. Until the new certificate arrives, usually within seconds, visitors of this domain get an invalid certificate."
                                                                        step2ButtonText="Renew Certificate" confirmWithPassword={false} confirmWithText={false}
                                                                        onsubmit={() => act(urls.renew, { certificateId: certificate.id })}>
                                                                        {#snippet trigger()}
                                                                            <button type="button" class="text-xs text-neutral-500 underline hover:text-neutral-950 dark:text-fg-dim dark:hover:text-fg">
                                                                                Renew as P-384
                                                                            </button>
                                                                        {/snippet}
                                                                    </ModalConfirmation>
                                                                {/if}
                                                            </div>
                                                        </td>
                                                        <td>
                                                            {certificate.expires_at ?? 'Unknown'}
                                                        </td>
                                                        <td>
                                                            {#if canUpdate}
                                                                <div class="flex justify-end">
                                                                    <ModalConfirmation title="Delete TLS Certificate?"
                                                                        actions={[
                                                                            'Save the current acme.json as a backup that you can restore below.',
                                                                            `Delete the certificate for ${certificate.main_domain} from acme.json.`,
                                                                        ]}
                                                                        warningMessage="The proxy keeps using the certificate until you restart it. If a route still uses the domain, Traefik requests a new certificate after the restart. You can restore the backup below to undo this."
                                                                        confirmationText={certificate.main_domain} confirmationLabel="Confirm by entering the domain"
                                                                        shortConfirmationLabel="Domain" step2ButtonText="Delete Certificate"
                                                                        confirmWithPassword={false} confirmWithText={true}
                                                                        onsubmit={() => act(urls.delete, { certificateId: certificate.id })}>
                                                                        {#snippet trigger()}
                                                                            <button type="button"
                                                                                class="icon-button shrink-0 text-red-500 hover:text-red-600 dark:text-red-400 dark:hover:text-red-300"
                                                                                title="Delete certificate" aria-label="Delete certificate for {certificate.main_domain}">
                                                                                <Reicon name="trash" class="size-3.5" />
                                                                            </button>
                                                                        {/snippet}
                                                                    </ModalConfirmation>
                                                                </div>
                                                            {/if}
                                                        </td>
                                                    </tr>
                                                {/each}
                                            </tbody>
                                        </table>
                                    </div>
                                </div>
                            {/if}

                            {#if canManageProxy && backups.length > 0}
                                <div class="mt-6 flex flex-col gap-2">
                                    <div>
                                        <h4 class="text-sm font-medium text-neutral-950 dark:text-fg">acme.json backups</h4>
                                        <p class="mt-1 text-xs text-neutral-500 dark:text-fg-dim">
                                            Coolify saves a copy of acme.json before it changes the file and keeps the
                                            last {keepBackups} copies.
                                        </p>
                                    </div>
                                    <div class="overflow-hidden rounded-lg ring-1 ring-neutral-200 dark:ring-white/[0.08]">
                                        <div class="overflow-x-auto">
                                            <table class="w-full min-w-2xl">
                                                <thead>
                                                    <tr>
                                                        <th>Backup</th>
                                                        <th>Created</th>
                                                        <th>Size</th>
                                                        <th class="text-right">Actions</th>
                                                    </tr>
                                                </thead>
                                                <tbody>
                                                    {#each backups as backup (backup.name)}
                                                        <tr>
                                                            <td class="font-mono text-xs text-neutral-950 dark:text-fg">
                                                                {backup.name}
                                                            </td>
                                                            <td>{backup.created_at}</td>
                                                            <td>{backup.sizeLabel}</td>
                                                            <td>
                                                                <div class="flex justify-end">
                                                                    <RowActions label="Backup actions">
                                                                        <ModalConfirmation title="Restore acme.json Backup?" buttonFullWidth
                                                                            checkboxes={[{ id: 'restartProxyAfterAcmeRestore', label: 'Restart the proxy now. Sites on this server are unavailable for a few seconds.', checked: true }]}
                                                                            actions={[
                                                                                'Save the current acme.json as a new backup.',
                                                                                `Replace acme.json with the backup from ${backup.created_at}.`,
                                                                            ]}
                                                                            warningMessage="Until the proxy restarts, it keeps its loaded certificates and can write them back to acme.json. Certificates issued after this backup are removed from acme.json."
                                                                            step2ButtonText="Restore Backup" confirmWithPassword={false} confirmWithText={false}
                                                                            onsubmit={(payload: ConfirmationPayload) => act(urls.restoreBackup, { backupName: backup.name, selectedActions: payload.selectedActions })}>
                                                                            {#snippet trigger()}
                                                                                <RowAction>Restore</RowAction>
                                                                            {/snippet}
                                                                        </ModalConfirmation>
                                                                        {#snippet danger()}
                                                                            <ModalConfirmation title="Delete acme.json Backup?" buttonFullWidth
                                                                                actions={[`Delete the backup ${backup.name}.`]}
                                                                                step2ButtonText="Delete Backup" confirmWithPassword={false} confirmWithText={false}
                                                                                onsubmit={() => act(urls.deleteBackup, { backupName: backup.name })}>
                                                                                {#snippet trigger()}
                                                                                    <RowAction>Delete</RowAction>
                                                                                {/snippet}
                                                                            </ModalConfirmation>
                                                                        {/snippet}
                                                                    </RowActions>
                                                                </div>
                                                            </td>
                                                        </tr>
                                                    {/each}
                                                </tbody>
                                            </table>
                                        </div>
                                    </div>
                                </div>
                            {/if}
                        </div>
                    {/if}
                </SettingsSection>
            </div>
        </div>
    {:else}
        <div class="application-settings-form w-full">
            <SettingsSection title="TLS certificates" helper="Review certificates stored by Traefik for this server.">
                <Empty size="sm" title={isFunctional ? 'Traefik required' : 'Server validation required'}
                    description={isFunctional ? 'TLS certificate management is available for the Traefik proxy.' : 'Validate this server before viewing its TLS certificates.'}
                    iconName="servers" />
            </SettingsSection>
        </div>
    {/if}
</ServerLayout>

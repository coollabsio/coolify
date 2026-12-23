<script lang="ts">
    // livewire/project/application/partials/domain-row.blade.php and service/partials/domain-table.blade.php: one
    // domain of the Domains table of an application or a service.
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';
    import RowAction from '@/components/ui/table/RowAction.svelte';
    import RowActions from '@/components/ui/table/RowActions.svelte';
    import type { ConfirmationPayload } from '@/lib/confirmation';
    import type { BaseDomainRow } from './types';

    let { row, kind = 'application', canUpdate, labelsAreWritable = false, checking, oncheck, onedit, onremove, onopendnsrecords }: {
        row: BaseDomainRow & { endpointLabel?: string | null };
        /** The service table shows a missing port as a dash and names the service application. */
        kind?: 'application' | 'service';
        canUpdate: boolean;
        labelsAreWritable?: boolean;
        /** A DNS check of this row runs (wire:loading targets). */
        checking: boolean;
        oncheck: () => void;
        onedit: () => void;
        onremove: (payload: ConfirmationPayload) => Promise<true>;
        onopendnsrecords: () => void;
    } = $props();

    const dnsType = $derived<StatusBadgeType>(({ ok: 'success', failed: 'error', skipped: 'warning' } as Record<string, StatusBadgeType>)[row.dnsStatus] ?? 'neutral');
    const dnsLabel = $derived(({
        ok: 'DNS matches',
        failed: 'DNS mismatch',
        skipped: 'DNS skipped',
        checking: 'Checking DNS...',
        pending: 'Not checked',
    } as Record<string, string>)[row.dnsStatus] ?? 'DNS unknown');
    const isHttps = $derived(row.url.startsWith('https://'));
    const isForceHttpsEnabled = $derived(row.forceHttps);

    let faviconLoaded = $state(false);
    let faviconFailed = $state(false);

    function favicon(node: HTMLImageElement): void {
        if (node.complete && node.naturalWidth > 0) {
            faviconLoaded = true;
        }
    }
</script>

<div class="env-table-item">
    <div class={['data-table-row', 'service-domains-overview-grid']}>
        <div class="flex min-w-0 flex-col gap-1">
            <div class="flex min-w-0 items-center gap-2">
                    {#if row.faviconUrl}
                        <span class="relative size-4 shrink-0" aria-hidden="true">
                            <Reicon name="globe" class={['domain-favicon-fallback text-neutral-400 dark:text-fg-faint', faviconLoaded && 'hidden']} />
                            {#if !faviconFailed}
                                <img src={row.faviconUrl} alt="" loading="lazy" decoding="async" referrerpolicy="no-referrer" use:favicon
                                    onload={() => (faviconLoaded = true)} onerror={() => (faviconFailed = true)}
                                    class={['absolute inset-0 size-4 rounded-sm', !faviconLoaded && 'invisible']} />
                            {/if}
                        </span>
                    {/if}
                    <a href={row.publicUrl} target="_blank" rel="noopener noreferrer"
                        class="min-w-0 flex-1 truncate text-[13px] text-black underline decoration-neutral-300 underline-offset-2 hover:decoration-coollabs dark:text-fg dark:decoration-white/20 dark:hover:decoration-brand-light"
                        title={row.publicUrl}>
                        {row.publicUrl}
                    </a>
            </div>
        </div>

        <div class="service-domain-detail" title="Protocol redirect">
            <span class="service-domain-detail-label">Protocol redirect</span>
            <span>{isHttps && isForceHttpsEnabled ? 'HTTP → HTTPS' : 'Disabled'}</span>
        </div>
        <div class="service-domain-detail" title="Domain redirect">
            <span class="service-domain-detail-label">Domain redirect</span>
            <span>{row.direction === 'www' ? 'non-www → www' : row.direction === 'non-www' ? 'www → non-www' : 'Disabled'}</span>
        </div>
        <div class="service-domain-detail"
            title={row.hasPortOverride ? 'Custom internal port for this domain' : kind === 'service' ? 'Inherited from the Coolify service port' : 'Inherited from the application or Compose service port'}>
            <span class="service-domain-detail-label">Internal port</span>
            {#if kind === 'service'}
                <span class="flex items-center gap-1.5">
                    <span aria-label={row.internalPort !== null && row.internalPort !== undefined ? `Internal port ${row.internalPort}` : undefined}>{row.internalPort ?? '—'}</span>
                    {#if row.endpointLabel}
                        <span class="rounded-sm bg-neutral-100 px-1.5 text-[11px] dark:bg-white/[0.06]">{row.endpointLabel}</span>
                    {/if}
                </span>
            {:else if row.internalPort !== null && row.internalPort !== undefined}
                <span aria-label="Internal port {row.internalPort}">{row.internalPort}</span>
            {:else}
                <span role="img" aria-label="No internal port" title="No internal port. Set Ports Exposes or a per-domain internal port so the proxy can route this domain." class="text-red-500 dark:text-red-400">
                    <Reicon name="alert-triangle" />
                </span>
            {/if}
        </div>
        <div class="service-domain-detail">
            <span class="service-domain-detail-label">Search indexing</span>
            <span role="img" aria-label={row.isNoindexed ? 'Search indexing blocked' : 'Search indexing allowed'}
                title={row.isNoindexed ? 'Search indexing blocked' : 'Search indexing allowed'}>
                <Reicon name={row.isNoindexed ? 'x' : 'check'} />
            </span>
        </div>

        <div class="service-domain-mobile-summary" aria-label="Domain routing summary">
            {#if isHttps && isForceHttpsEnabled}
                <span>HTTP → HTTPS</span>
            {/if}
            {#if row.direction === 'www' || row.direction === 'non-www'}
                <span>{row.direction === 'www' ? 'non-www → www' : 'www → non-www'}</span>
            {:else if !isHttps || !isForceHttpsEnabled}
                <span>No redirects</span>
            {/if}
            <span>Port {row.internalPort ?? 'missing'}</span>
            {#if row.endpointLabel}
                <span>{row.endpointLabel}</span>
            {/if}
            <span>{row.isNoindexed ? 'Noindex' : 'Indexable'}</span>
        </div>

        <div class="service-domain-dns flex min-w-0 items-center">
            {#if row.dnsStatus === 'failed'}
                <button type="button" onclick={onopendnsrecords} title="View DNS records to fix"
                    class="relative isolate inline-flex max-w-full cursor-pointer items-center gap-1.5 whitespace-nowrap text-[13px] text-neutral-700 before:absolute before:-inset-x-1.5 before:-inset-y-1 before:-z-10 before:rounded-md before:transition-colors hover:bg-neutral-200 hover:before:bg-neutral-100 dark:text-fg dark:hover:bg-white/[0.1] dark:hover:before:bg-white/[0.07]">
                    <span class="relative flex size-1.5 shrink-0">
                        <span class="relative inline-flex size-1.5 rounded-full bg-red-500"></span>
                    </span>
                    <span class="truncate">{dnsLabel}</span>
                </button>
            {:else if row.dnsStatus === 'checking'}
                <span class="inline-flex max-w-full items-center gap-1.5 whitespace-nowrap text-[13px] text-neutral-700 dark:text-fg" title={row.dnsMessage}>
                    <div class="inline-flex items-center justify-center gap-2 text-[13px] text-neutral-500 dark:text-fg-dim" role="status" aria-live="polite" aria-label="Checking DNS">
                        <svg class="loading-indicator size-3 shrink-0 animate-spin" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                            <circle class="opacity-20" cx="12" cy="12" r="9" stroke="currentColor" stroke-width="2" />
                            <path class="opacity-80" d="M21 12a9 9 0 0 0-9-9" stroke="currentColor" stroke-width="2" stroke-linecap="round" />
                        </svg>
                    </div>
                    <span class="truncate">Checking DNS...</span>
                </span>
            {:else}
                <StatusBadge status={dnsLabel} type={dnsType} title={row.dnsStatus === 'ok' ? undefined : row.dnsMessage} />
            {/if}
        </div>

        <div class="service-domain-actions flex items-center justify-end gap-1">
            {#if canUpdate}
                {#if labelsAreWritable}
                    <button type="button" onclick={oncheck} disabled={checking} class="icon-button shrink-0" title="Check DNS" aria-label="Check DNS">
                        <Reicon name="refresh" class="size-3.5" />
                    </button>
                {:else}
                    <RowActions label="Domain actions">
                        <RowAction onclick={oncheck} disabled={checking}>Check DNS</RowAction>
                        <RowAction onclick={onedit}>Edit</RowAction>
                        {#snippet danger()}
                            <ModalConfirmation buttonFullWidth title="Remove domain?" buttonTitle="Remove" isErrorButton
                                actions={[kind === 'service' ? 'This domain will be removed from the service application.' : 'This domain will be removed from the application.', 'Redeploy or restart may be required for proxy changes.']}
                                checkboxes={[{ id: 'deleteManagedDns', label: 'Also delete the DNS record created by Coolify, if present.' }]}
                                confirmWithPassword={false} confirmWithText={false} step2ButtonText="Remove domain" onsubmit={onremove}>
                                {#snippet trigger()}
                                    <RowAction>Delete</RowAction>
                                {/snippet}
                            </ModalConfirmation>
                        {/snippet}
                    </RowActions>
                {/if}
            {/if}
        </div>
    </div>
</div>

<script lang="ts" module>
    /** The label under "Domain redirect" for the www redirect of the application. */
    export const wwwRedirectLabels: Record<string, string | undefined> = { www: 'non-www → www', 'non-www': 'www → non-www' };
</script>

<script lang="ts">
    // One public domain of the Domains table (livewire/project/cluster-application/partials/domains.blade.php), with the
    // HTTPS state of components/cluster-applications/https-badge.blade.php.
    import Reicon from '@/components/ui/Reicon.svelte';
    import RowAction from '@/components/ui/table/RowAction.svelte';
    import RowActions from '@/components/ui/table/RowActions.svelte';
    import type { ClusterDomain, HttpsBadge } from './types';

    let { domain, wwwRedirect, canUpdate, onedit, onremove }: {
        domain: ClusterDomain;
        wwwRedirect: string;
        canUpdate: boolean;
        onedit: () => void;
        onremove: () => void;
    } = $props();

    const redirect = $derived(wwwRedirectLabels[wwwRedirect]);
    const indexing = $derived(domain.noindex ? 'Search indexing blocked' : 'Search indexing allowed');
    const badgeClasses: Record<HttpsBadge['type'], string> = {
        active: 'bg-success/10 text-success ring-success/20',
        dns: 'bg-warning/10 text-warning ring-warning/20',
        failed: 'bg-red-500/10 text-red-500 ring-red-500/20',
        pending: 'bg-neutral-500/10 text-neutral-500 ring-neutral-500/20',
    };
</script>

<div class="data-table-row service-domains-overview-grid">
    <div class="flex min-w-0 items-center gap-2">
        <a href={domain.openUrl} target="_blank" rel="noopener noreferrer"
            class="min-w-0 flex-1 truncate text-[13px] text-black underline decoration-neutral-300 underline-offset-2 hover:decoration-coollabs dark:text-fg dark:decoration-white/20 dark:hover:decoration-brand-light"
            title={domain.displayUrl}>{domain.displayUrl}</a>
    </div>
    <div class="service-domain-detail" title="Protocol redirect">
        <span class="service-domain-detail-label">Protocol redirect</span>
        <span>{domain.redirectsToHttps ? 'HTTP → HTTPS' : 'Disabled'}</span>
    </div>
    <div class="service-domain-detail" title="Domain redirect">
        <span class="service-domain-detail-label">Domain redirect</span>
        <span>{redirect ?? 'Disabled'}</span>
    </div>
    <div class="service-domain-detail" title="Container port that receives the traffic of this domain">
        <span class="service-domain-detail-label">Internal port</span>
        <span aria-label="Internal port {domain.port}">{domain.port}</span>
    </div>
    <div class="service-domain-detail">
        <span class="service-domain-detail-label">Search indexing</span>
        <span role="img" aria-label={indexing} title={indexing}>
            <Reicon name={domain.noindex ? 'x' : 'check'} />
        </span>
    </div>
    <div class="service-domain-mobile-summary" aria-label="Domain routing summary">
        {#if domain.redirectsToHttps}
            <span>HTTP → HTTPS</span>
        {/if}
        {#if redirect}
            <span>{redirect}</span>
        {:else if !domain.redirectsToHttps}
            <span>No redirects</span>
        {/if}
        <span>Port {domain.port}</span>
        <span>{domain.noindex ? 'Noindex' : 'Indexable'}</span>
    </div>
    <div class="service-domain-dns flex min-w-0 items-center justify-center">
        <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
        {#if domain.scheme === 'http'}
            <span class="cursor-help text-[12px] text-neutral-500 dark:text-fg-dim" tabindex="0" data-tooltip="Served over HTTP only, without a certificate">HTTP only</span>
        {:else if domain.badge}
            <span role="img" aria-label={domain.badge.label} data-tooltip={domain.badge.tooltip} data-tooltip-wrap tabindex="0"
                class={['shrink-0 cursor-help rounded-md px-1.5 py-0.5 text-[10px] font-semibold uppercase tracking-wide ring-1', badgeClasses[domain.badge.type]]}>{domain.badge.label}</span>
        {:else}
            <span class="cursor-help text-[12px] text-neutral-500 dark:text-fg-dim" tabindex="0" data-tooltip-wrap
                data-tooltip="HTTPS needs the latest Sentinel on every server of the cluster and an ACME directory on this instance.">Unavailable</span>
        {/if}
    </div>
    <div class="service-domain-actions flex items-center justify-end gap-1">
        {#if canUpdate}
            <RowActions label="Domain actions">
                <RowAction onclick={onedit} ariaLabel="Edit {domain.displayUrl}">Edit</RowAction>
                {#snippet danger()}
                    <RowAction onclick={onremove}>Delete</RowAction>
                {/snippet}
            </RowActions>
        {/if}
    </div>
</div>

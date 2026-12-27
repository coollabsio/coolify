<script lang="ts">
    // livewire/project/application/preview-domains.blade.php: the domains of one preview, with the Add domain dialog,
    // the Domain settings dialog, the port warning, and the DNS checks (polled every 2 seconds while one runs).
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import DomainInput, { type DomainParts } from '@/components/ui/DomainInput.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';
    import RowAction from '@/components/ui/table/RowAction.svelte';
    import RowActions from '@/components/ui/table/RowActions.svelte';
    import { configurationChangedReload, sectionRequest } from '@/components/resource/section';
    import { submitConfirmation, type ConfirmationPayload } from '@/lib/confirmation';
    import { trapFocus } from '@/lib/focusTrap';
    import { portal } from '@/lib/portal';
    import type { Preview, PreviewDeploymentsProps, PreviewDomainRow } from './types';
    import { onPropReload } from '@/lib/propReload';

    let { preview, sectionProps }: { preview: Preview; sectionProps: PreviewDeploymentsProps } = $props();

    const emptyParts = (): DomainParts => ({ scheme: 'https', host: '', port: '', path: '' });

    // The rows of the last DNS poll; the props win again after each reload of sectionProps.
    let polledRows = $state<PreviewDomainRow[] | null>(null);
    onPropReload('sectionProps', () => (polledRows = null));
    const rows = $derived(polledRows ?? preview.domains);

    let domainSearch = $state('');
    let addOpen = $state(false);
    let newParts = $state<DomainParts>(emptyParts());
    let newService = $state<string | number | null>(null);
    $effect.pre(() => {
        if (newService === null && preview.composeServices.length > 0) {
            newService = preview.composeServices[0];
        }
    });
    let addErrors = $state<Record<string, string>>({});
    let busy = $state<string | null>(null);

    let editRow = $state<PreviewDomainRow | null>(null);
    let editParts = $state<DomainParts>(emptyParts());
    let editError = $state<string | undefined>(undefined);
    let editDialog = $state<HTMLElement>();

    // The port warning: the request to send again with force: true.
    let portWarning = $state<{ port: number | null; retry: () => Promise<void> } | null>(null);
    let portDialog = $state<HTMLElement>();

    const groups = $derived.by(() => {
        const result = new Map<string, PreviewDomainRow[]>();
        for (const row of rows) {
            const service = row.service ?? '';
            result.set(service, [...(result.get(service) ?? []), row]);
        }
        return [...result.entries()];
    });

    function matchesSearch(value: string): boolean {
        const search = domainSearch.trim().toLowerCase();
        return !search || value.toLowerCase().includes(search);
    }

    function dnsBadge(status: string): { label: string; type: StatusBadgeType } {
        const type: StatusBadgeType = status === 'ok' ? 'success' : status === 'failed' ? 'error' : status === 'skipped' ? 'warning' : 'neutral';
        const label = ({ ok: 'DNS matches', failed: 'DNS mismatch', skipped: 'DNS skipped', checking: 'Checking DNS...', pending: 'Not checked' } as Record<string, string>)[status] ?? 'DNS unknown';
        return { label, type };
    }

    function redirectLabel(redirect: string): string {
        return redirect === 'www' ? 'non-www → www' : redirect === 'non-www' ? 'www → non-www' : 'Disabled';
    }

    type DomainAnswer = { saved?: boolean; portWarning?: number | null; host?: string | null; rows?: PreviewDomainRow[] };

    // persistDomains() dispatches update_links: a saved domain change also reloads the links of the heading (layout).
    function request(action: string, data: Record<string, unknown> = {}, reload: string[] = configurationChangedReload) {
        return sectionRequest<DomainAnswer>(sectionProps.urls.domains, { previewId: preview.id, action, ...data }, { reload });
    }

    async function addDomain(force = false): Promise<void> {
        busy = 'add';
        const result = await request('add', { parts: newParts, service: preview.isCompose ? newService : null, force });
        busy = null;
        addErrors = result.errors;
        if (result.body && 'portWarning' in result.body) {
            portWarning = { port: result.body.portWarning ?? null, retry: () => addDomain(true) };
            return;
        }
        if (result.ok && result.body?.saved) {
            newParts = emptyParts();
            newService = preview.composeServices[0] ?? null;
            addOpen = false;
        }
    }

    async function generateDomain(): Promise<void> {
        busy = 'generate';
        await request('generate', { service: preview.isCompose ? newService : null });
        busy = null;
    }

    function openEdit(row: PreviewDomainRow): void {
        editRow = row;
        editParts = { ...row.editParts };
        editError = undefined;
    }

    function closeEdit(): void {
        editRow = null;
    }

    async function updateDomain(force = false): Promise<void> {
        if (!editRow) {
            return;
        }
        busy = 'update';
        const result = await request('update', { key: editRow.key, parts: editParts, force });
        busy = null;
        editError = result.errors.host;
        if (result.body && 'portWarning' in result.body) {
            portWarning = { port: result.body.portWarning ?? null, retry: () => updateDomain(true) };
            return;
        }
        if (result.ok && result.body?.saved) {
            closeEdit();
        }
    }

    async function regenerateHost(): Promise<void> {
        busy = 'regenerate';
        const result = await request('regenerate', { parts: editParts }, []);
        busy = null;
        if (result.body?.host) {
            editParts = { ...editParts, host: result.body.host };
        }
    }

    async function checkDns(key: string | null): Promise<void> {
        busy = key ? `check-${key}` : 'check-all';
        await request('check', key ? { key } : {}, ['sectionProps']);
        busy = null;
    }

    function removeDomain(row: PreviewDomainRow, payload: ConfirmationPayload) {
        return submitConfirmation(sectionProps.urls.domains, payload, {
            only: configurationChangedReload,
            data: { previewId: preview.id, action: 'remove', key: row.key },
        });
    }

    // wire:poll.2000ms="pollDnsChecks" while a row is checking.
    const checkingKeys = $derived(rows.filter((row) => row.dnsStatus === 'checking').map((row) => row.key));
    $effect(() => {
        if (checkingKeys.length === 0) {
            return;
        }
        const keys = checkingKeys;
        const interval = setInterval(async () => {
            const result = await request('poll', { checking: keys }, []);
            if (result.body?.rows) {
                polledRows = result.body.rows;
            }
        }, 2000);
        return () => clearInterval(interval);
    });

    $effect(() => {
        if (!editRow || !editDialog) {
            return;
        }
        const dialog = editDialog;
        const release = trapFocus(dialog);
        // The trap focuses the first tabbable (Close) after 15 ms; the Blade dialog then focuses the Domain field.
        const timer = window.setTimeout(() => dialog.querySelector<HTMLInputElement>('input[required]')?.focus(), 15);
        return () => {
            window.clearTimeout(timer);
            release();
        };
    });
    $effect(() => {
        if (!portWarning || !portDialog) {
            return;
        }
        return trapFocus(portDialog);
    });

    function onKeydown(event: KeyboardEvent): void {
        if (event.key !== 'Escape') {
            return;
        }
        if (portWarning) {
            portWarning = null;
        } else if (editRow) {
            closeEdit();
        }
    }
</script>

<svelte:window onkeydown={onKeydown} />

<div class="domains-overview-container flex flex-col gap-3">
    <div class="flex flex-wrap items-center gap-2">
        <p class="min-w-0 flex-1 truncate text-[13px] text-neutral-500 dark:text-fg-dim">
            {rows.length} domain{rows.length === 1 ? '' : 's'}
        </p>
        {#if rows.length > 0}
            <input type="search" bind:value={domainSearch} aria-label="Search preview domains"
                class="input h-8! w-full sm:w-64!" placeholder="Search services or domains" />
        {/if}
        {#if sectionProps.canUpdate}
            {#if rows.length > 0}
                <Button onclick={() => checkDns(null)} showLoadingIndicator={false} disabled={busy?.startsWith('check') ?? false}>
                    <Reicon name="refresh" class="size-3.5" />
                    Check all DNS
                </Button>
            {/if}
            <ModalInput title="Add domain" closeOutside={false} bind:open={addOpen}>
                {#snippet content()}
                    <button type="button" class="button button-highlighted">
                        <Reicon name="plus" class="size-3.5" />
                        Add domain
                    </button>
                {/snippet}
                <form onsubmit={(event) => { event.preventDefault(); addDomain(); }} class="application-settings-form flex flex-col gap-4">
                    {#if preview.isCompose && preview.composeServices.length > 0}
                        <Listbox id="newDomainService" label="Service" required bind:value={newService} error={addErrors.service}
                            options={preview.composeServices.map((service) => ({ value: service, label: service }))} />
                    {/if}
                    <DomainInput id="newDomainParts" bind:parts={newParts} error={addErrors.host} />

                    <div class="flex flex-wrap items-center justify-between gap-2 pt-2">
                        <Button onclick={generateDomain} loading={busy === 'generate'}>Generate domain</Button>
                        <Button type="submit" isHighlighted loading={busy === 'add'}>Save</Button>
                    </div>
                </form>
            </ModalInput>
        {/if}
    </div>

    {#if rows.length === 0}
        <div class="application-settings-section-body">
            <Empty size="sm" title="No domains configured"
                description="Add a domain or generate one with the server wildcard domain." iconName="globe" />
        </div>
    {:else}
        <div class="application-settings-section-body is-flush overflow-visible">
            <div class="data-table-header service-domains-overview-grid">
                <span>Domain</span>
                <span>Protocol redirect</span>
                <span>Domain redirect</span>
                <span>Internal port</span>
                <span>Search indexing</span>
                <span>DNS status</span>
                <span class="text-right">Actions</span>
            </div>
            {#each groups as [serviceName, serviceRows] (serviceName)}
                {#if preview.isCompose}
                    <div hidden={!matchesSearch(`${serviceName} ${serviceRows.map((row) => row.url).join(' ')}`)}
                        class="border-b border-neutral-200 bg-neutral-50 px-4 py-3 text-sm font-medium dark:border-white/10 dark:bg-white/[0.04]">{serviceName}</div>
                {/if}
                {#each serviceRows as row (row.key)}
                    {@const badge = dnsBadge(row.dnsStatus)}
                    {@const httpsRedirect = row.url.startsWith('https://') && sectionProps.forceHttps}
                    <div hidden={!matchesSearch(`${row.service ?? ''} ${row.url}`)} class="env-table-item">
                        <div class="data-table-row service-domains-overview-grid">
                            <div class="flex min-w-0 flex-col gap-1">
                                <div class="flex min-w-0 items-center gap-2">
                                    <Reicon name="globe" class="shrink-0 text-neutral-400 dark:text-fg-faint" />
                                    <a href={row.display} target="_blank" rel="noopener noreferrer"
                                        class="min-w-0 flex-1 truncate text-[13px] text-black underline decoration-neutral-300 underline-offset-2 hover:decoration-coollabs sm:truncate dark:text-fg dark:decoration-white/20 dark:hover:decoration-brand-light"
                                        title={row.display}>{row.display}</a>
                                </div>
                            </div>
                            <div class="service-domain-detail" title="Protocol redirect">
                                <span class="service-domain-detail-label">Protocol redirect</span>
                                <span>{httpsRedirect ? 'HTTP → HTTPS' : 'Disabled'}</span>
                            </div>
                            <div class="service-domain-detail" title="Domain redirect">
                                <span class="service-domain-detail-label">Domain redirect</span>
                                <span>{redirectLabel(row.redirect)}</span>
                            </div>
                            <div class="service-domain-detail"
                                title={row.hasPortOverride ? 'Custom internal port for this domain' : 'Inherited from the application or Compose service port'}>
                                <span class="service-domain-detail-label">Internal port</span>
                                {#if row.internalPort !== null}
                                    <span aria-label="Internal port {row.internalPort}">{row.internalPort}</span>
                                {:else}
                                    <span role="img" aria-label="No internal port" title="No internal port. Set Ports Exposes or a per-domain internal port so the proxy can route this domain." class="text-red-500 dark:text-red-400">
                                        <Reicon name="alert-triangle" />
                                    </span>
                                {/if}
                            </div>
                            <div class="service-domain-detail">
                                <span class="service-domain-detail-label">Search indexing</span>
                                <span role="img" aria-label="Search indexing blocked" title="Search indexing blocked">
                                    <Reicon name="x" />
                                </span>
                            </div>

                            <div class="service-domain-mobile-summary" aria-label="Domain routing summary">
                                {#if httpsRedirect}
                                    <span>HTTP → HTTPS</span>
                                {/if}
                                {#if row.redirect === 'www' || row.redirect === 'non-www'}
                                    <span>{row.redirect === 'www' ? 'non-www → www' : 'www → non-www'}</span>
                                {:else if !httpsRedirect}
                                    <span>No redirects</span>
                                {/if}
                                <span>Port {row.internalPort ?? 'missing'}</span>
                                <span>Noindex</span>
                            </div>

                            <div class="service-domain-dns flex min-w-0 items-center">
                                {#if row.dnsStatus === 'checking'}
                                    <span title={row.dnsMessage} class="inline-flex max-w-full items-center gap-1.5 whitespace-nowrap text-[13px] text-neutral-700 dark:text-fg">
                                        <Loading compact aria-label="Checking DNS" />
                                        <span class="truncate">Checking DNS...</span>
                                    </span>
                                {:else}
                                    <StatusBadge status={badge.label} type={badge.type} title={row.dnsMessage} />
                                {/if}
                            </div>
                            <div class="service-domain-actions flex items-center justify-end gap-1">
                                {#if sectionProps.canUpdate}
                                    <RowActions label="Domain actions">
                                        <RowAction onclick={() => checkDns(row.key)} disabled={busy === `check-${row.key}` || busy === 'check-all'}>
                                            Check DNS
                                        </RowAction>
                                        <RowAction onclick={() => openEdit(row)}>
                                            Edit
                                        </RowAction>
                                        {#snippet danger()}
                                            <ModalConfirmation buttonFullWidth title="Remove domain?" buttonTitle="Remove" isErrorButton
                                                actions={[
                                                    'This domain will be removed from the preview deployment.',
                                                    'Redeploy the preview to apply proxy changes.',
                                                ]}
                                                confirmWithPassword={false} confirmWithText={false} step2ButtonText="Remove domain"
                                                onsubmit={(payload) => removeDomain(row, payload)}>
                                                {#snippet trigger()}
                                                    <RowAction>Delete</RowAction>
                                                {/snippet}
                                            </ModalConfirmation>
                                        {/snippet}
                                    </RowActions>
                                {/if}
                            </div>
                        </div>
                    </div>
                {/each}
            {/each}
            {#if domainSearch.trim() && !rows.some((row) => matchesSearch(`${row.service ?? ''} ${row.url}`))}
                <div class="px-4 py-8">
                    <Empty size="sm" title="No domains found" description="No service or domain matches your search." iconName="search" />
                </div>
            {/if}
        </div>
    {/if}

    {#if editRow}
        <div use:portal class="fixed inset-0 z-99 overflow-y-auto">
            <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
            <div class="absolute inset-0 bg-black/50 backdrop-blur-[2px]" onclick={closeEdit}></div>
            <div class="relative flex min-h-full items-center justify-center p-4">
                <div bind:this={editDialog} role="dialog" aria-modal="true" aria-labelledby="preview-{preview.id}-domain-settings-title"
                    data-preview-domain-dialog class="application-settings-form application-settings-section relative w-full max-w-3xl">
                    <header>
                        <h3 id="preview-{preview.id}-domain-settings-title">Domain settings</h3>
                        <button type="button" onclick={closeEdit} class="icon-button" aria-label="Close">
                            <Reicon name="x" />
                        </button>
                    </header>
                    <div class="application-settings-section-body">
                        <form onsubmit={(event) => { event.preventDefault(); updateDomain(); }} class="flex flex-col gap-4">
                            {#if editRow.service}
                                <div>
                                    <div class="mb-1.5 flex h-4 items-center">
                                        <label for="preview-{preview.id}-service" class="mb-0! leading-4">Service</label>
                                    </div>
                                    <input id="preview-{preview.id}-service" type="text" class="input" readonly value={editRow.service} />
                                </div>
                            {/if}
                            <DomainInput id="editingDomainParts" bind:parts={editParts} error={editError} />
                            <div class="grid grid-cols-1 gap-4 border-t border-neutral-200 pt-4 sm:grid-cols-2 dark:border-white/10">
                                <Listbox id="preview-domain-indexing-{preview.id}" label="Search engine indexing" value="noindex" disabled
                                    helper="Preview deployments are always excluded from search indexing."
                                    options={[{ value: 'noindex', label: 'Noindex' }]} />
                                <Listbox id="preview-domain-direction-{preview.id}" label="www redirect" value={editRow.redirect} disabled
                                    helper="Read-only preview routing configuration."
                                    options={[
                                        { value: 'both', label: 'No redirect' },
                                        { value: 'www', label: 'Redirect to www' },
                                        { value: 'non-www', label: 'Redirect to non-www' },
                                    ]} />
                            </div>
                            <div class="flex flex-wrap items-center justify-between gap-2 border-t border-neutral-200 pt-4 dark:border-white/10">
                                <Button onclick={regenerateHost} loading={busy === 'regenerate'}>Regenerate hostname</Button>
                                <Button type="submit" isHighlighted loading={busy === 'update'}>Save</Button>
                            </div>
                        </form>
                    </div>
                </div>
            </div>
        </div>
    {/if}

    {#if portWarning}
        <div use:portal class="fixed inset-0 z-99 flex min-h-full items-center justify-center overflow-y-auto p-4">
            <div class="absolute inset-0 bg-black/50 backdrop-blur-[2px]"></div>
            <div bind:this={portDialog} role="dialog" aria-modal="true" aria-labelledby="preview-{preview.id}-use-a-different-port-title"
                class="application-settings-form application-settings-section relative w-full lg:min-w-[36rem] lg:max-w-2xl"
                style="box-shadow: 0 0 0 1px var(--coollabs-hairline), var(--shadow-modal)">
                <header>
                    <h3 id="preview-{preview.id}-use-a-different-port-title">Use a different port?</h3>
                    <button type="button" onclick={() => (portWarning = null)} class="icon-button" aria-label="Close">
                        <Reicon name="x" />
                    </button>
                </header>
                <div class="application-settings-section-body">
                    <Callout type="warning" title="Unrecognized internal port" class="mb-4">
                        Port <strong>{portWarning.port}</strong> is not listed in Ports Exposes
                        and is not used by any application domain. The proxy will still route to it,
                        but the container may not be listening there.
                    </Callout>

                    <div class="mt-4 flex flex-wrap justify-end gap-2 border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                        <Button onclick={() => (portWarning = null)}>
                            Cancel
                        </Button>
                        <Button isError onclick={() => { const retry = portWarning?.retry; portWarning = null; retry?.(); }}>
                            Use this port anyway
                        </Button>
                    </div>
                </div>
            </div>
        </div>
    {/if}
</div>

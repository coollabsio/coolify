<script lang="ts">
    // livewire/project/service/domains.blade.php (Sections\ServiceDomainsSection): the domains of a service, grouped
    // by service application, with the redirect settings of each, DNS checks, and DNS records. The endpoints run the
    // domain actions (app/Actions/Domains) that the Livewire component runs; the browser keeps the form and dialog
    // state and sends confirmations as flags.
    import { tick } from 'svelte';
    import DomainConflictModal from '@/components/shared/DomainConflictModal.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import DomainInput, { type DomainParts } from '@/components/ui/DomainInput.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Helper from '@/components/ui/Helper.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import type { SectionResource } from '../section';
    import { DomainsClient } from './domains/client.svelte';
    import DnsDialogs from './domains/DnsDialogs.svelte';
    import DnsMenu from './domains/DnsMenu.svelte';
    import Dialog from './domains/Dialog.svelte';
    import DomainRow from './domains/DomainRow.svelte';
    import { emptyParts, partsForServer, partsUrl, type DomainAnswer, type DomainSaveAnswer, type ServiceDomainRow as Row, type ServiceDomainsSectionProps } from './domains/types';

    let { sectionProps }: { resource: SectionResource; sectionProps: ServiceDomainsSectionProps } = $props();

    let domainSearch = $state('');

    // Add domain dialog (wire:model newDomainParts, newServiceApplicationId).
    let addOpen = $state(false);
    let addParts = $state<DomainParts>(emptyParts());
    let addPartsChanged = $state(false);
    // svelte-ignore state_referenced_locally
    let addAppId = $state<number | null>(sectionProps.view.serviceApps[0]?.id ?? null);
    let addError = $state<string | undefined>();
    // Livewire newEndpoint: the first endpoint of the selected application until the user picks another.
    let addEndpoint = $state<string | null>(null);

    const endpointsOf = (appId: number | null): { value: string; label: string }[] =>
        view.serviceApps.find((app) => app.id === appId)?.endpoints ?? [];

    // Domain settings dialog (Alpine openEditDomain()).
    let editOpen = $state(false);
    let edit = $state({
        domainKey: '',
        parts: emptyParts(),
        partsChanged: false,
        serviceLabel: '',
        indexing: 'index',
        redirect: 'both',
        originalRedirect: 'both',
        wasRegenerated: false,
        generatedHost: null as string | null,
        serviceApplicationId: null as number | null,
        endpoint: null as string | null,
    });
    let editError = $state<string | undefined>();

    // The port requirement dialog (Livewire showPortWarningModal, requiredPort, requestedPort).
    let portRequirement = $state<{ required: number; requested: number | null } | null>(null);

    const client = new DomainsClient(
        () => sectionProps,
        () => [partsUrl(addParts), editOpen ? partsUrl(edit.parts) : ''].filter(Boolean),
        applySave,
    );
    const view = $derived(client.view);
    const busy = $derived(client.busy);

    const canUpdate = $derived(view.canUpdate);
    const hasRows = $derived(view.rows.length > 0);

    const matchesDomainSearch = (value: string): boolean =>
        !domainSearch.trim() || value.toLowerCase().includes(domainSearch.trim().toLowerCase());

    /** The rows by service application, in the order of the rows (Blade groupBy('service_application_id')). */
    const groups = $derived.by(() => {
        const grouped = new Map<number, Row[]>();
        for (const row of view.rows) {
            grouped.set(row.serviceApplicationId, [...(grouped.get(row.serviceApplicationId) ?? []), row]);
        }

        return [...grouped].map(([appId, rows]) => {
            const app = view.serviceApps.find((item) => item.id === appId) ?? null;
            const heading = app?.label ?? rows[0]?.serviceLabel ?? 'Service';

            return {
                appId,
                app,
                heading,
                rows,
                search: `${heading} ${rows.map((row) => row.url).join(' ')}`,
                hasHttpsDomains: rows.some((row) => row.url.toLowerCase().startsWith('https://')),
            };
        });
    });

    function applySave(answer: (DomainAnswer & DomainSaveAnswer) | null): void {
        if (!answer) {
            return;
        }
        addError = answer.errors.newDomain ?? answer.errors['parts.host'];
        editError = answer.errors.editingDomain ?? answer.errors['parts.host'];
        if (answer.events.includes('close-modal')) {
            addOpen = false;
            addParts = emptyParts();
            addPartsChanged = false;
            addEndpoint = null;
        }
        if (answer.events.includes('edit-domain-saved')) {
            editOpen = false;
        }
        if (answer.portRequirement) {
            portRequirement = answer.portRequirement;
        }
    }

    async function addDomain(): Promise<void> {
        await client.save('addDomain', sectionProps.urls.add, {
            parts: partsForServer(addParts),
            partsChanged: addPartsChanged,
            serviceApplicationId: addAppId,
            endpoint: endpointsOf(addAppId).length > 0 ? (addEndpoint ?? endpointsOf(addAppId)[0].value) : null,
        });
    }

    async function generateDomain(): Promise<void> {
        const answer = await client.send<{ domainParts: DomainParts | null }>('generateDomain', sectionProps.urls.generate, { serviceApplicationId: addAppId });
        if (answer?.domainParts) {
            addParts = { ...answer.domainParts };
            addPartsChanged = true;
        }
    }

    const updateDomain = (): Promise<void> => client.update(edit, { endpoint: edit.endpoint });

    async function regenerateHost(): Promise<void> {
        if (await client.regenerateHost(edit)) {
            editError = undefined;
        }
    }

    async function openEdit(row: Row): Promise<void> {
        edit = {
            domainKey: row.domainKey,
            parts: { ...row.editingParts },
            partsChanged: false,
            serviceLabel: row.serviceLabel,
            indexing: row.isNoindexed ? 'noindex' : 'index',
            redirect: row.direction,
            originalRedirect: row.direction,
            wasRegenerated: false,
            generatedHost: null,
            serviceApplicationId: row.serviceApplicationId,
            endpoint: row.endpointKey ?? null,
        };
        editError = undefined;
        editOpen = true;
        await tick();
        setTimeout(() => document.getElementById('editingDomainParts-host')?.focus?.(), 20);
    }

    const setting = (name: 'forceHttpsRedirects' | 'permanentRedirects', serviceApplicationId: number, enabled: boolean): Promise<unknown> =>
        client.send(name, sectionProps.urls.setting, { setting: name, serviceApplicationId, enabled });

    function confirmPort(): void {
        portRequirement = null;
        void client.confirm({ forcePort: true });
    }

    function cancelPort(): void {
        portRequirement = null;
        client.cancel();
    }
</script>

<div id="service-domains-section" class="flex flex-col gap-4">
    {#if !canUpdate}
        <Callout type="danger" title="Insufficient permissions">
            You don't have permission to manage domains. Contact your team administrator for access.
        </Callout>
    {/if}

    <div id="domains-section" class="flex flex-wrap items-center gap-2">
        {#if groups.length > 0}
            <div class="relative w-full sm:w-64">
                <Reicon name="search" class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                <input type="search" bind:value={domainSearch} aria-label="Search services or domains"
                    class="input h-8! w-full pl-8! text-[13px]!" placeholder="Search services or domains" />
            </div>
        {/if}
        <div class="ml-auto flex flex-wrap items-center gap-2">
            {#if canUpdate && view.serviceApps.length > 0}
                <div class="relative shrink-0">
                    <DnsMenu showCheckAllDns={hasRows} domainConnectAvailable={view.domainConnectAvailable}
                        checking={busy === 'checkAllDns' || (busy ?? '').startsWith('checkDomainDns')}
                        oncheckall={() => client.checkDns(null)} oncloudflare={() => client.openCloudflare()}
                        onmanual={() => client.openManualDnsRecords()} />
                </div>
                <ModalInput title="Add domain" closeOutside={false} bind:open={addOpen}>
                    {#snippet content()}
                        <button type="button" class="button button-highlighted">
                            <Reicon name="plus" class="size-3.5" />
                            Add domain
                        </button>
                    {/snippet}
                    <form class="application-settings-form flex flex-col gap-4"
                        onsubmit={(event) => { event.preventDefault(); void addDomain(); }}>
                        <Listbox id="newServiceApplicationId" label="Service application" required portal
                            helper="Domain will be assigned to this compose service application."
                            bind:value={addAppId} onchange={() => { addEndpoint = endpointsOf(addAppId)[0]?.value ?? null; }}
                            options={view.serviceApps.map((app) => ({ value: app.id, label: app.image ? `${app.name} (${app.image})` : app.name }))} />

                        {#if endpointsOf(addAppId).length > 0}
                            <Listbox id="new-endpoint-{addAppId}" label="Endpoint" portal disabled={!canUpdate}
                                helper="The proxy routes this domain to the port of the endpoint."
                                value={addEndpoint ?? endpointsOf(addAppId)[0].value}
                                onchange={(value) => { addEndpoint = String(value); }}
                                options={endpointsOf(addAppId)} />
                        {/if}

                        <DomainInput id="newDomainParts" bind:parts={addParts} error={addError} onchange={() => (addPartsChanged = true)}
                            hidePort={endpointsOf(addAppId).length > 0} />

                        <div class="flex flex-wrap items-center justify-between gap-2 pt-2">
                            <Button loading={busy === 'generateDomain'} onclick={generateDomain}>Generate domain</Button>
                            <div class="flex flex-wrap gap-2">
                                <Button type="submit" isHighlighted showLoadingIndicator={false}>Save</Button>
                            </div>
                        </div>
                    </form>
                </ModalInput>
            {/if}
        </div>
    </div>

    {#if view.serviceApps.length === 0}
        <div class="application-settings-section-body mt-1 w-full scroll-mt-28">
            <Empty size="sm" title="No application services"
                description="Only database services are available. Domains can only be assigned to application services." iconName="globe" />
        </div>
    {:else if !hasRows}
        <div class="application-settings-section-body mt-1 w-full scroll-mt-28">
            <Empty size="sm" title="No domains configured"
                description="Add your first domain with the Add domain button above. Choose which service application receives it." iconName="globe" />
        </div>
    {:else}
        <div class="flex flex-col gap-3">
            {#each groups as group (group.appId)}
                {#if matchesDomainSearch(group.search)}
                    <section id="service-domain-group-{group.appId}" class="application-settings-section-body is-flush overflow-visible">
                        <div class="flex w-full flex-wrap items-center gap-3 rounded-t-lg border-b border-neutral-200 bg-neutral-50 px-4 py-3 dark:border-white/10 dark:bg-white/[0.04]">
                            <span class="min-w-0 flex-1 truncate text-sm font-medium text-black dark:text-white">{group.heading}</span>
                            {#if group.hasHttpsDomains}
                                <div class="flex w-full items-center gap-2 sm:w-auto service-domains-https">
                                    <label for="service-force-https-{group.appId}-trigger" class="mb-0! whitespace-nowrap text-[12px]!">Redirect HTTP to HTTPS</label>
                                    <Helper helper="Disable only when Cloudflare Tunnel or another proxy connects to Coolify over HTTP. Keep enabled when Cloudflare uses Full or Full (Strict) SSL." />
                                    <Listbox id="service-force-https-{group.appId}" portal disabled={!canUpdate}
                                        value={String(group.app?.forceHttps ?? true)}
                                        options={[{ value: 'true', label: 'Enabled' }, { value: 'false', label: 'Disabled' }]}
                                        onchange={(value) => setting('forceHttpsRedirects', group.appId, value === 'true')} />
                                </div>
                            {/if}
                            <div class="flex w-full items-center gap-2 sm:w-auto service-domains-https">
                                <label for="service-permanent-redirect-{group.appId}-trigger" class="mb-0! whitespace-nowrap text-[12px]!">Redirect type</label>
                                <Helper helper="Applies to the HTTP to HTTPS and www redirects. Permanent (301/308) is better for SEO, but browsers cache it. Use Temporary (302/307) while you test a redirect." />
                                <Listbox id="service-permanent-redirect-{group.appId}" portal disabled={!canUpdate}
                                    value={String(group.app?.permanentRedirect ?? false)}
                                    options={[{ value: 'false', label: 'Temporary' }, { value: 'true', label: 'Permanent' }]}
                                    onchange={(value) => setting('permanentRedirects', group.appId, value === 'true')} />
                            </div>
                        </div>

                        <div class="data-table w-full">
                            <div class="data-table-header service-domains-overview-grid">
                                <span>Domain</span>
                                <span>Protocol redirect</span>
                                <span>Domain redirect</span>
                                <span>Internal port</span>
                                <span>Search indexing</span>
                                <span>DNS status</span>
                                <span class="text-right">Actions</span>
                            </div>
                            {#each group.rows as item (item.domainKey)}
                                <DomainRow row={item} kind="service" {canUpdate}
                                    checking={busy === `checkDomainDns-${item.domainKey}` || busy === 'checkAllDns'}
                                    oncheck={() => client.checkDns(item.domainKey)}
                                    onedit={() => openEdit(item)}
                                    onremove={(payload) => client.remove(item.domainKey, payload.selectedActions)}
                                    onopendnsrecords={() => (client.recordsOpen = true)} />
                            {/each}
                        </div>
                    </section>
                {/if}
            {/each}
            {#if domainSearch.trim() && !groups.some((group) => matchesDomainSearch(group.search))}
                <div class="px-4 py-8">
                    <Empty size="sm" title="No domains found" description="No service or domain matches your search." iconName="search" />
                </div>
            {/if}
        </div>
    {/if}

    <!-- One dialog for the address and domain settings. -->
    <Dialog open={editOpen} title="Domain settings" onclose={() => (editOpen = false)}
        class="flex max-h-[calc(100dvh-2rem)] w-full flex-col overflow-hidden lg:w-auto lg:min-w-2xl lg:max-w-4xl">
        <div class="application-settings-section-body relative min-h-0 flex-1 overflow-y-auto">
            <form class="flex flex-col gap-4" onsubmit={(event) => { event.preventDefault(); void updateDomain(); }}>
                {#if edit.serviceLabel}
                    <div class="w-full">
                        <div class="mb-1.5 flex h-4 w-full items-center gap-1.5">
                            <label for="service-domains-edit-service-application" class="mb-0! flex items-center gap-1 text-sm font-medium leading-4">Service application</label>
                        </div>
                        <input id="service-domains-edit-service-application" type="text" class="input" readonly value={edit.serviceLabel} />
                        <p class="mt-1 text-[12px] text-neutral-500 dark:text-fg-dim">
                            Domains stay on the service they were added to. Remove and re-add to move.
                        </p>
                    </div>
                {/if}

                {#if endpointsOf(edit.serviceApplicationId).length > 0}
                    <Listbox id="editing-endpoint-{edit.serviceApplicationId}" label="Endpoint" portal
                        helper="The proxy routes this domain to the port of the endpoint."
                        value={edit.endpoint ?? endpointsOf(edit.serviceApplicationId)[0].value}
                        onchange={(value) => { edit.endpoint = String(value); }}
                        options={endpointsOf(edit.serviceApplicationId)} />
                {/if}

                <DomainInput id="editingDomainParts" bind:parts={edit.parts} error={editError} onchange={() => (edit.partsChanged = true)}
                    hidePort={endpointsOf(edit.serviceApplicationId).length > 0} />
            </form>
            {#if canUpdate}
                <div class="mt-4 grid grid-cols-1 gap-4 border-t border-neutral-200 pt-4 sm:grid-cols-2 dark:border-white/10">
                    <Listbox id="service-domain-indexing" label="Search engine indexing" portal bind:value={edit.indexing}
                        options={[{ value: 'index', label: 'Indexable' }, { value: 'noindex', label: 'Noindex' }]} />
                    <Listbox id="service-domain-direction" label="www redirect" portal bind:value={edit.redirect}
                        helper="Applies to all domains for this service application."
                        options={[
                            { value: 'both', label: 'No redirect' },
                            { value: 'www', label: 'Redirect to www' },
                            { value: 'non-www', label: 'Redirect to non-www' },
                        ]} />
                </div>
                <div class="mt-4 flex flex-wrap items-center justify-between gap-2 border-t border-neutral-200 pt-4 dark:border-white/10">
                    <Button loading={busy === 'regenerateEditingDomain'} onclick={regenerateHost}>Regenerate hostname</Button>
                    <Button isHighlighted loading={busy === 'updateDomain'} onclick={updateDomain}>Save</Button>
                </div>
            {/if}
        </div>
    </Dialog>

    <DomainConflictModal conflicts={client.conflicts} bind:open={client.conflictOpen} onconfirm={client.proceed} />

    <Dialog open={portRequirement !== null} title="Use a different port?" centered headerClass="" backdropCloses={false}
        class="w-full lg:min-w-[36rem] lg:max-w-2xl" onclose={cancelPort}>
        <div class="application-settings-section-body">
            <Callout type="warning" title="Port requirement" class="mb-4">
                This service requires port <strong>{portRequirement?.required}</strong> to function correctly.
                One or more of your domains use port <strong>{portRequirement?.requested}</strong>.
            </Callout>

            <div class="mt-4 flex flex-wrap justify-end gap-2 border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                <Button isError onclick={confirmPort}>Use port {portRequirement?.requested} anyway</Button>
                <Button onclick={cancelPort}>Keep port {portRequirement?.required}</Button>
            </div>
        </div>
    </Dialog>

    <DnsDialogs {view} {client} checkAllUrl={sectionProps.urls.checkDns} />
</div>

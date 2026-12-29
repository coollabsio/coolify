<script lang="ts">
    // livewire/project/application/domains.blade.php (Sections\DomainsSection): the domains of an application, their
    // redirects, DNS checks, and DNS records. The endpoints run the domain actions (app/Actions/Domains) that the
    // Livewire component runs; the browser keeps the form and dialog state and sends confirmations as flags.
    import { tick } from 'svelte';
    import DomainConflictModal from '@/components/shared/DomainConflictModal.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import DomainInput, { type DomainParts } from '@/components/ui/DomainInput.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import type { SectionResource } from '../section';
    import { DomainsClient } from './domains/client.svelte';
    import DnsDialogs from './domains/DnsDialogs.svelte';
    import DnsMenu from './domains/DnsMenu.svelte';
    import IngressOptions from './domains/IngressOptions.svelte';
    import Dialog from './domains/Dialog.svelte';
    import DomainRow from './domains/DomainRow.svelte';
    import { emptyParts, partsForServer, partsUrl, serviceRedirectWireKey, type DomainAnswer, type DomainRow as Row, type DomainSaveAnswer, type DomainsSectionProps } from './domains/types';

    let { sectionProps }: { resource: SectionResource; sectionProps: DomainsSectionProps } = $props();

    let domainSearch = $state('');

    // Add domain dialog (wire:model newDomainParts, newDomainService).
    let addOpen = $state(false);
    let addParts = $state<DomainParts>(emptyParts());
    let addPartsChanged = $state(false);
    // svelte-ignore state_referenced_locally
    let addService = $state<string | null>(sectionProps.view.composeServices[0] ?? null);
    let addError = $state<string | undefined>();

    // Domain settings dialog (Alpine openEditDomain()).
    let editOpen = $state(false);
    let edit = $state({
        domainKey: '',
        parts: emptyParts(),
        partsChanged: false,
        service: null as string | null,
        indexing: 'index',
        redirect: 'both',
        originalRedirect: 'both',
        wasRegenerated: false,
        generatedHost: null as string | null,
        inheritedPort: null as number | null,
    });
    let editError = $state<string | undefined>();

    // The unrecognized port dialog (Livewire showPortWarningModal).
    let unrecognizedPort = $state<number | null>(null);

    const client = new DomainsClient(
        () => sectionProps,
        () => [partsUrl(addParts), editOpen ? partsUrl(edit.parts) : ''].filter(Boolean),
        applySave,
    );
    const view = $derived(client.view);
    const busy = $derived(client.busy);

    const canUpdate = $derived(view.canUpdate);
    const hasRows = $derived(view.rows.length > 0);
    const hasHttpsDomains = $derived(view.rows.some((row) => row.url.toLowerCase().startsWith('https://')));

    const matchesDomainSearch = (value: string): boolean =>
        !domainSearch.trim() || value.toLowerCase().includes(domainSearch.trim().toLowerCase());

    /** The compose services with at least one configured domain, in the order of the compose file. */
    const composeGroups = $derived.by(() => {
        const grouped = new Map<string, Row[]>();
        for (const row of view.rows) {
            const key = row.service ?? '__unknown';
            grouped.set(key, [...(grouped.get(key) ?? []), row]);
        }
        const order = view.composeServices.filter((name) => grouped.has(name));
        for (const name of grouped.keys()) {
            if (name !== '__unknown' && !order.includes(name)) {
                order.push(name);
            }
        }

        return order.map((name) => ({ name, rows: grouped.get(name) ?? [] }));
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
        }
        if (answer.events.includes('edit-domain-saved')) {
            editOpen = false;
        }
        if (answer.portWarning) {
            unrecognizedPort = answer.portWarning;
        }
    }

    async function addDomain(): Promise<void> {
        await client.save('addDomain', sectionProps.urls.add, { parts: partsForServer(addParts), partsChanged: addPartsChanged, service: addService });
    }

    async function generateDomain(): Promise<void> {
        applySave(await client.send('generateDomain', sectionProps.urls.generate, { service: addService }));
    }

    const updateDomain = (): Promise<void> => client.update(edit);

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
            service: row.service,
            indexing: row.isNoindexed ? 'noindex' : 'index',
            redirect: row.direction,
            originalRedirect: row.direction,
            wasRegenerated: false,
            generatedHost: null,
            inheritedPort: row.inheritedPort,
        };
        editError = undefined;
        editOpen = true;
        await tick();
        // After the focus trap of the dialog focused its first element (15 ms), like $nextTick after x-trap.
        setTimeout(() => document.getElementById('editingDomainParts-host')?.focus?.(), 20);
    }

    const setting = (name: 'isForceHttpsEnabled' | 'isPermanentRedirectEnabled', enabled: boolean): Promise<unknown> =>
        client.send(name, sectionProps.urls.setting, { setting: name, enabled });

    function confirmPort(): void {
        unrecognizedPort = null;
        void client.confirm({ forcePort: true });
    }

    function cancelPort(): void {
        unrecognizedPort = null;
        client.cancel();
    }

    const redirectOptions = {
        https: [{ value: 'true', label: 'Enabled' }, { value: 'false', label: 'Disabled' }],
        permanent: [{ value: 'false', label: 'Temporary' }, { value: 'true', label: 'Permanent' }],
    };
</script>

    {#snippet row(item: Row)}
        {#if matchesDomainSearch(`${item.service ?? ''} ${item.url}`)}
            <DomainRow row={item} {canUpdate} labelsAreWritable={view.labelsAreWritable}
                checking={busy === `checkDomainDns-${item.domainKey}` || busy === 'checkAllDns'}
                oncheck={() => client.checkDns(item.domainKey)}
                onedit={() => openEdit(item)}
                onremove={(payload) => client.remove(item.domainKey, payload.selectedActions)}
                onopendnsrecords={() => (client.recordsOpen = true)} />
        {/if}
    {/snippet}

<div id="application-domains-section" class="domains-overview-container flex flex-col gap-4">
    {#if view.labelsAreWritable}
        <Callout type="warning" title="Domains managed via labels" class="mb-4">
            Container label readonly mode is disabled. Domains must be set in the Labels section on the General page.
            {#if !view.isCompose}
                <AppLink class="mt-2 block font-medium underline" href={sectionProps.labelsUrl}>
                    Go to Container labels
                </AppLink>
            {/if}
        </Callout>
    {/if}

    {#if view.isCompose && view.composeServices.length === 0}
        <Callout type="info" title="No services">
            No non-database services found in the Docker Compose file. Domains can only be assigned to application
            services.
        </Callout>
    {/if}

    {#if !canUpdate}
        <Callout type="danger" title="Insufficient permissions">
            You don't have permission to manage domains. Contact your team administrator for access.
        </Callout>
    {/if}

    <SettingsSection id="domains-section" title="Domains" flush={hasRows} class="scroll-mt-28">
        {#snippet actions()}
            {#if hasRows}
                <div class="relative w-full sm:w-64">
                    <Reicon name="search" class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                    <input type="search" bind:value={domainSearch} aria-label="Search services or domains"
                        class="input h-8! w-full pl-8! text-[13px]!" placeholder="Search services or domains" />
                </div>
            {/if}
            <div class="flex flex-wrap items-center gap-2">
                {#if canUpdate}
                    <div class="relative shrink-0">
                        <DnsMenu showCheckAllDns={hasRows} domainConnectAvailable={view.domainConnectAvailable}
                            checking={busy === 'checkAllDns' || (busy ?? '').startsWith('checkDomainDns')}
                            oncheckall={() => client.checkDns(null)} oncloudflare={() => client.openCloudflare()}
                            onmanual={() => client.openManualDnsRecords()} />
                    </div>
                    {#if !view.labelsAreWritable && (!view.isCompose || view.composeServices.length > 0)}
                        <ModalInput title="Add domain" closeOutside={false} bind:open={addOpen}>
                            {#snippet content()}
                                <button type="button" class="button button-highlighted">
                                    <Reicon name="plus" class="size-3.5" />
                                    Add domain
                                </button>
                            {/snippet}
                            <form class="application-settings-form flex flex-col gap-4"
                                onsubmit={(event) => { event.preventDefault(); void addDomain(); }}>
                                {#if view.isCompose && view.composeServices.length > 0}
                                    <Listbox id="newDomainService" label="Service" required bind:value={addService}
                                        options={view.composeServices.map((serviceName) => ({ value: serviceName, label: serviceName }))} />
                                {/if}

                                <DomainInput id="newDomainParts" bind:parts={addParts} error={addError} onchange={() => (addPartsChanged = true)} />

                                <div class="flex flex-wrap items-center justify-between gap-2 pt-2">
                                    <Button loading={busy === 'generateDomain'} onclick={generateDomain}>
                                        Generate domain
                                    </Button>
                                    <div class="flex flex-wrap gap-2">
                                        <Button type="submit" isHighlighted showLoadingIndicator={false}>Save</Button>
                                    </div>
                                </div>
                            </form>
                        </ModalInput>
                    {/if}
                {/if}
            </div>
        {/snippet}

        {#if hasRows}
            <div class="data-table-header service-domains-overview-grid">
                <span>Domain</span>
                <span>Protocol redirect</span>
                <span>Domain redirect</span>
                <span>Internal port</span>
                <span>Search indexing</span>
                <span>DNS status</span>
                <span class="text-right">Actions</span>
            </div>
        {/if}


        {#if view.isCompose && view.composeServices.length === 0 && !hasRows}
            <Empty size="sm" title="No services available" description="No non-database services found in the Docker Compose file." iconName="globe" />
        {:else if view.isCompose && composeGroups.length === 0}
            <Empty size="sm" title="No domains configured"
                description="Add your first domain with the Add domain button above. Choose which service receives it." iconName="globe" />
        {:else if !hasRows}
            <Empty size="sm" title="No domains configured"
                description="Add your first domain with the Add domain button above, or generate one with the server wildcard domain." iconName="globe" />
        {:else if view.isCompose}
            <div>
                {#each composeGroups as group (group.name)}
                    {#if matchesDomainSearch(`${group.name} ${group.rows.map((item) => item.url).join(' ')}`)}
                        <section id="application-compose-domain-group-{serviceRedirectWireKey(group.name)}"
                            class="border-b border-neutral-200 last:border-b-0 dark:border-white/10">
                            <div class="flex w-full items-center justify-between gap-3 border-b border-neutral-200 bg-neutral-50 px-4 py-3 dark:border-white/10 dark:bg-white/[0.04]">
                                <span class="min-w-0 flex-1 truncate text-sm font-medium text-black dark:text-white">{group.name}</span>
                            </div>
                            <div class="data-table w-full">
                                {#each group.rows as item (item.domainKey)}
                                    {@render row(item)}
                                {/each}
                            </div>
                        </section>
                    {/if}
                {/each}
                <!-- Always in the DOM, like x-show: the last group keeps its bottom border. -->
                <div class="px-4 py-8" style:display={domainSearch.trim() && !composeGroups.some((group) => matchesDomainSearch(`${group.name} ${group.rows.map((item) => item.url).join(' ')}`)) ? null : 'none'}>
                    <Empty size="sm" title="No domains found" description="No service or domain matches your search." iconName="search" />
                </div>
            </div>
        {:else}
            <div class="data-table w-full">
                {#each view.rows as item (item.domainKey)}
                    {@render row(item)}
                {/each}
            </div>
            {#if domainSearch.trim() && !view.rows.some((item) => matchesDomainSearch(item.url))}
                <div class="px-4 py-8">
                    <Empty size="sm" title="No domains found" description="No domain matches your search." iconName="search" />
                </div>
            {/if}
        {/if}
    </SettingsSection>

    {#if hasRows && !view.labelsAreWritable}
        <SettingsSection id="domain-redirects-section" title="Redirects" helper="Applies to all domains of this application.">
            <div class="grid gap-4 lg:grid-cols-2">
                {#if hasHttpsDomains}
                    <Listbox id="isForceHttpsEnabled" label="Redirect HTTP to HTTPS" disabled={!canUpdate}
                        helper="Disable only when Cloudflare Tunnel or another proxy connects to Coolify over HTTP. Keep enabled when Cloudflare uses Full or Full (Strict) SSL."
                        options={redirectOptions.https}
                        bind:value={() => String(view.isForceHttpsEnabled), (value) => (view.isForceHttpsEnabled = value === 'true')}
                        onchange={() => setting('isForceHttpsEnabled', view.isForceHttpsEnabled)} />
                {/if}
                <Listbox id="isPermanentRedirectEnabled" label="Redirect type" disabled={!canUpdate}
                    helper="Applies to the HTTP to HTTPS and www redirects. Permanent (301/308) is better for SEO, but browsers cache it. Use Temporary (302/307) while you test a redirect."
                    options={redirectOptions.permanent}
                    bind:value={() => String(view.isPermanentRedirectEnabled), (value) => (view.isPermanentRedirectEnabled = value === 'true')}
                    onchange={() => setting('isPermanentRedirectEnabled', view.isPermanentRedirectEnabled)} />
            </div>
        </SettingsSection>
    {/if}

    {#if sectionProps.ingress}
        <IngressOptions ingress={sectionProps.ingress} labelsUrl={sectionProps.labelsUrl} />
    {/if}

    <!-- The dialog wrapper of the Blade view: an empty last row of the column, with its gap. -->
    <div class="relative h-auto w-auto"></div>
    <!-- One dialog for address edits and automatically saved domain settings. -->
    <Dialog open={editOpen} title="Domain settings" onclose={() => (editOpen = false)}
        class="flex max-h-[calc(100dvh-2rem)] w-full flex-col overflow-hidden lg:w-auto lg:min-w-2xl lg:max-w-4xl">
        <div class="application-settings-section-body relative flex min-h-0 flex-1 flex-col overflow-hidden">
            <form class="flex min-h-0 flex-1 flex-col" onsubmit={(event) => { event.preventDefault(); void updateDomain(); }}>
                <div data-testid="domain-settings-scroll" class="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto overscroll-contain pb-4">
                    {#if edit.service}
                        <div class="w-full">
                            <div class="mb-1.5 flex h-4 w-full items-center gap-1.5">
                                <label for="domains-edit-service" class="mb-0! flex items-center gap-1 text-sm font-medium leading-4">Service</label>
                            </div>
                            <input id="domains-edit-service" type="text" class="input" readonly value={edit.service} />
                        </div>
                    {/if}

                    <DomainInput id="editingDomainParts" bind:parts={edit.parts} error={editError}
                        inheritsPort inheritedPort={edit.inheritedPort} onchange={() => (edit.partsChanged = true)} />

                    {#if !view.labelsAreWritable && canUpdate}
                        <div class="grid grid-cols-1 gap-4 border-t border-neutral-200 pt-4 sm:grid-cols-2 dark:border-white/10">
                            <Listbox id="application-domain-indexing" label="Search engine indexing" portal bind:value={edit.indexing}
                                options={[{ value: 'index', label: 'Indexable' }, { value: 'noindex', label: 'Noindex' }]} />
                            <Listbox id="application-domain-direction" label="www redirect" portal bind:value={edit.redirect}
                                helper={view.isCompose ? 'Applies to all domains for this Compose service.' : 'Applies to all domains for this application.'}
                                options={[
                                    { value: 'both', label: 'No redirect' },
                                    { value: 'www', label: 'Redirect to www' },
                                    { value: 'non-www', label: 'Redirect to non-www' },
                                ]} />
                        </div>
                    {/if}
                </div>

                <div data-testid="domain-settings-footer" class="shrink-0 border-t border-neutral-200 pt-4 dark:border-white/10">
                    <div class="flex flex-wrap items-center justify-between gap-2">
                        <Button loading={busy === 'regenerateEditingDomain'} onclick={regenerateHost}>
                            Regenerate hostname
                        </Button>
                        <Button type="submit" isHighlighted loading={busy === 'updateDomain'}>Save</Button>
                    </div>
                </div>
            </form>
        </div>
    </Dialog>

    <DomainConflictModal conflicts={client.conflicts} bind:open={client.conflictOpen} onconfirm={client.proceed} />

    <Dialog open={unrecognizedPort !== null} title="Use a different port?" centered headerClass=""
        class="w-full lg:min-w-[36rem] lg:max-w-2xl" onclose={cancelPort}>
        <div class="application-settings-section-body">
            <Callout type="warning" title="Unrecognized internal port" class="mb-4">
                Port <strong>{unrecognizedPort}</strong> is not listed in Ports Exposes
                and is not used by any application domain. The proxy will still route to it,
                but the container may not be listening there.
            </Callout>

            <div class="mt-4 flex flex-wrap justify-end gap-2 border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                <Button authDisabled={!canUpdate} disabled={!canUpdate} onclick={cancelPort}>Cancel</Button>
                <Button isError authDisabled={!canUpdate} disabled={!canUpdate} onclick={confirmPort}>
                    Use this port anyway
                </Button>
            </div>
        </div>
    </Dialog>

    <DnsDialogs {view} {client} checkAllUrl={sectionProps.urls.checkDns} />
</div>

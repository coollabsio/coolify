<script lang="ts">
    // livewire/project/cluster-application/partials/domains.blade.php (Sections\ClusterDomainsSection): the public domains,
    // the internal DNS name, the DNS records, the redirects, and the ingress options of a cluster application.
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import DomainInput, { type DomainParts } from '@/components/ui/DomainInput.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxOption, type ListboxValue } from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import RowAction from '@/components/ui/table/RowAction.svelte';
    import RowActions from '@/components/ui/table/RowActions.svelte';
    import { clickOutside } from '@/lib/shell.svelte';
    import { toast } from '@/lib/toast';
    import { easeDefault } from '@/lib/transitions';
    import { untrack } from 'svelte';
    import type { TransitionConfig } from 'svelte/transition';
    import { sectionRequest, type SectionResource } from '../section';
    import DnsRecords from './cluster-domains/DnsRecords.svelte';
    import DomainRow from './cluster-domains/DomainRow.svelte';
    import IngressOptions from './cluster-domains/IngressOptions.svelte';
    import ManualRecords from './cluster-domains/ManualRecords.svelte';
    import type { ClusterDomain, ClusterDomainsProps } from './cluster-domains/types';

    let { sectionProps }: { resource: SectionResource; sectionProps: ClusterDomainsProps } = $props();

    const { routes, internalDns, ingress, urls, canUpdate } = $derived(sectionProps);
    const internalHost = $derived(internalDns ? `${internalDns.name}${internalDns.suffix}` : null);
    // The internal DNS name is the first row of the table, so the table shows without public domains too.
    const hasTable = $derived(routes.length > 0 || internalHost !== null);
    const hostPlaceholder = $derived(sectionProps.suggestedDomain ?? 'app.example.com');
    const pathHelper = 'Optional path prefix, like /api. Ingress removes it before the request reaches the application.';
    // The heading links to the domains.
    const reload = { reload: ['sectionProps', 'layout'] };

    let search = $state('');
    let menuOpen = $state(false);
    let recordsOpen = $state(false);
    let removing = $state<ClusterDomain | null>(null);
    let busy = $state<string | null>(null);

    const matchesSearch = (value: string): boolean => value.toLowerCase().includes(search.trim().toLowerCase());
    const noMatch = $derived(search.trim() !== '' && ![...routes.map((route) => route.displayUrl), ...(internalHost ? [internalHost] : [])].some(matchesSearch));

    /** x-transition.origin.top.right: fade and scale from 95 %, 150 ms in and 75 ms out. */
    function menuTransition(_node: Element, { duration }: { duration: number }): TransitionConfig {
        return { duration, easing: easeDefault, css: (t) => `opacity: ${t}; transform: scale(${0.95 + 0.05 * t}); transform-origin: top right` };
    }

    const newDomain = (): DomainParts => ({ scheme: 'https', host: '', port: sectionProps.routes[0]?.port ?? '80', path: '' });
    let addOpen = $state(false);
    let addForm = $state<{ parts: DomainParts; error?: string }>({ parts: untrack(newDomain) });

    let editOpen = $state(false);
    let editForm = $state<{ parts: DomainParts; error?: string; route: { host: string; path: string } | null; indexing: string; redirect: string }>({
        parts: { scheme: 'https', host: '', port: '', path: '' }, route: null, indexing: 'index', redirect: 'both',
    });

    async function run<T = Record<string, unknown>>(name: string, url: string, data: Record<string, unknown>, options: { reload: string[] } = reload): ReturnType<typeof sectionRequest<T>> {
        busy = name;
        const result = await sectionRequest<T>(url, data, options);
        busy = null;
        return result;
    }

    async function addDomain(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        const { ok, errors } = await run('add', urls.add, { ...addForm.parts });
        addForm.error = errors.host;
        if (ok) {
            // A new form takes the port of the first domain, which can be the domain that was just added.
            addForm = { parts: { ...newDomain(), port: sectionProps.routes[0]?.port ?? String(addForm.parts.port ?? 80) } };
            addOpen = false;
        }
    }

    function editDomain(route: ClusterDomain): void {
        editForm = {
            parts: { scheme: route.scheme, host: route.host, port: route.port, path: route.path },
            route: { host: route.host, path: route.path },
            indexing: route.noindex ? 'noindex' : 'index',
            redirect: sectionProps.wwwRedirect,
        };
        editOpen = true;
    }

    async function updateDomain(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        const { ok, errors } = await run('update', urls.update, {
            ...editForm.parts,
            routeHost: editForm.route?.host,
            routePath: editForm.route?.path,
            noindex: editForm.indexing === 'noindex',
            wwwRedirect: editForm.redirect,
        });
        editForm.error = errors.host;
        if (ok) {
            editOpen = false;
        }
    }

    async function generateDomain(form: { parts: DomainParts; error?: string }): Promise<void> {
        const { errors, body } = await run<{ domain?: { scheme: string; host: string } }>('generate', urls.generate, {}, { reload: [] });
        form.error = errors.host;
        if (body?.domain) {
            form.parts.host = body.domain.host;
            form.parts.scheme = body.domain.scheme;
        }
    }

    async function removeDomain(route: ClusterDomain): Promise<true> {
        const { errors } = await run('remove', urls.remove, { routeHost: route.host, routePath: route.path });
        if (errors.host) {
            toast('error', 'Error', errors.host);
        }
        return true;
    }

    type Redirect = 'forceHttps' | 'permanentRedirect';
    let redirects = $derived({ forceHttps: sectionProps.forceHttps, permanentRedirect: sectionProps.permanentRedirect });
    let redirectErrors = $state<Record<string, string>>({});

    async function saveRedirect(field: Redirect): Promise<void> {
        const { ok, errors } = await sectionRequest(urls.redirects, { [field]: redirects[field] }, reload);
        redirectErrors = errors;
        if (!ok) {
            redirects = { forceHttps: sectionProps.forceHttps, permanentRedirect: sectionProps.permanentRedirect };
        }
    }

    let dnsNameOpen = $state(false);
    // The dialog keeps the text of the user when it closes, but follows a saved name.
    let dnsName = $derived(internalDns?.name ?? '');
    let dnsNameError = $state<string | undefined>();

    async function saveDnsName(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        const { errors, body } = await run<{ done?: boolean }>('dns-name', urls.internalDns, { internalDnsName: dnsName });
        dnsNameError = errors.internalDnsName;
        if (body?.done) {
            dnsNameOpen = false;
        }
    }
</script>

{#snippet empty()}{/snippet}
{#snippet hiddenTrigger()}<span class="hidden"></span>{/snippet}
{#snippet dash(label: string)}
    <div class="service-domain-detail">
        <span class="service-domain-detail-label">{label}</span>
        <span class="text-neutral-400 dark:text-fg-faint">—</span>
    </div>
{/snippet}
{#snippet redirectListbox(field: Redirect, label: string, helper: string, options: ListboxOption[])}
    <Listbox id={field} {label} {helper} {options} disabled={!canUpdate} error={redirectErrors[field]}
        bind:value={() => String(redirects[field]), (value: ListboxValue) => (redirects = { ...redirects, [field]: value === 'true' })}
        onchange={() => saveRedirect(field)} />
{/snippet}

{#snippet actions()}
    {#if hasTable}
        <div class="relative w-full sm:w-64">
            <Reicon name="search" class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
            <input type="search" bind:value={search} aria-label="Search domains" class="input h-8! w-full pl-8! text-[13px]!" placeholder="Search domains" />
        </div>
    {/if}
    <div class="relative shrink-0" use:clickOutside={() => (menuOpen = false)}>
        <button type="button" class="button" onclick={() => (menuOpen = !menuOpen)} aria-haspopup="menu" aria-expanded={menuOpen}
            title="DNS records for this application">
            <Reicon name="globe" class="size-3.5" />
            DNS
            <span class={['inline-flex transition-transform', menuOpen && 'rotate-180']}>
                <svg xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24" stroke-width="2" stroke="currentColor" class="size-3.5 shrink-0 opacity-60">
                    <path stroke-linecap="round" stroke-linejoin="round" d="m8 9 4-4 4 4m0 6-4 4-4-4" />
                </svg>
            </span>
        </button>
        {#if menuOpen}
            <div in:menuTransition={{ duration: 150 }} out:menuTransition={{ duration: 75 }} role="menu"
                class="listbox-panel left-auto! right-0! z-[90]! w-56! min-w-56!">
                <button type="button" class="listbox-option justify-start! gap-2.5!" role="menuitem" onclick={() => { menuOpen = false; recordsOpen = true; }}>
                    <Reicon name="documentation" class="size-3.5 shrink-0 opacity-70" />
                    Manual records
                </button>
            </div>
        {/if}
    </div>
    {#if canUpdate}
        <ModalInput title="Add domain" closeOutside={false} bind:open={addOpen}>
            {#snippet content()}
                <button type="button" class="button button-highlighted">
                    <Reicon name="plus" class="size-3.5" />
                    Add domain
                </button>
            {/snippet}
            <form onsubmit={addDomain} class="application-settings-form flex flex-col gap-4">
                <DomainInput id="newDomainParts" bind:parts={addForm.parts} error={addForm.error} {hostPlaceholder} {pathHelper} />
                <div class="flex flex-wrap items-center justify-between gap-2 pt-2">
                    <Button onclick={() => generateDomain(addForm)} loading={busy === 'generate'}>Generate domain</Button>
                    <Button type="submit" isHighlighted loading={busy === 'add'}>Save</Button>
                </div>
            </form>
        </ModalInput>
    {/if}
{/snippet}

<div class="domains-overview-container flex flex-col gap-6">
    {#if !ingress.routesV2}
        <Callout type="warning" title="Some domain settings are not applied yet">
            Paths, the http protocol, www redirects, search indexing, and redirect settings need the latest
            Sentinel on every server of the cluster. Until then, ingress serves each domain on all paths and
            uses HTTPS when it has a certificate.
        </Callout>
    {/if}
    <SettingsSection id="cluster-application-domains" title="Domains" flush={hasTable} {actions}>
        {#if hasTable}
            <div class="data-table-header service-domains-overview-grid">
                <span>Domain</span>
                <span>Protocol redirect</span>
                <span>Domain redirect</span>
                <span>Internal port</span>
                <span>Search indexing</span>
                <span>HTTPS</span>
                <span class="text-right">Actions</span>
            </div>
            <div class="data-table w-full">
                {#if internalDns && internalHost}
                    <div class="env-table-item" style:display={matchesSearch(internalHost) ? null : 'none'}>
                        <div class="data-table-row service-domains-overview-grid">
                            <div class="flex min-w-0 items-center gap-2">
                                <span class="min-w-0 truncate text-[13px] text-black dark:text-fg" title={internalHost}>{internalHost}</span>
                                <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
                                <span class="shrink-0 cursor-help rounded border border-neutral-200 px-1.5 text-[11px] text-neutral-500 dark:border-white/10 dark:text-fg-dim"
                                    tabindex="0" data-tooltip-wrap data-tooltip="Other applications in the cluster reach this {internalDns.kind} on every port with this name. A change applies right away, without a redeploy.">Internal</span>
                            </div>
                            {@render dash('Protocol redirect')}
                            {@render dash('Domain redirect')}
                            <div class="service-domain-detail" title="Other applications in the cluster can connect to every port">
                                <span class="service-domain-detail-label">Internal port</span>
                                <span>All</span>
                            </div>
                            {@render dash('Search indexing')}
                            <div class="service-domain-mobile-summary" aria-label="Domain routing summary">
                                <span>All ports</span>
                            </div>
                            <div class="service-domain-dns flex min-w-0 items-center justify-center">
                                <span class="text-[12px] text-neutral-500 dark:text-fg-dim">Cluster only</span>
                            </div>
                            <div class="service-domain-actions flex items-center justify-end gap-1">
                                {#if canUpdate}
                                    <RowActions label="Internal DNS name actions">
                                        <RowAction onclick={() => (dnsNameOpen = true)} ariaLabel="Edit {internalHost}">Edit</RowAction>
                                    </RowActions>
                                {/if}
                            </div>
                        </div>
                    </div>
                {/if}
                {#each routes as route (`${route.host}|${route.path}`)}
                    <div class="env-table-item" style:display={matchesSearch(route.displayUrl) ? null : 'none'}>
                        <DomainRow domain={route} wwwRedirect={sectionProps.wwwRedirect} {canUpdate} onedit={() => editDomain(route)} onremove={() => (removing = route)} />
                    </div>
                {/each}
            </div>
            {#if noMatch}
                <div class="px-4 py-8">
                    <Empty size="sm" title="No domains found" description="No domain matches your search." iconName="search" />
                </div>
            {/if}
        {:else}
            <Empty size="sm" title="No domains configured" iconName="globe"
                description="Add your first domain with the Add domain button above, or generate an sslip.io domain." />
        {/if}
    </SettingsSection>

    <!-- The wrapper stays without records, like the nested Livewire component. -->
    <div>
        <DnsRecords dnsRecords={sectionProps.dnsRecords} {canUpdate} url={urls.dnsRecords} />
    </div>

    {#if routes.length > 0}
        <SettingsSection id="cluster-application-domain-redirects" title="Redirects" helper="Applies to all domains of this application.">
            <div class="grid gap-4 lg:grid-cols-2">
                {#if routes.some((route) => route.scheme === 'https')}
                    {@render redirectListbox('forceHttps', 'Redirect HTTP to HTTPS',
                        'Disable only when Cloudflare Tunnel or another proxy connects to the ingress servers over HTTP. Keep enabled when Cloudflare uses Full or Full (Strict) SSL.',
                        [{ value: 'true', label: 'Enabled' }, { value: 'false', label: 'Disabled' }])}
                {/if}
                {@render redirectListbox('permanentRedirect', 'Redirect type',
                    'Applies to the HTTP to HTTPS and www redirects. Permanent (308) is better for SEO, but browsers cache it. Use Temporary (307) while you test a redirect.',
                    [{ value: 'false', label: 'Temporary' }, { value: 'true', label: 'Permanent' }])}
            </div>
        </SettingsSection>
    {/if}
    {#if sectionProps.options}
        <!-- The options act on the traffic of the domains, so they show only when a domain exists. -->
        <div>
            <IngressOptions options={sectionProps.options} {canUpdate} {urls} />
        </div>
    {/if}

    {#if canUpdate && internalDns}
        <ModalInput title="Internal DNS name" closeOutside={false} bind:open={dnsNameOpen} content={hiddenTrigger}>
            <form onsubmit={saveDnsName} class="application-settings-form flex flex-col gap-4">
                <div class="flex items-end gap-2">
                    <div class="min-w-0 flex-1">
                        <Input id="internalDnsName" label="Internal DNS name" maxlength={63} required bind:value={dnsName} dirty={dnsName !== internalDns.name} error={dnsNameError} />
                    </div>
                    <span class="mb-2 font-mono text-xs text-neutral-500 dark:text-fg-faint">{internalDns.suffix}</span>
                </div>
                <p class="text-xs text-neutral-500 dark:text-fg-dim">
                    Applications that connect to <span class="font-mono">{internalHost}</span> must use the new name after a change.
                    {#if internalDns.stackAddress}
                        The stack address <span class="font-mono">{internalDns.stackAddress}</span> does not change.
                    {/if}
                </p>
                <div class="flex justify-end border-t border-neutral-200 pt-4 dark:border-white/10">
                    <Button type="submit" isHighlighted loading={busy === 'dns-name'}>Save</Button>
                </div>
            </form>
        </ModalInput>
    {/if}

    {#if canUpdate}
        <ModalInput title="Domain settings" closeOutside={false} bind:open={editOpen} content={hiddenTrigger}>
            <form onsubmit={updateDomain} class="application-settings-form flex flex-col gap-4">
                <DomainInput id="editingDomainParts" bind:parts={editForm.parts} error={editForm.error} {hostPlaceholder} {pathHelper} />
                <div class="grid grid-cols-1 gap-4 border-t border-neutral-200 pt-4 sm:grid-cols-2 dark:border-white/10">
                    <Listbox id="cluster-application-domain-indexing" label="Search engine indexing" portal bind:value={editForm.indexing as ListboxValue}
                        options={[{ value: 'index', label: 'Indexable' }, { value: 'noindex', label: 'Noindex' }]} />
                    <Listbox id="cluster-application-domain-direction" label="www redirect" helper="Applies to all domains of this application." portal
                        bind:value={editForm.redirect as ListboxValue} options={[
                            { value: 'both', label: 'No redirect' },
                            { value: 'www', label: 'Redirect to www' },
                            { value: 'non-www', label: 'Redirect to non-www' },
                        ]} />
                </div>
                <div class="flex flex-wrap items-center justify-between gap-2 border-t border-neutral-200 pt-4 dark:border-white/10">
                    <Button onclick={() => generateDomain(editForm)} loading={busy === 'generate'}>Generate domain</Button>
                    <Button type="submit" isHighlighted loading={busy === 'update'}>Save</Button>
                </div>
            </form>
        </ModalInput>
    {/if}

    <div>
        <ManualRecords bind:open={recordsOpen} {ingress} hosts={routes.length > 0 ? sectionProps.dnsHosts : []} />
        {#if removing}
            {@const route = removing}
            <ModalConfirmation buttonFullWidth title="Remove domain?" trigger={empty} bind:open={() => removing !== null, (open) => { if (!open) removing = null; }}
                actions={['This domain will be removed from the application.', 'Ingress servers stop routing it without a redeploy.']}
                confirmWithPassword={false} confirmWithText={false} step2ButtonText="Remove domain" onsubmit={() => removeDomain(route)} />
        {/if}
    </div>
</div>

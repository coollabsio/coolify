<script lang="ts">
    // Sections\ClusterStackDomainsSection: livewire/project/cluster-stack/partials/domains.blade.php.
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Input from '@/components/ui/Input.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import RowAction from '@/components/ui/table/RowAction.svelte';
    import RowActions from '@/components/ui/table/RowActions.svelte';
    import { sectionRequest, type SectionResource } from '../section';

    let { sectionProps }: {
        resource: SectionResource;
        sectionProps: {
            canUpdate: boolean;
            dnsLabel: string;
            searchDomain: string;
            services: { service: string; title: string; isDatabase: boolean; domains: string[]; domainsHref: string }[];
            urls: { dnsLabel: string };
        };
    } = $props();

    const columns = 'grid-template-columns: minmax(0, 1fr) 9rem 4rem';
    const services = $derived(sectionProps.services);

    let search = $state('');
    // The dialog keeps the text of the user when it closes and when a poll brings new props.
    // svelte-ignore state_referenced_locally
    let dnsLabel = $state(sectionProps.dnsLabel);
    // svelte-ignore state_referenced_locally
    let sentDnsLabel = $state(sectionProps.dnsLabel);
    let dnsLabelError = $state<string | undefined>();
    let dnsLabelOpen = $state(false);
    let saving = $state(false);

    function matchesSearch(...values: string[]): boolean {
        const query = search.trim().toLowerCase();
        return query === '' || values.some((value) => value.toLowerCase().includes(query));
    }

    async function saveDnsLabel(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        saving = true;
        sentDnsLabel = dnsLabel;
        const { errors, body } = await sectionRequest<{ values?: { dnsLabel: string } }>(sectionProps.urls.dnsLabel, { dnsLabel }, { reload: ['sectionProps', 'layout'] });
        dnsLabelError = errors.dnsLabel;
        if (body?.values) {
            dnsLabel = sentDnsLabel = body.values.dnsLabel;
            dnsLabelOpen = false;
        }
        saving = false;
    }
</script>

<div class="flex flex-col gap-6">
    <SettingsSection id="cluster-stack-domains" title="Domains"
        description="The addresses of the services of this stack. Each service manages its own public domains." flush>
        {#snippet actions()}
            <div class="relative w-full sm:w-64">
                <Reicon name="search" class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                <input type="search" bind:value={search} aria-label="Search domains" class="input h-8! w-full pl-8! text-[13px]!" placeholder="Search domains" />
            </div>
        {/snippet}

        <div class="data-table-header" style={columns}>
            <span>Domain</span>
            <span>Service</span>
            <span class="text-right">Actions</span>
        </div>
        <div class="data-table w-full">
            <!-- The internal addresses come first, like the internal DNS name of an application: every service, also a database. -->
            {#each services as service (service.service)}
                {@const host = `${service.service}.${sectionProps.searchDomain}`}
                <div class="env-table-item" style:display={matchesSearch(host, service.service) ? null : 'none'}>
                    <div class="data-table-row" style={columns}>
                        <div class="flex min-w-0 items-center gap-2">
                            <span class="min-w-0 truncate text-[13px] text-black dark:text-fg" title={host}>{host}</span>
                            <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
                            <span class="shrink-0 cursor-help rounded border border-neutral-200 px-1.5 text-[11px] text-neutral-500 dark:border-white/10 dark:text-fg-dim"
                                tabindex="0" data-tooltip-wrap data-tooltip="Services of this stack reach this service by its name, {service.service}. Other applications in the cluster use this address, on every port. The stack DNS label sets it.">Internal</span>
                        </div>
                        <span class="truncate text-[13px] text-neutral-600 dark:text-fg-dim">{service.title}</span>
                        <div class="flex items-center justify-end gap-1">
                            <RowActions label="Actions of {host}" panelClass="w-52!">
                                {#if sectionProps.canUpdate}
                                    <RowAction ariaLabel="Edit the stack DNS label" onclick={() => (dnsLabelOpen = true)}>Edit stack DNS label</RowAction>
                                {/if}
                                {#if !service.isDatabase}
                                    <RowAction href={service.domainsHref}>Manage domains</RowAction>
                                {/if}
                            </RowActions>
                        </div>
                    </div>
                </div>
            {/each}
            {#each services.filter((service) => !service.isDatabase) as service (service.service)}
                {#each service.domains as url, index (`${index}-${url}`)}
                    <div class="env-table-item" style:display={matchesSearch(url, service.service) ? null : 'none'}>
                        <div class="data-table-row" style={columns}>
                            <a href={url} target="_blank" rel="noopener noreferrer"
                                class="min-w-0 truncate text-[13px] text-black underline-offset-2 hover:underline dark:text-fg" title={url}>{url}</a>
                            <span class="truncate text-[13px] text-neutral-600 dark:text-fg-dim">{service.title}</span>
                            <div class="flex items-center justify-end gap-1">
                                <RowActions label="Actions of {url}">
                                    <RowAction href={service.domainsHref}>Manage domains</RowAction>
                                </RowActions>
                            </div>
                        </div>
                    </div>
                {/each}
            {/each}
        </div>
    </SettingsSection>

    {#if sectionProps.canUpdate}
        <ModalInput title="Stack DNS label" closeOutside={false} bind:open={dnsLabelOpen}>
            {#snippet content()}<span class="hidden"></span>{/snippet}
            <form onsubmit={saveDnsLabel} class="application-settings-form flex flex-col gap-4">
                <Callout type="warning" title="Changing the label changes every service address">
                    Every service of this stack gets a new address, for example
                    <span class="font-mono">{services[0]?.service ?? 'db'}.{sectionProps.searchDomain}</span> changes to the new label.
                    Update the applications that use the old addresses. Redeploy the stack after the change, so its services reach each other by their names again.
                </Callout>
                <div class="flex flex-wrap items-end gap-2">
                    <span class="mb-2 font-mono text-xs text-neutral-500 dark:text-fg-faint">&lt;service&gt;.</span>
                    <div class="min-w-0 flex-1">
                        <Input id="dnsLabel" label="Stack DNS label" maxlength={50} required bind:value={dnsLabel} dirty={dnsLabel !== sentDnsLabel} error={dnsLabelError} />
                    </div>
                    <span class="mb-2 font-mono text-xs text-neutral-500 dark:text-fg-faint">.coolify.internal</span>
                </div>
                <div class="flex justify-end pt-2">
                    <Button type="submit" isHighlighted loading={saving}>Save</Button>
                </div>
            </form>
        </ModalInput>
    {/if}
</div>

<script lang="ts">
    // livewire/destination/resources.blade.php (Livewire\Destination\Resources): the applications, databases, and
    // services on this Docker network, with a search.
    import SettingsLayout, { type SettingsLayoutData } from '@/components/destination/SettingsLayout.svelte';
    import UsedByTable from '@/components/shared/UsedByTable.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';

    type Row = { uuid: string; type: string; name: string; project: string | null; environment: string | null; url: string | null; search: string };

    let { layout, resources }: { layout: SettingsLayoutData; resources: Row[] } = $props();

    const ucfirst = (value: string): string => value.charAt(0).toUpperCase() + value.slice(1);
    const rows = $derived(resources.map((row) => ({ ...row, detail: ucfirst(row.type), url: row.url || null, searchText: row.search })));
</script>

<SettingsLayout {layout} menuLabel="Destination settings">
    <div class="application-settings-form">
        <SettingsSection title="Resources" description="Applications, databases, and services connected to this Docker network." flush>
            {#if resources.length === 0}
                <Empty title="No resources use this destination"
                    description="Resources will appear here after they are deployed to this network."
                    iconName="destinations" size="sm" />
            {:else}
                <UsedByTable {rows} detailLabel="Type" />
            {/if}
        </SettingsSection>
    </div>
</SettingsLayout>

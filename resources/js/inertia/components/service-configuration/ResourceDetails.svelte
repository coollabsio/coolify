<script lang="ts" module>
    export type ResourceDetailsData = {
        name: string;
        uuid: string;
        environment: { name: string; uuid: string } | null;
        project: { name: string; uuid: string } | null;
        server: { name: string; uuid: string } | null;
        stackApplications: { name: string; uuid: string }[];
        stackDatabases: { name: string; uuid: string }[];
    };
</script>
<script lang="ts">
    // livewire/project/shared/resource-details.blade.php (the Details dialog of a service).
    import CopyInput from '@/components/ui/CopyInput.svelte';

    let { details }: { details: ResourceDetailsData } = $props();

    const groups = $derived(
        [
            { title: 'Resource', item: { name: details.name, uuid: details.uuid } },
            { title: 'Environment', item: details.environment },
            { title: 'Project', item: details.project },
            { title: 'Server', item: details.server },
        ].filter((group) => group.item !== null) as { title: string; item: { name: string; uuid: string } }[],
    );
</script>

<div class="w-full max-h-[70vh] overflow-y-auto pr-1 pt-1">
    <div class="flex flex-col gap-6">
        {#each groups as group (group.title)}
            <div>
                <h3>{group.title}</h3>
                <div class="pt-2 grid grid-cols-1 gap-3 md:grid-cols-2">
                    <CopyInput label="Name" text={group.item.name} />
                    <CopyInput label="UUID" text={group.item.uuid} />
                </div>
            </div>
        {/each}

        {#if details.stackApplications.length > 0 || details.stackDatabases.length > 0}
            <div>
                <h3>Stack Sub-Resources</h3>
                <div class="pt-2 grid grid-cols-1 gap-3 md:grid-cols-2">
                    {#each details.stackApplications as item (item.uuid)}
                        <CopyInput label={`Application: ${item.name}`} text={item.uuid} />
                    {/each}
                    {#each details.stackDatabases as item (item.uuid)}
                        <CopyInput label={`Database: ${item.name}`} text={item.uuid} />
                    {/each}
                </div>
            </div>
        {/if}
    </div>
</div>

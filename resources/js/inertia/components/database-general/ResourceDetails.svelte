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
    // livewire/project/shared/resource-details.blade.php (Livewire Project\Shared\ResourceDetails): the names and
    // UUIDs of the resource, its environment, project, and server, inside the "Details" dialog.
    import CopyInput from '@/components/ui/CopyInput.svelte';

    let { details }: { details: ResourceDetailsData } = $props();
</script>

{#snippet group(title: string, items: { label: string; text: string }[])}
    <div>
        <h3>{title}</h3>
        <div class="pt-2 grid grid-cols-1 gap-3 md:grid-cols-2">
            {#each items as item (item.label + item.text)}
                <CopyInput label={item.label} text={item.text} />
            {/each}
        </div>
    </div>
{/snippet}

<div class="w-full max-h-[70vh] overflow-y-auto pr-1 pt-1">
    <div class="flex flex-col gap-6">
        {@render group('Resource', [{ label: 'Name', text: details.name }, { label: 'UUID', text: details.uuid }])}
        {#if details.environment}
            {@render group('Environment', [{ label: 'Name', text: details.environment.name }, { label: 'UUID', text: details.environment.uuid }])}
        {/if}
        {#if details.project}
            {@render group('Project', [{ label: 'Name', text: details.project.name }, { label: 'UUID', text: details.project.uuid }])}
        {/if}
        {#if details.server}
            {@render group('Server', [{ label: 'Name', text: details.server.name }, { label: 'UUID', text: details.server.uuid }])}
        {/if}
        {#if details.stackApplications.length || details.stackDatabases.length}
            {@render group('Stack Sub-Resources', [
                ...details.stackApplications.map((item) => ({ label: `Application: ${item.name}`, text: item.uuid })),
                ...details.stackDatabases.map((item) => ({ label: `Database: ${item.name}`, text: item.uuid })),
            ])}
        {/if}
    </div>
</div>

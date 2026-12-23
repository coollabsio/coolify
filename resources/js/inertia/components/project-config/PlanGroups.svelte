<script lang="ts" module>
    /** App\Services\ProjectConfig\ConfigPlanView::groups(): one row per resource. */
    export type ConfigPlanGroup = {
        key: string;
        kind: string;
        tag: string;
        destructive: boolean;
        removes: boolean;
        detail: string | null;
        fields: { path: string; value: string; destructive: boolean }[];
    };
</script>

<script lang="ts">
    // components/project-config/plan-groups.blade.php: the changes of one plan, one row per resource. A row with
    // field changes expands. A removed resource offers "Also delete its data" when `deleteData` is bound.
    import Reicon from '@/components/ui/Reicon.svelte';

    let { groups, compact = false, deleteData = $bindable(null), canDelete = false }: {
        groups: ConfigPlanGroup[];
        compact?: boolean;
        /** The keys of removed resources whose data the approval deletes (deleteDataModel). */
        deleteData?: string[] | null;
        canDelete?: boolean;
    } = $props();

    let open = $state<Record<string, boolean>>({});

    const tagClass = (group: ConfigPlanGroup): string => group.removes
        ? 'text-red-600 dark:text-red-400'
        : group.kind === 'create' ? 'text-emerald-600 dark:text-emerald-400' : 'text-neutral-500 dark:text-fg-dim';

    function toggleDelete(key: string, checked: boolean): void {
        const current = deleteData ?? [];
        deleteData = checked ? [...current.filter((item) => item !== key), key] : current.filter((item) => item !== key);
    }
</script>

{#if groups.length === 0}
    <p class="px-4 py-3 text-[13px] text-neutral-500 dark:text-fg-dim">No changes.</p>
{:else}
    <ul class="divide-y divide-neutral-200 dark:divide-white/[0.06]">
        {#each groups as group (group.key)}
            <li>
                <div class={['flex items-center gap-3', compact ? 'px-3 py-2' : 'px-4 py-2.5']}>
                    <button type="button" onclick={() => (open[group.key] = !open[group.key])} disabled={group.fields.length === 0}
                        class="flex min-w-0 flex-1 items-center gap-2 text-left disabled:cursor-default"
                        aria-expanded={!!open[group.key]}>
                        <Reicon name="chevron-down" class={[
                            'size-3.5 shrink-0 text-neutral-400 transition-transform duration-150 ease-out dark:text-fg-faint',
                            group.fields.length === 0 && 'invisible',
                            !open[group.key] && '-rotate-90',
                        ]} />
                        <code class="truncate text-[13px] font-medium text-black dark:text-fg">{group.key}</code>
                        <span class="shrink-0 text-[11px] font-medium {tagClass(group)}">{group.tag}</span>
                        {#if group.detail}
                            <span class="truncate text-[11px] text-neutral-500 dark:text-fg-faint">{group.detail}</span>
                        {/if}
                        {#if group.fields.length > 0}
                            <span class="shrink-0 text-[11px] text-neutral-500 dark:text-fg-faint">
                                {group.fields.length} {group.fields.length === 1 ? 'setting' : 'settings'}
                            </span>
                        {/if}
                        {#if group.destructive && !group.removes}
                            <span class="shrink-0 text-[11px] font-medium text-red-600 dark:text-red-400">destructive</span>
                        {/if}
                    </button>
                    {#if deleteData !== null && group.removes}
                        <label class="flex shrink-0 items-center gap-2 text-[12px] text-red-700 dark:text-red-300">
                            <input type="checkbox" value={group.key} checked={deleteData.includes(group.key)}
                                onchange={(event) => toggleDelete(group.key, event.currentTarget.checked)}
                                class="rounded border-red-300 text-red-600 focus:ring-red-500 dark:border-red-500/40 dark:bg-transparent"
                                disabled={!canDelete}>
                            Also delete its data
                        </label>
                    {/if}
                </div>
                {#if group.fields.length > 0 && open[group.key]}
                    <div class={['pb-2.5', compact ? 'pl-[34px] pr-3' : 'pl-[42px] pr-4']}>
                        <dl class="grid grid-cols-[minmax(8rem,auto)_1fr] gap-x-4 gap-y-1 text-[12px]">
                            {#each group.fields as field, index (index)}
                                <dt class={['font-mono text-neutral-500 dark:text-fg-dim', field.destructive && 'text-red-600 dark:text-red-400']}>{field.path}</dt>
                                <dd class="min-w-0 break-all font-mono text-neutral-800 dark:text-fg">{field.value}</dd>
                            {/each}
                        </dl>
                    </div>
                {/if}
            </li>
        {/each}
    </ul>
{/if}

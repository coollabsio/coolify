<script lang="ts">
    // The search, the target filter, and the "Schedules" table of livewire/project/application/backup/index.blade.php
    // (variant `application`: storage rows link to the schedule page, database rows open the schedule dialog, an
    // Executions column) and of
    // livewire/project/service/volume-backup/index.blade.php (variant `service`: rows open the schedule dialog,
    // database rows, an Actions column). Search, filter, and sort run in the browser, like the Alpine x-data.
    import S3StorageLabel from '@/components/database-backups/S3StorageLabel.svelte';
    import SortHeader from '@/components/ui/table/SortHeader.svelte';
    import TableDropdown from '@/components/ui/table/Dropdown.svelte';
    import TableLoading from '@/components/ui/table/Loading.svelte';
    import RowActions from '@/components/ui/table/RowActions.svelte';
    import RowAction from '@/components/ui/table/RowAction.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import { visit } from '@/lib/shell.svelte';
    import type { ScheduleRow } from './types';

    let {
        variant,
        rows,
        search: initialSearch = '',
        helper,
        emptyDescription,
        addStorageUrl = null,
        addStorageDescription = 'Backups copy the volumes and directory mounts of this application. Add one in Persistent Storage first.',
        canUpdate = false,
        onopen,
        onbackup,
        opening = false,
    }: {
        variant: 'application' | 'service';
        rows: ScheduleRow[];
        search?: string;
        helper: string;
        emptyDescription: string;
        /** The resource has nothing to back up: the empty table links to the page that adds a volume. */
        addStorageUrl?: string | null;
        addStorageDescription?: string;
        canUpdate?: boolean;
        /** Service rows and application database rows: open the schedule dialog. */
        onopen?: (row: ScheduleRow) => void;
        /** Service rows: "Back up now". */
        onbackup?: (row: ScheduleRow) => void;
        /** The schedule dialog is loading (wire:target="openSchedule"). */
        opening?: boolean;
    } = $props();

    // svelte-ignore state_referenced_locally (the ?search= of mount())
    let search = $state(initialSearch);
    let typeFilter = $state('all');
    let sortBy = $state('target_asc');

    const filterOptions = $derived.by(() => {
        const options = [{ value: 'all', label: 'All targets' }];
        const storageTypes = rows.filter((row) => row.kind === 'storage').map((row) => ({ value: row.type.toLowerCase(), label: row.type }));
        if (variant === 'service' || rows.some((row) => row.kind === 'database')) {
            storageTypes.push({ value: 'database', label: 'Database' });
        }
        for (const option of storageTypes) {
            if (!options.some((existing) => existing.value === option.value)) {
                options.push(option);
            }
        }
        return options;
    });

    const s3Count = (row: ScheduleRow): number => (row.saveS3 ? row.s3Names.length : -1);

    const filtered = $derived.by(() => {
        const query = search.toLowerCase();
        const list = rows.filter((row) => {
            const name = row.name.toLowerCase();
            const type = row.type.toLowerCase();
            const frequency = row.frequency.toLowerCase();
            const matchesSearch = !query || name.includes(query) || type.includes(query) || frequency.includes(query);
            return matchesSearch && (typeFilter === 'all' || type === typeFilter);
        });
        const [column, direction] = sortBy.split('_');
        const values: Record<string, (row: ScheduleRow) => string | number> = {
            target: (row) => row.name.toLowerCase(),
            type: (row) => row.type.toLowerCase(),
            schedule: (row) => row.frequency.toLowerCase(),
            status: (row) => row.status,
            s3: s3Count,
            lastrun: (row) => row.lastRunAt,
            executions: (row) => row.executions,
        };
        const value = values[column] ?? values.target;
        const order = direction === 'desc' ? -1 : 1;
        return [...list].sort((left, right) => {
            const a = value(left);
            const b = value(right);
            const compared = typeof a === 'number' && typeof b === 'number' ? a - b : String(a).localeCompare(String(b));
            return order * compared || left.name.toLowerCase().localeCompare(right.name.toLowerCase());
        });
    });

    function toggleType(type: string): void {
        typeFilter = typeFilter === type.toLowerCase() ? 'all' : type.toLowerCase();
    }

    const rowClass = 'data-table-row backup-table-grid text-[13px] text-neutral-700 dark:text-fg-dim';
    const serviceRowClass = 'data-table-row backup-table-grid cursor-pointer text-left text-[13px] text-neutral-700 service-backup-table-grid dark:text-fg-dim';
</script>

{#snippet nameCell(row: ScheduleRow)}
    <!-- The target cell of components/database-backup-row.blade.php. -->
    <span class="min-w-0 truncate">
        <span class="font-medium text-neutral-950 dark:text-fg">{row.name}</span>
        {#if row.removedFromCompose}
            <span class="block truncate text-xs text-warning"
                title="This database is no longer in the Compose file, so its backups are disabled.">Removed from Compose file</span>
        {/if}
    </span>
{/snippet}

{#snippet s3Cell(row: ScheduleRow)}
    <S3StorageLabel enabled={row.saveS3} names={row.s3Names} tooltip={row.s3Tooltip} />
{/snippet}

<div class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
    <div class="relative w-full sm:max-w-sm">
        <Reicon name="search"
            class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
        <input type="search" bind:value={search} placeholder="Search backups" aria-label="Search backups"
            class="input h-8! w-full py-0! pr-8! pl-8!" />
        {#if search}
            <button onclick={() => (search = '')} type="button"
                class="absolute top-1/2 right-2 flex size-5 -translate-y-1/2 items-center justify-center rounded text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.07] dark:hover:text-fg"
                aria-label="Clear search">
                <span class="text-sm leading-none">×</span>
            </button>
        {/if}
    </div>

    <div class="flex items-center gap-2">
        <TableDropdown panelClass="w-48!">
            {#snippet trigger(open)}
                <button type="button" class="button" aria-haspopup="listbox" aria-expanded={open}>
                    <svg class="size-3.5 opacity-65" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                        <path d="M4 6h16M7 12h10M10 18h4" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" />
                    </svg>
                    Filter
                </button>
            {/snippet}
            {#snippet children(close)}
                {#each filterOptions as option (option.value)}
                    <button type="button" class="listbox-option" onclick={() => { typeFilter = option.value; close(); }}>
                        <span class="flex-1">{option.label}</span>
                        {#if typeFilter === option.value}
                            <svg class="size-3.5 text-black dark:text-fg" viewBox="0 0 12 12" fill="none" aria-hidden="true">
                                <path d="m2.5 6.25 2.1 2.1 4.9-5" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round" />
                            </svg>
                        {/if}
                    </button>
                {/each}
            {/snippet}
        </TableDropdown>
    </div>
</div>

<SettingsSection title="Schedules" {helper} flush={rows.length > 0}>
    {#if variant === 'service' || rows.some((row) => row.kind === 'database')}
        <TableLoading loading={opening} text="Loading schedule..." />
    {/if}
    <!-- Always in the DOM like the x-cloak div, so the children of the section body stay the same. -->
    <div class={rows.length > 0 && filtered.length === 0 ? '' : 'hidden'}>
        <Empty size="sm" title="No backups found" description="No scheduled backups match your search." />
    </div>

    {#if rows.length === 0 && addStorageUrl}
        <Empty size="sm" title="No volume to back up" iconName="storages"
            description={addStorageDescription}>
            <AppLink href={addStorageUrl} class="button">Open Persistent Storage</AppLink>
        </Empty>
    {:else if rows.length === 0}
        <Empty size="sm" title="No scheduled backups" description={emptyDescription} iconName="storages" />
    {:else if variant === 'application'}
        <div class={['data-table flex w-full flex-col overflow-x-auto', filtered.length === 0 && 'hidden']}>
            <div class="data-table-header backup-table-grid">
                <SortHeader label="Target" asc="target_asc" desc="target_desc" bind:sortBy />
                <SortHeader label="Type" asc="type_asc" desc="type_desc" bind:sortBy />
                <SortHeader label="Schedule" asc="schedule_asc" desc="schedule_desc" bind:sortBy />
                <SortHeader label="Status" asc="status_asc" desc="status_desc" bind:sortBy />
                <SortHeader label="S3" asc="s3_asc" desc="s3_desc" bind:sortBy />
                <SortHeader label="Last run" asc="lastrun_asc" desc="lastrun_desc" first="desc" bind:sortBy />
                <SortHeader label="Executions" asc="executions_asc" desc="executions_desc" first="desc" bind:sortBy class="justify-self-end" />
            </div>
            {#each filtered as row (row.key)}
                {#if row.kind === 'database'}
                    <!-- components/database-backup-row.blade.php: opens the schedule dialog. -->
                    <div role="button" tabindex="0" class="{rowClass} cursor-pointer text-left"
                        onclick={() => onopen?.(row)} onkeydown={(event) => { if (event.key === 'Enter') { onopen?.(row); } }}>
                        {@render nameCell(row)}
                        <span class="min-w-0">
                            <button type="button" class="table-filter-value" title="Filter by {row.type}"
                                onclick={(event) => { event.stopPropagation(); toggleType(row.type); }}
                                onkeydown={(event) => { if (event.key === 'Enter') { event.stopPropagation(); } }}>{row.type}</button>
                        </span>
                        <span>{row.frequency}</span>
                        <span><StatusBadge status={row.statusLabel} type={row.statusType} /></span>
                        <span class="min-w-0">{@render s3Cell(row)}</span>
                        <span>{row.lastRun}</span>
                        <span class="text-right tabular-nums text-neutral-950 dark:text-fg">{row.executions}</span>
                    </div>
                {:else}
                    <a href={row.href} use:visit class={rowClass}>
                        <span class="min-w-0 truncate font-medium text-neutral-950 dark:text-fg" title={row.name}>{row.name}</span>
                        <span class="min-w-0">
                            <span role="button" tabindex="0" class="table-filter-value" title="Filter by {row.type}"
                                onclick={(event) => { event.preventDefault(); event.stopPropagation(); toggleType(row.type); }}
                                onkeydown={(event) => { if (event.key === 'Enter') { event.preventDefault(); event.stopPropagation(); toggleType(row.type); } }}>{row.type}</span>
                        </span>
                        <span>{row.frequency}</span>
                        <span><StatusBadge status={row.statusLabel} type={row.statusType} /></span>
                        <span class="min-w-0">{@render s3Cell(row)}</span>
                        <span>{row.lastRun}</span>
                        <span class="text-right tabular-nums text-neutral-950 dark:text-fg">{row.executions}</span>
                    </a>
                {/if}
            {/each}
        </div>
    {:else}
        <div class={['data-table w-full overflow-x-auto', filtered.length === 0 && 'hidden']}>
            <div class="flex min-w-[64rem] flex-col">
                <div class="data-table-header backup-table-grid service-backup-table-grid">
                    <SortHeader label="Target" asc="target_asc" desc="target_desc" bind:sortBy />
                    <SortHeader label="Type" asc="type_asc" desc="type_desc" bind:sortBy />
                    <SortHeader label="Schedule" asc="schedule_asc" desc="schedule_desc" bind:sortBy />
                    <SortHeader label="Status" asc="status_asc" desc="status_desc" bind:sortBy />
                    <SortHeader label="S3" asc="s3_asc" desc="s3_desc" bind:sortBy />
                    <SortHeader label="Last run" asc="lastrun_asc" desc="lastrun_desc" first="desc" bind:sortBy />
                    <span class="text-right">Actions</span>
                </div>
                {#each filtered as row (row.key)}
                    <div role="button" tabindex="0" class={serviceRowClass}
                        onclick={() => onopen?.(row)} onkeydown={(event) => { if (event.key === 'Enter') { onopen?.(row); } }}>
                        {#if row.kind === 'database'}
                            {@render nameCell(row)}
                        {:else}
                            <span class="min-w-0 truncate font-medium text-neutral-950 dark:text-fg" title={row.name}>{row.name}</span>
                        {/if}
                        <span class="min-w-0">
                            <button type="button" class="table-filter-value" title="Filter by {row.type}"
                                onclick={(event) => { event.stopPropagation(); toggleType(row.type); }}
                                onkeydown={(event) => { if (event.key === 'Enter') { event.stopPropagation(); } }}>{row.type}</button>
                        </span>
                        <span>{row.frequency}</span>
                        <span><StatusBadge status={row.statusLabel} type={row.statusType} /></span>
                        <span class="min-w-0">{@render s3Cell(row)}</span>
                        <span>{row.lastRun}</span>
                        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
                        <span class="flex justify-end" onclick={(event) => event.stopPropagation()}
                            onkeydown={(event) => { if (event.key === 'Enter') { event.stopPropagation(); } }}>
                            {#if canUpdate}
                                <RowActions label="Backup schedule actions">
                                    <RowAction disabled={!row.canBackup} title={row.backupTitle} onclick={() => onbackup?.(row)}>Back up now</RowAction>
                                    <RowAction onclick={() => onopen?.(row)}>Edit</RowAction>
                                </RowActions>
                            {/if}
                        </span>
                    </div>
                {/each}
            </div>
        </div>
    {/if}
</SettingsSection>

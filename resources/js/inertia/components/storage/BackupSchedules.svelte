<script lang="ts" module>
    import type { ListboxOption } from '@/components/ui/Listbox.svelte';

    /** StorageShowController::resources(). */
    export type StorageResources = {
        rows: {
            kind: 'database' | 'volume';
            id: number;
            name: string;
            /** Volume backups: the target type and the resource. */
            subtitle: string | null;
            link: string | null;
            frequency: string;
            frequencyLink: string | null;
            enabled: boolean;
            /** The lowercase texts that the search matches. */
            search: string[];
        }[];
        storageId: number;
        storageOptions: ListboxOption[];
    };
</script>

<script lang="ts">
    // livewire/storage/resources.blade.php (Livewire\Storage\Resources): the backup schedules that write to this
    // storage. Move sends the schedule to the storage of its listbox; the trash button removes this storage from it.
    import { router } from '@inertiajs/svelte';
    import { requestJson, showToasts, type ServerToast } from '@/components/server/api';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import { submitConfirmation } from '@/lib/confirmation';

    let { resources, urls }: { resources: StorageResources; urls: { moveBackup: string; removeBackup: string } } = $props();

    type Row = StorageResources['rows'][number];
    const rowKey = (row: Row): string => `${row.kind}-${row.id}`;

    // $selectedStorages / $selectedVolumeStorages: each schedule starts on this storage.
    let selected = $state<Record<string, ListboxValue>>({});
    const selectedFor = (row: Row): ListboxValue => selected[rowKey(row)] ?? resources.storageId;

    // x-model.debounce.150ms="search"
    let search = $state('');
    let searchTimer: ReturnType<typeof setTimeout> | undefined;
    function onSearchInput(event: Event & { currentTarget: HTMLInputElement }): void {
        const value = event.currentTarget.value;
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => (search = value), 150);
    }
    $effect(() => () => clearTimeout(searchTimer));
    const visible = (row: Row): boolean => search === '' || row.search.some((text) => text.includes(search.toLowerCase()));

    async function move(row: Row): Promise<void> {
        const value = selectedFor(row);
        const body = await requestJson<{ toasts: ServerToast[] }>(urls.moveBackup, {
            method: 'POST',
            data: { kind: row.kind, backupId: row.id, newStorageId: typeof value === 'number' || typeof value === 'string' ? value : null },
        });
        if (!body) {
            return;
        }
        showToasts(body.toasts);
        delete selected[rowKey(row)];
        router.reload({ only: ['resources'] });
    }

    const rowClass = 'grid min-h-14 min-w-[780px] grid-cols-[minmax(12rem,1fr)_9rem_7rem_minmax(12rem,1.2fr)_4.5rem] items-center border-b border-neutral-200 px-4 py-2.5 text-[12px] last:border-b-0 dark:border-white/[0.07]';
</script>

<div class="application-settings-form">
    <SettingsSection title="Backup schedules" description="Schedules currently writing backup data to this storage." flush>
        {#if resources.rows.length === 0}
            <Empty title="No backup schedules use this storage"
                description="Select this storage from a database or volume backup schedule to see it here."
                iconName="storages" size="sm" />
        {:else}
            <div class="border-b border-neutral-200 p-3 dark:border-white/[0.08]">
                <div class="relative w-full max-w-sm">
                    <Reicon name="search" class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                    <input type="search" placeholder="Search backup schedules" oninput={onSearchInput}
                        class="h-8! w-full rounded-lg! border-neutral-200! bg-white! py-0! pr-3! pl-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint">
                </div>
            </div>

            <div class="overflow-x-auto">
                <div class="grid min-w-[780px] grid-cols-[minmax(12rem,1fr)_9rem_7rem_minmax(12rem,1.2fr)_4.5rem] border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
                    <div>Backup target</div>
                    <div>Frequency</div>
                    <div>Status</div>
                    <div>Storage</div>
                    <div class="text-right">Actions</div>
                </div>
                {#each resources.rows as row (rowKey(row))}
                    <div class={rowClass} style:display={visible(row) ? null : 'none'}>
                        <div class="min-w-0">
                            {#if row.kind === 'volume'}
                                <div class="truncate font-medium text-black dark:text-fg">{row.name}</div>
                                <div class="truncate text-neutral-500 dark:text-fg-dim">{row.subtitle}</div>
                            {:else if row.link}
                                <AppLink class="truncate font-medium text-black hover:underline dark:text-fg" href={row.link}>{row.name}</AppLink>
                            {:else}
                                <span class="truncate font-medium text-black dark:text-fg">{row.name}</span>
                            {/if}
                        </div>
                        {#if row.kind === 'volume'}
                            <div class="text-neutral-500 dark:text-fg-dim">{row.frequency}</div>
                        {:else}
                            <div>
                                {#if row.frequencyLink}
                                    <AppLink class="text-neutral-500 hover:underline dark:text-fg-dim" href={row.frequencyLink}>{row.frequency}</AppLink>
                                {:else}
                                    <span class="text-neutral-500 dark:text-fg-dim">{row.frequency}</span>
                                {/if}
                            </div>
                        {/if}
                        <div class="flex items-center">
                            <StatusBadge status={row.enabled ? 'Enabled' : 'Disabled'} type={row.enabled ? 'success' : 'warning'} />
                        </div>
                        <div class="flex items-end gap-2">
                            <Listbox id="{row.kind === 'database' ? 'selectedStorages' : 'selectedVolumeStorages'}.{row.id}" options={resources.storageOptions}
                                value={selectedFor(row)} onchange={(value) => { selected[rowKey(row)] = value; }} portal />
                            <button type="button" class="button shrink-0" onclick={() => move(row)}>Move</button>
                        </div>
                        <div class="flex justify-end">
                            <ModalConfirmation title="Remove this storage from the backup schedule?" confirmWithText={false} confirmWithPassword={false}
                                step2ButtonText="Remove storage"
                                actions={['Backups from this schedule will no longer be uploaded to this storage. S3 backup turns off when no other storage remains.']}
                                onsubmit={(payload) => submitConfirmation(urls.removeBackup, payload, { only: ['resources'], data: { kind: row.kind, backupId: row.id } })}>
                                {#snippet trigger()}
                                    <button type="button"
                                        class="icon-button shrink-0 text-red-500 hover:text-red-600 dark:text-red-400 dark:hover:text-red-300"
                                        title="Disable storage" aria-label="Remove this storage from the backup schedule">
                                        <Reicon name="trash" class="size-3.5" />
                                    </button>
                                {/snippet}
                            </ModalConfirmation>
                        </div>
                    </div>
                {/each}
            </div>
        {/if}
    </SettingsSection>
</div>

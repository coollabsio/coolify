<script lang="ts">
    // livewire/project/service/volume-backup/index.blade.php (Livewire Project\Service\VolumeBackup\Index): the
    // database and storage backup schedules of a service, the "Edit backup schedule" dialog (?backup_uuid=, like the
    // #[Url] property), and the executions of every schedule (Project\Service\BackupExecutions). The dialog of a
    // database schedule, "Database backup", and "Import backup" open the Livewire page (?ui=livewire): the Svelte
    // database backup endpoints serve standalone databases only.
    import { router } from '@inertiajs/svelte';
    import ResourceLayout from '@/components/resource/ResourceLayout.svelte';
    import type { ResourceLayoutData } from '@/components/resource/types';
    import { sectionRequest } from '@/components/resource/section';
    import Button from '@/components/ui/Button.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import CreateSchedule from '@/components/volume-backups/CreateSchedule.svelte';
    import ScheduleDanger from '@/components/volume-backups/ScheduleDanger.svelte';
    import ScheduleSettings from '@/components/volume-backups/ScheduleSettings.svelte';
    import ScheduleTable from '@/components/volume-backups/ScheduleTable.svelte';
    import ServiceExecutions from '@/components/volume-backups/ServiceExecutions.svelte';
    import type { CreateProps, ScheduleProps, ScheduleRow, ServiceExecutionsPage } from '@/components/volume-backups/types';
    import { onTeamEvent } from '@/lib/realtime';

    type DialogSchedule = { kind: 'database'; uuid: string; subtitle: string } | ({ kind: 'storage'; subtitle: string } & ScheduleProps);

    let { layout, backups, search, canUpdate, hasDatabaseTargets, create, runUrl, executions, executionUrls, schedule }: {
        layout: ResourceLayoutData;
        backups: ScheduleRow[];
        search: string;
        canUpdate: boolean;
        hasDatabaseTargets: boolean;
        create: CreateProps | null;
        runUrl: string;
        executions: ServiceExecutionsPage;
        executionUrls: { list: string; download: string; downloadStatus: string };
        schedule: DialogSchedule | null;
    } = $props();

    onTeamEvent('BackupCreated', ['backups']);
    onTeamEvent('ServiceChecked', ['backups']);
    onTeamEvent('ServiceStatusChanged', ['backups']);

    let dropdownOpen = $state(false);
    let createOpen = $state(false);
    let activeSection = $state<'general' | 'danger'>('general');
    let scheduleOpen = $state(false);
    let opening = $state(false);
    $effect(() => {
        scheduleOpen = schedule !== null;
    });

    const enabledCount = $derived(backups.filter((backup) => backup.enabled).length);
    const executionCount = $derived(backups.reduce((sum, backup) => sum + backup.executions, 0));

    function urlWith(backupUuid: string | null, ui: string | null = null): string {
        const url = new URL(window.location.href);
        url.searchParams.delete('backup_uuid');
        if (backupUuid) {
            url.searchParams.set('backup_uuid', backupUuid);
        }
        if (ui) {
            url.searchParams.set('ui', ui);
        }
        return url.pathname + url.search;
    }

    // openSchedule(): a database schedule opens the dialog of the Livewire page.
    function openSchedule(row: ScheduleRow): void {
        if (row.kind === 'database') {
            window.location.href = urlWith(row.uuid, 'livewire');
            return;
        }
        activeSection = 'general';
        opening = true;
        router.visit(urlWith(row.uuid), {
            only: ['schedule'], preserveState: true, preserveScroll: true, replace: true,
            onFinish: () => (opening = false),
        });
    }

    // closeScheduleModal() (modalClosed).
    function closeSchedule(): void {
        router.visit(urlWith(null), { only: ['schedule', 'backups'], preserveState: true, preserveScroll: true, replace: true });
    }

    function backupNow(row: ScheduleRow): void {
        void sectionRequest(runUrl, { type: row.kind, uuid: row.uuid }, { reload: ['backups'] });
    }

    const livewireUrl = $derived(urlWith(null, 'livewire'));
</script>

{#snippet stat(label: string, value: number)}
    <div>
        <p class="text-xs font-medium text-neutral-500 dark:text-fg-dim">{label}</p>
        <p class="mt-1 text-xl font-semibold tabular-nums text-neutral-950 dark:text-fg">{value}</p>
    </div>
{/snippet}

<ResourceLayout {layout}>
    <!-- The dialogs render into body (portal); the triggers are the table rows and the "Add backup" menu. -->
    <div class="hidden">
    {#if create}
        <ModalInput title="New storage backup" bind:open={createOpen}>
            {#snippet content()}<span></span>{/snippet}
            <CreateSchedule {create} />
        </ModalInput>
    {/if}
    {#if schedule}
        <ModalInput title="Edit backup schedule" subtitle={schedule.subtitle} bind:open={scheduleOpen} isLarge fixedHeight focusFirstField={false}
            onclose={closeSchedule}>
            {#snippet content()}<span></span>{/snippet}
            <div class="modal-flat-sections flex min-w-0 flex-col gap-6">
                <nav aria-label="Backup sections" class="flex min-w-0 flex-wrap gap-1 border-b border-neutral-200 pb-2 dark:border-white/[0.08]">
                    {#each [['general', 'General'], ['danger', 'Danger Zone']] as [key, label] (key)}
                        <button type="button" onclick={() => (activeSection = key as 'general' | 'danger')}
                            class={['inline-flex h-8 shrink-0 cursor-pointer items-center rounded-md px-3 text-[13px] font-medium transition-colors',
                                activeSection === key
                                    ? 'bg-coollabs/10 text-coollabs ring-1 ring-coollabs/25 dark:bg-brand/15 dark:text-brand-light dark:ring-brand-light/25'
                                    : 'text-neutral-500 hover:bg-black/5 hover:text-neutral-900 dark:text-fg-dim dark:hover:bg-white/[0.06] dark:hover:text-fg']}>
                            {label}
                        </button>
                    {/each}
                </nav>
                {#if schedule.kind === 'storage'}
                    {#key schedule.uuid}
                        <div class={activeSection === 'general' ? '' : 'hidden'}>
                            <ScheduleSettings {schedule} reload={['schedule', 'backups']} />
                        </div>
                        <div class={activeSection === 'danger' ? '' : 'hidden'}>
                            <ScheduleDanger {schedule} />
                        </div>
                    {/key}
                {/if}
            </div>
        </ModalInput>
    {/if}
    </div>

    <div class="application-settings-form flex min-w-0 flex-col gap-6">
        <SettingsSection title="Backups" helper="Manage database, persistent volume, and directory backup schedules for this service.">
            {#snippet actions()}
                {#if canUpdate}
                    <!-- Livewire Project\Service\ImportBackup has no Svelte port yet: the dialog opens the Livewire page. -->
                    <ModalInput title="Import backup" buttonTitle="Import backup">
                        <Empty size="sm" title="Import a backup" description="The import of a service backup opens in the Livewire page.">
                            <a class="button" href={livewireUrl}>Open the import</a>
                        </Empty>
                    </ModalInput>
                    <div class="relative">
                        <Button class="button-highlighted" onclick={() => (dropdownOpen = !dropdownOpen)} aria-haspopup="menu" aria-expanded={dropdownOpen}>
                            <Reicon name="plus" class="size-3.5" />
                            Add backup
                            <Reicon name="chevron-down" class="size-3 opacity-55" />
                        </Button>
                        {#if dropdownOpen}
                            <!-- svelte-ignore a11y_no_static_element_interactions -->
                            <div class="fixed inset-0 z-[89]" onclick={() => (dropdownOpen = false)} onkeydown={() => {}}></div>
                            <div role="menu" class="listbox-panel left-0! right-auto! z-[90]! w-52! min-w-52! sm:left-auto! sm:right-0!">
                                <button type="button" role="menuitem" class="listbox-option justify-start! gap-2.5!"
                                    onclick={() => { dropdownOpen = false; createOpen = true; }}>
                                    <Reicon name="storages" class="size-3.5" />
                                    Storage backup
                                </button>
                                {#if hasDatabaseTargets}
                                    <a role="menuitem" class="listbox-option justify-start! gap-2.5!" href={livewireUrl}>
                                        <Reicon name="database" class="size-3.5" />
                                        Database backup
                                    </a>
                                {/if}
                            </div>
                        {/if}
                    </div>
                {/if}
            {/snippet}

            <div class="grid gap-4 sm:grid-cols-3">
                {@render stat('Schedules', backups.length)}
                {@render stat('Enabled', enabledCount)}
                {@render stat('Total executions', executionCount)}
            </div>
        </SettingsSection>

        <ScheduleTable variant="service" rows={backups} {search} {canUpdate}
            helper="Database, persistent volume, and directory backup schedules for this service."
            emptyDescription="Add a database, persistent volume, or directory backup schedule to protect service data."
            onopen={openSchedule} onbackup={backupNow} {opening} />

        <ServiceExecutions {executions} urls={executionUrls} />
    </div>
</ResourceLayout>

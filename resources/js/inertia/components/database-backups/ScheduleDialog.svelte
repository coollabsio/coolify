<script lang="ts">
    // The "Edit backup schedule" dialog of livewire/project/database/scheduled-backups.blade.php: the General and
    // Danger Zone sections (x-backup-tabs context="service-schedule") of livewire/project/database/backup-edit.blade.php.
    // The general section is components/settings/backup/BackupSchedule.svelte with the database selection.
    import BackupSchedule, { type BackupScheduleSelectionContext } from '@/components/settings/backup/BackupSchedule.svelte';
    import Button from '@/components/ui/Button.svelte';
    import DangerZone from '@/components/ui/DangerZone.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { submitConfirmation } from '@/lib/confirmation';
    import DatabaseList from './DatabaseList.svelte';
    import type { ScheduleDialogProps } from './types';

    let { backup, databaseName, open = $bindable(false), focusFirstField = true, onclose }: {
        backup: ScheduleDialogProps;
        databaseName: string;
        open?: boolean;
        /** False for a dialog that is open on page load (wireOpen): the modal-input $watch does not run then. */
        focusFirstField?: boolean;
        onclose: () => void;
    } = $props();

    let activeSection = $state<'general' | 'danger'>('general');
    // The subtitle shows the saved frequency, like the selected backup of the Livewire dialog.
    // svelte-ignore state_referenced_locally
    const subtitle = `${databaseName} · ${backup.frequency} schedule`;

    // The first field of modal-input's $watch is the hidden search input of the "Database selection" listbox, so
    // with that listbox the focus stays on the close button (x-trap), also after a click.

    const tabs = [
        { key: 'general', label: 'General' },
        { key: 'danger', label: 'Danger Zone' },
    ] as const;
</script>

{#snippet empty()}<span></span>{/snippet}

{#snippet selection({ form, save, isFieldDirty }: BackupScheduleSelectionContext)}
    {#if backup.selection?.kind === 'list'}
        <div class="grid w-full gap-4">
            <Listbox id="dumpAll" label="Database selection" value={String(form.dump_all)}
                options={[{ value: 'true', label: 'All databases' }, { value: 'false', label: 'Specific databases' }]}
                onchange={(value) => { form.dump_all = value === 'true'; void save(); }} />
            {#if !backup.dump_all}
                <DatabaseList id={`database-backup-${backup.uuid}-databases-to-back-up`} label={backup.selection.label}
                    helper={backup.selection.helper} value={form.databases_to_backup}
                    onchange={(value) => (form.databases_to_backup = value)} />
            {/if}
        </div>
    {:else if backup.selection?.kind === 'input'}
        <Input label={backup.selection.label} helper={backup.selection.helper} id="databasesToBackup"
            value={form.databases_to_backup ?? ''} oninput={(event) => (form.databases_to_backup = (event.currentTarget as HTMLInputElement).value)}
            dirty={isFieldDirty('databases_to_backup')} />
    {/if}
{/snippet}

<ModalInput title="Edit backup schedule" {subtitle} bind:open {onclose} focusFirstField={focusFirstField && backup.selection?.kind !== 'list'} isLarge fixedHeight content={empty}>
    <div class="modal-flat-sections flex min-w-0 flex-col gap-6">
        <nav aria-label="Backup sections"
            class="flex min-w-0 flex-wrap gap-1 border-b border-neutral-200 pb-2 dark:border-white/[0.08]">
            {#each tabs as tab (tab.key)}
                <button type="button" onclick={() => (activeSection = tab.key)}
                    class={[
                        'inline-flex h-8 shrink-0 cursor-pointer items-center rounded-md px-3 text-[13px] font-medium transition-colors',
                        activeSection === tab.key
                            ? 'bg-coollabs/10 text-coollabs ring-1 ring-coollabs/25 dark:bg-brand/15 dark:text-brand-light dark:ring-brand-light/25'
                            : 'text-neutral-500 hover:bg-black/5 hover:text-neutral-900 dark:text-fg-dim dark:hover:bg-white/[0.06] dark:hover:text-fg',
                    ]}>
                    {tab.label}
                </button>
            {/each}
        </nav>

        <div style:display={activeSection === 'general' ? undefined : 'none'}>
            <div class="flex flex-col gap-6">
                <BackupSchedule {backup} urls={backup.urls} {selection} />
            </div>
        </div>
        <div style:display={activeSection === 'danger' ? undefined : 'none'}>
            <div class="flex flex-col gap-6">
                <div class="application-settings-form">
                    <SettingsSection title="Delete backup schedule"
                        description="Permanently remove this schedule and optionally its backup archives.">
                        <DangerZone title="This action cannot be undone.">
                            <p>You can select which backup archives to remove.</p>
                            {#snippet action()}
                                <ModalConfirmation title="Confirm Backup Schedule Deletion?" isErrorButton
                                    checkboxes={backup.deleteCheckboxes}
                                    actions={[
                                        'The selected backup schedule will be deleted.',
                                        'Scheduled backups for this database will stop if this is its only schedule.',
                                    ]}
                                    confirmationText={databaseName}
                                    confirmationLabel="Enter the database name to confirm deletion."
                                    shortConfirmationLabel="Database Name"
                                    onsubmit={(payload) => submitConfirmation(backup.urls.delete, payload)}>
                                    {#snippet trigger()}
                                        <Button isError>Delete schedule</Button>
                                    {/snippet}
                                </ModalConfirmation>
                            {/snippet}
                        </DangerZone>
                    </SettingsSection>
                </div>
            </div>
        </div>
    </div>
</ModalInput>

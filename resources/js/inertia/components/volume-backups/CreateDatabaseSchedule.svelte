<script lang="ts">
    // livewire/project/database/create-scheduled-backup.blade.php of a service or a Docker Compose application
    // (Livewire Project\Database\CreateScheduledBackup): the database picker and the frequency. The endpoint is
    // Web\Database\DatabaseBackupsController::create(), which answers with the page that opens the new schedule.
    import { router } from '@inertiajs/svelte';
    import { sectionRequest } from '@/components/resource/section';
    import Button from '@/components/ui/Button.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import type { ListboxOption } from '@/components/ui/Listbox.svelte';

    let { options, url, resourceKind, onsubmit }: {
        options: ListboxOption[];
        /** The create endpoint with `__database__` for the database uuid. */
        url: string;
        resourceKind: 'service' | 'application';
        /** The submit button closes the dialog (@click="modalOpen=false"). */
        onsubmit: () => void;
    } = $props();

    // mount(): the first database is selected.
    // svelte-ignore state_referenced_locally
    let selectedDatabaseUuid = $state<string | null>((options[0]?.value as string | undefined) ?? null);
    let frequency = $state('');
    let errors = $state<Record<string, string>>({});

    async function submit(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        const sent = frequency;
        // `finally { $this->frequency = '' }`.
        onsubmit();
        frequency = '';
        if (!selectedDatabaseUuid) {
            errors = { selectedDatabaseUuid: 'Select a database of this resource that supports scheduled backups.' };
            return;
        }
        const result = await sectionRequest<{ redirect?: string }>(
            url.replace('__database__', encodeURIComponent(selectedDatabaseUuid)), { frequency: sent }, { reload: [] },
        );
        errors = result.errors;
        if (result.ok && result.body?.redirect) {
            router.visit(result.body.redirect);
        }
    }
</script>

<form class="application-settings-form flex w-full flex-col gap-4" onsubmit={submit}>
    <Listbox id="selectedDatabaseUuid" label="Database" {options} bind:value={selectedDatabaseUuid}
        emptyText="No databases in this {resourceKind} support scheduled backups." required />
    {#if errors.selectedDatabaseUuid}
        <p class="text-xs text-error">{errors.selectedDatabaseUuid}</p>
    {/if}
    <Input placeholder="0 0 * * * or daily" id="frequency" bind:value={frequency}
        helper="You can use every_minute, hourly, daily, weekly, monthly, yearly or a cron expression." label="Frequency"
        required />
    <div class="flex justify-end border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
        <Button type="submit" isHighlighted>
            Add schedule
        </Button>
    </div>
</form>

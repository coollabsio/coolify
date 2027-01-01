<script lang="ts">
    // The "New scheduled backup" dialog of livewire/project/cluster-application/{database-backups,volume-backups}.blade.php.
    import { untrack } from 'svelte';
    import { sectionRequest } from '@/components/resource/section';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { openPage } from '@/lib/shell.svelte';
    import type { CreateSchedule } from './types';

    let { create, storagesHref }: { create: CreateSchedule; storagesHref: string } = $props();

    let volumeUuid = $state<ListboxValue>(null);
    let frequency = $state('daily');
    let s3StorageId = $state<ListboxValue>(untrack(() => create.s3StorageId));
    let errors = $state<Record<string, string>>({});
    let saving = $state(false);

    async function submit(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        saving = true;
        const result = await sectionRequest<{ redirect?: string }>(create.url, {
            ...(create.volumes ? { newVolumeUuid: volumeUuid } : {}),
            newFrequency: frequency,
            newS3StorageId: s3StorageId,
        }, { reload: [] });
        saving = false;
        errors = result.errors;
        if (result.ok && result.body?.redirect) {
            openPage(result.body.redirect);
        }
    }
</script>

<ModalInput title="New scheduled backup">
    {#snippet content()}
        <button type="button" class="button button-highlighted">
            <Reicon name="plus" class="size-3.5" />
            Add
        </button>
    {/snippet}
    <form onsubmit={submit} class="application-settings-form flex flex-col gap-4">
        {#if create.volumes}
            <Listbox id="cluster-volume-backup-volume" label="Volume" placeholder="Select a volume" options={create.volumes}
                portal required bind:value={volumeUuid} error={errors.newVolumeUuid} />
        {/if}
        <Input id="newFrequency" label="Frequency" required bind:value={frequency} error={errors.newFrequency}
            helper="Use every_minute, hourly, daily, weekly, monthly, yearly, or a cron expression." />
        {#if create.s3Options.length === 0}
            <Callout type="warning" title="No validated S3 storage">
                Add and validate an S3 storage of the team first.
                <AppLink class="underline" href={storagesHref}>Open S3 storage</AppLink>
            </Callout>
        {:else}
            <Listbox id={create.volumes ? 'cluster-volume-backup-s3' : 'cluster-database-backup-s3'} label="S3 storage"
                placeholder="Select an S3 storage" options={create.s3Options} portal required bind:value={s3StorageId}
                error={errors.newS3StorageId} />
        {/if}
        <div class="flex justify-end pt-2">
            <Button type="submit" isHighlighted disabled={create.s3Options.length === 0} loading={saving}>Save</Button>
        </div>
    </form>
</ModalInput>

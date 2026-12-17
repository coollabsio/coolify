<script lang="ts">
    // livewire/project/application/backup/create.blade.php (Livewire Project\Application\Backup\Create and
    // Project\Service\VolumeBackup\Create): the body of the "New scheduled backup" dialog. Picking a target that has a
    // schedule loads its frequency and links to it; saving creates or updates it and opens the schedule.
    import { router } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import { sectionRequest } from '@/components/resource/section';
    import { isSveltePath, keepSvelteUi } from '@/lib/shell.svelte';
    import type { CreateProps } from './types';

    let { create, lockedTarget = null }: { create: CreateProps; lockedTarget?: string | null } = $props();

    const targets = $derived(lockedTarget ? create.targets.filter((target) => target.value === lockedTarget) : create.targets);
    // svelte-ignore state_referenced_locally (mount(): the locked target, else the first one)
    let targetKey = $state<string | null>(lockedTarget ?? (create.targets[0]?.value as string | undefined) ?? null);
    let frequency = $state(untrack(() => (targetKey ? create.existing[targetKey]?.frequency : undefined) ?? 'daily'));
    let errors = $state<Record<string, string>>({});
    let saving = $state(false);

    const existing = $derived(targetKey ? create.existing[targetKey] ?? null : null);

    // updatedTargetKey(): an existing schedule brings its frequency.
    function selectTarget(value: unknown): void {
        targetKey = typeof value === 'string' ? value : null;
        const schedule = targetKey ? create.existing[targetKey] : undefined;
        if (schedule) {
            frequency = schedule.frequency;
        }
    }

    async function submit(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        saving = true;
        try {
            const result = await sectionRequest<{ redirect?: string }>(create.url, { targetKey, frequency }, { reload: [] });
            errors = result.errors;
            const redirect = result.body?.redirect;
            if (result.ok && redirect) {
                if (isSveltePath(new URL(redirect, window.location.href).pathname)) {
                    router.visit(redirect);
                } else {
                    window.location.href = keepSvelteUi(redirect);
                }
            }
        } finally {
            saving = false;
        }
    }
</script>

<form class="application-settings-form flex w-full flex-col gap-4" onsubmit={submit}>
    {#if targets.length === 0}
        <Empty size="sm" title="No backup targets"
            description="Add a persistent volume or directory mount before configuring a backup."
            iconName="storages" />
    {:else}
        {#if existing}
            <Callout type="info" title="This target already has a backup schedule">
                Each volume or directory has one schedule. Saving here updates it. To upload each backup to more
                S3 storages, select them in the S3 storages setting of the
                <AppLink class="underline" href={existing.url}>existing schedule</AppLink>.
            </Callout>
        {/if}
        <div class="grid gap-4 sm:grid-cols-2">
            <Listbox id="targetKey" label="Backup target" required options={targets} value={targetKey}
                disabled={lockedTarget !== null} error={errors.targetKey} onchange={selectTarget} />
            <Input id="frequency" placeholder="daily or 0 0 * * *" bind:value={frequency} error={errors.frequency}
                helper="Use every_minute, hourly, daily, weekly, monthly, yearly, or a cron expression."
                label="Frequency" required />
        </div>

        <div class="mt-2 flex justify-end border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
            <Button type="submit" class="button-highlighted" loading={saving}>
                {existing ? 'Update schedule' : 'Create schedule'}
            </Button>
        </div>
    {/if}
</form>

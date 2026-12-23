<script lang="ts">
    // The @teleport('#resource-action-hud-slot') of livewire/project/shared/storages/volume-backups.blade.php
    // (actionsInHeader): Enable/Disable and "Back up now" of the schedule in the top bar, from xl, on every section.
    import { teleport } from '@/components/server/api';
    import Button from '@/components/ui/Button.svelte';
    import { backupNow, toggleSchedule } from './actions';
    import type { ScheduleProps } from './types';

    let { schedule, reload = ['schedule'] }: { schedule: ScheduleProps; reload?: string[] } = $props();
</script>

{#if schedule.canUpdate}
    <!-- The flex item of the top bar itself, so that order-first puts it before the resource actions. -->
    <div use:teleport={'resource-action-hud-slot'} class="order-first mr-1 hidden items-center gap-1 xl:flex">
        {#if schedule.fields.enabled}
            <Button onclick={() => toggleSchedule(schedule, reload)}>Disable backup</Button>
        {:else}
            <Button onclick={() => toggleSchedule(schedule, reload)} isHighlighted>Enable backup</Button>
        {/if}
        <Button onclick={() => backupNow(schedule)}>Back up now</Button>
    </div>
{/if}

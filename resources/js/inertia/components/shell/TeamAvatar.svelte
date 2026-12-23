<script lang="ts">
    // components/team/avatar.blade.php
    import type { ShellTeam } from '@/lib/shell.svelte';

    let { team, class: className = '' }: { team: Pick<ShellTeam, 'name' | 'avatarUrl'>; class?: string } = $props();
</script>

{#if team.avatarUrl}
    <img src={team.avatarUrl} alt={team.name} class={['shrink-0 rounded-md object-cover', className]} />
{:else}
    <span class={['flex shrink-0 items-center justify-center rounded-md bg-neutral-200 font-semibold text-neutral-700 dark:bg-white/[0.1] dark:text-fg', className]}>
        {team.name.slice(0, 1).toUpperCase()}
    </span>
{/if}

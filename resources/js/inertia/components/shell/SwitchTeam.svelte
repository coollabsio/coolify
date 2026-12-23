<script lang="ts">
    // livewire/switch-team.blade.php, expanded variant (the shell always renders it expanded).
    import { router } from '@inertiajs/svelte';
    import Icon from '@/components/ui/Reicon.svelte';
    import TeamAvatar from './TeamAvatar.svelte';
    import { clickOutside, shellProps } from '@/lib/shell.svelte';
    import { alpineFade } from '@/lib/transitions';

    let open = $state(false);

    const teams = $derived(shellProps().teams);
    const currentTeam = $derived(teams.find((team) => team.current) ?? { name: shellProps().auth.team?.name ?? '', avatarUrl: null });

    function switchTo(teamId: number) {
        open = false;
        // App\Http\Controllers\Web\ShellController::switchTeam (same rules as App\Livewire\SwitchTeam).
        router.post('/shell/team', { team_id: teamId });
    }

    function newTeam() {
        open = false;
        // Opens the New team modal of the global search.
        window.dispatchEvent(new CustomEvent('open-create-modal-team'));
    }
</script>

<svelte:window onkeydown={(event) => event.key === 'Escape' && (open = false)} />

<div class="min-w-0">
    <div class="relative min-w-0">
        <button type="button" onclick={() => (open = !open)} use:clickOutside={() => (open = false)}
            title="Switch team"
            class="group/team flex h-8 items-center gap-1.5 rounded-lg px-2 -ml-1 text-left opacity-70 transition-[background-color,opacity] hover:bg-neutral-100 hover:opacity-100 dark:hover:bg-white/[0.05]">
            <TeamAvatar team={currentTeam} class="size-5 text-[11px]" />
            <span class="whitespace-nowrap text-[13px] font-semibold text-black dark:text-fg">{currentTeam.name}</span>
            <svg class="size-4 shrink-0 text-neutral-400 dark:text-fg-faint" viewBox="0 0 24 24" fill="none">
                <path d="M8 9l4-4 4 4M8 15l4 4 4-4" stroke="currentColor" stroke-width="1.6"
                    stroke-linecap="round" stroke-linejoin="round" />
            </svg>
        </button>
        {#if open}
            <div transition:alpineFade={{ duration: 120 }} class="listbox-panel left-0! z-[90]! max-h-72! min-w-56">
                <div class="px-2 py-1 text-[10px] font-semibold uppercase tracking-wide text-neutral-400 dark:text-fg-faint">
                    Teams
                </div>
                {#each teams as team (team.id)}
                    <button type="button" onclick={() => switchTo(team.id)}
                        class={['listbox-option', team.current && 'bg-neutral-100 font-medium dark:bg-white/[0.06]']}>
                        <TeamAvatar {team} class="size-5 text-[11px]" />
                        <span class="min-w-0 flex-1 truncate">{team.name}</span>
                    </button>
                {/each}
                <div class="mt-1 border-t border-neutral-200 pt-1 dark:border-white/[0.08]">
                    <button type="button" class="listbox-option w-full" onclick={newTeam}>
                        <Icon name="plus" class="size-3.5 shrink-0" />
                        <span class="min-w-0 flex-1 text-left">New team</span>
                    </button>
                </div>
            </div>
        {/if}
    </div>
</div>

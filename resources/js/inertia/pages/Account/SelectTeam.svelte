<script module lang="ts">
    export { default as layout } from '@/layouts/GuestLayout.svelte';
</script>

<script lang="ts">
    // livewire/select-team.blade.php (Livewire\SelectTeam): the teams of a user without an active team.
    import { router } from '@inertiajs/svelte';
    import AuthShell from '@/components/auth/AuthShell.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';

    let { teams, url }: { teams: { id: number; name: string }[]; url: string } = $props();

    let submitting = false;

    function selectTeam(teamId: number): void {
        if (submitting) {
            return;
        }
        submitting = true;
        router.post(url, { team_id: teamId }, { onFinish: () => (submitting = false) });
    }

    const initial = (name: string): string => (Array.from(name)[0] ?? '').toUpperCase();
</script>

<AuthShell title="Select a team"
    description="Choose the team you want to work in. Your choice is remembered for next time.">
    <div class="flex flex-col gap-2">
        {#each teams as team (team.id)}
            <button type="button" onclick={() => selectTeam(team.id)}
                class="group flex items-center gap-3 rounded-lg border border-neutral-200 px-3 py-2.5 text-left transition-colors hover:border-neutral-300 hover:bg-neutral-50 dark:border-white/[0.08] dark:hover:border-white/[0.16] dark:hover:bg-white/[0.04]">
                <span
                    class="flex size-8 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-[13px] font-semibold text-neutral-600 dark:bg-white/[0.06] dark:text-fg">
                    {initial(team.name)}
                </span>
                <span class="min-w-0 flex-1 truncate text-[13px] font-semibold text-black dark:text-fg">
                    {team.name}
                </span>
                <Reicon name="arrow-right" class="size-4 shrink-0 text-neutral-400 dark:text-fg-faint" />
            </button>
        {/each}
    </div>
</AuthShell>

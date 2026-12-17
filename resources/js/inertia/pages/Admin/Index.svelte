<script lang="ts">
    // livewire/admin/index.blade.php (App\Http\Controllers\Web\Admin\AdminController): the instance admin page of
    // Coolify Cloud: subscriber counts, the user lookup, and switching into a user.
    import { keepSvelteUi } from '@/lib/shell.svelte';
    import { postTeam } from '@/components/team/request';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';

    type FoundUser = { id: number; name: string; email: string; hasActiveSubscription: boolean };

    let { currentUser, activeSubscribers, inactiveSubscribers, impersonating }: {
        currentUser: { name: string; email: string };
        activeSubscribers: number;
        inactiveSubscribers: number;
        impersonating: boolean;
    } = $props();

    // wire:model="search" is deferred: the results show for the search of the last submit.
    let search = $state('');
    let submitted = $state('');
    let foundUsers = $state<FoundUser[]>([]);
    let searching = $state(false);

    async function submitSearch(): Promise<void> {
        searching = true;
        try {
            const query = search;
            const { ok, body } = await postTeam<{ users: FoundUser[] }>('/admin/search', { search: query });
            if (ok) {
                submitted = query;
                if (query !== '') {
                    foundUsers = body.users;
                }
            }
        } finally {
            searching = false;
        }
    }

    /** Switch user / Return to root user: a full page load of the page that the server names. */
    async function go(url: string, data: Record<string, unknown>): Promise<void> {
        const { ok, body } = await postTeam(url, data);
        if (ok && body.redirect) {
            window.location.href = keepSvelteUi(body.redirect);
        }
    }
</script>

<div class="mt-8 flex w-full max-w-none flex-col gap-6 lg:mt-3">
    <section class="grid gap-3 sm:grid-cols-3">
        <div class="rounded-[10px] border border-neutral-200 bg-white p-4 dark:border-white/[0.07] dark:bg-surface">
            <div class="text-xs font-medium text-neutral-500 dark:text-fg-dim">Current user</div>
            <div class="mt-2 truncate text-sm font-semibold text-black dark:text-fg">
                {currentUser.name}
            </div>
            <div class="mt-0.5 truncate text-xs text-neutral-500 dark:text-fg-faint">
                {currentUser.email}
            </div>
        </div>
        <div class="rounded-[10px] border border-neutral-200 bg-white p-4 dark:border-white/[0.07] dark:bg-surface">
            <div class="text-xs font-medium text-neutral-500 dark:text-fg-dim">Active subscribers</div>
            <div class="mt-2 text-2xl font-semibold tracking-tight text-black dark:text-fg">
                {activeSubscribers}
            </div>
        </div>
        <div class="rounded-[10px] border border-neutral-200 bg-white p-4 dark:border-white/[0.07] dark:bg-surface">
            <div class="text-xs font-medium text-neutral-500 dark:text-fg-dim">Inactive subscribers</div>
            <div class="mt-2 text-2xl font-semibold tracking-tight text-black dark:text-fg">
                {inactiveSubscribers}
            </div>
        </div>
    </section>

    {#if impersonating}
        <Callout type="warning" title="Impersonation is active">
            <div class="flex flex-wrap items-center justify-between gap-3">
                <span>You are viewing Coolify as {currentUser.name}.</span>
                <Button onclick={() => go('/admin/back', {})}>Return to root user</Button>
            </div>
        </Callout>
    {/if}

    <section class="application-settings-section">
        <div class="application-settings-section-header">
            <div>
                <h2>User lookup</h2>
                <p>Find an account and switch into it for support or administration.</p>
            </div>
        </div>
        <div class="application-settings-section-body p-0!">
            <form onsubmit={(event) => { event.preventDefault(); submitSearch(); }}
                class="flex items-end gap-2 border-b border-neutral-200 p-4 dark:border-white/[0.06]">
                <div class="max-w-md flex-1">
                    <Input id="search" bind:value={search} label="Name or email" placeholder="Search for a user…" />
                </div>
                <Button type="submit" loading={searching}>
                    <Reicon name="search" class="size-4" />
                    Search
                </Button>
            </form>

            {#if submitted}
                {#if foundUsers.length === 0}
                    <Empty size="sm" title="No users found" description={`No account matches ${submitted}.`} iconName="profile" />
                {:else}
                    <div class="data-table">
                        <div class="data-table-header admin-search-table-grid">
                            <span>Name</span>
                            <span>Email</span>
                            <span>Subscription</span>
                            <span class="text-right">Actions</span>
                        </div>
                        {#each foundUsers as user (user.id)}
                            <div class="data-table-row admin-search-table-grid border-b border-neutral-200 last:border-b-0 dark:border-white/[0.06]">
                                <div class="truncate text-[12px] font-semibold text-black dark:text-fg">
                                    {user.name}
                                </div>
                                <div class="truncate text-[11px] text-neutral-600 dark:text-fg-dim">
                                    {user.email}
                                </div>
                                <div>
                                    <StatusBadge status={user.hasActiveSubscription ? 'Active' : 'Inactive'}
                                        type={user.hasActiveSubscription ? 'success' : 'neutral'} />
                                </div>
                                <div class="flex justify-end">
                                    <button type="button" class="button" onclick={() => go('/admin/switch-user', { userId: user.id })}>
                                        Switch user
                                    </button>
                                </div>
                            </div>
                        {/each}
                        <div class="flex min-h-11 items-center border-t border-neutral-200 px-4 text-[11px] text-neutral-500 dark:border-white/[0.08] dark:text-fg-faint">
                            {foundUsers.length} {foundUsers.length === 1 ? 'matching user' : 'matching users'}
                        </div>
                    </div>
                {/if}
            {:else}
                <Empty size="sm" title="Search for an account" description="Enter a name or email address to begin." iconName="profile" />
            {/if}
        </div>
    </section>
</div>

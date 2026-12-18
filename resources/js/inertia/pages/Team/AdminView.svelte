<script lang="ts">
    // livewire/team/admin-view.blade.php (App\Http\Controllers\Web\Team\TeamAdminViewController): the users of the
    // instance. The search, the team filter, the sort, the page size, and the page are query parameters.
    import { router } from '@inertiajs/svelte';
    import TeamLayout, { type TeamLayoutProps } from '@/components/team/TeamLayout.svelte';
    import { visitWithQuery } from '@/components/team/queryVisit';
    import Empty from '@/components/ui/Empty.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import PageSizeSelect from '@/components/ui/PageSizeSelect.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import TablePagination from '@/components/ui/TablePagination.svelte';
    import { submitConfirmation, type ConfirmationPayload } from '@/lib/confirmation';

    type Filters = { search: string; teamFilter: string; sort: string; perPage: number };
    type InstanceUser = { id: number; name: string; email: string; initial: string };
    type Page<T> = { data: T[]; from: number; to: number; total: number; currentPage: number; lastPage: number };

    let { teamLayout, filters, users }: { teamLayout: TeamLayoutProps; filters: Filters; users: Page<InstanceUser> } = $props();

    const defaults = { search: '', teamFilter: 'all', sort: 'name_asc', perPage: 10, page: 1 };
    let loading = $state(false);
    // svelte-ignore state_referenced_locally (the input keeps what the user types while requests run)
    let searchInput = $state(filters.search);
    let searchTimer: ReturnType<typeof setTimeout> | undefined;
    $effect(() => () => clearTimeout(searchTimer));

    function load(changes: Partial<Filters & { page: number }>): void {
        visitWithQuery({ ...filters, page: 1, ...changes }, defaults, ['filters', 'users'], {
            onStart: () => (loading = true),
            onFinish: () => (loading = false),
        });
    }
    // wire:model.live.debounce.300ms="search"; updatedSearch() resets the page.
    function onSearchInput(): void {
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => load({ search: searchInput }), 300);
    }
    function clearSearch(): void {
        clearTimeout(searchTimer);
        searchInput = '';
        load({ search: '' });
    }

    // delete(): a deleted user resets the page (resetPage()); a refused delete (error toast) stays on the page.
    function deleteUser(user: InstanceUser, payload: ConfirmationPayload) {
        return submitConfirmation('/team/admin/users/delete', payload, {
            data: { id: user.id },
            reload: (body) => (body.toast?.type === 'error' ? router.reload({ only: ['users'] }) : load({})),
        });
    }
</script>

<TeamLayout layout={teamLayout}>
    <div class="application-settings-form">
        <SettingsSection title="Instance users" flush>
            <form onsubmit={(event) => { event.preventDefault(); clearTimeout(searchTimer); load({ search: searchInput }); }}
                class="flex flex-col gap-2 border-b border-neutral-200 p-3 sm:flex-row sm:items-center sm:justify-between dark:border-white/[0.08]">
                <div class="relative w-full max-w-sm">
                    <Reicon name="search"
                        class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                    <input bind:value={searchInput} oninput={onSearchInput} type="search" placeholder="Search users"
                        aria-label="Search users"
                        class="h-8! w-full rounded-lg! border-neutral-200! bg-white! py-0! pr-8! pl-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint">
                    <button type="button" onclick={clearSearch} class={[
                        'absolute top-1/2 right-2 flex size-5 -translate-y-1/2 items-center justify-center rounded text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.07] dark:hover:text-fg',
                        filters.search.trim() === '' && 'hidden',
                    ]} aria-label="Clear search">
                        <Reicon name="x" class="size-3" />
                    </button>
                </div>
                <div class="flex w-full gap-2 sm:w-auto">
                    <div class="w-full sm:w-40">
                        <Listbox id="teamFilter" value={filters.teamFilter} onchange={(value: ListboxValue) => load({ teamFilter: String(value) })} options={[
                            { value: 'all', label: 'All users' },
                            { value: 'current', label: 'Current team' },
                            { value: 'outside', label: 'Outside team' },
                        ]} />
                    </div>
                    <div class="w-full sm:w-40">
                        <Listbox id="sort" value={filters.sort} onchange={(value: ListboxValue) => load({ sort: String(value) })} options={[
                            { value: 'name_asc', label: 'Name A–Z' },
                            { value: 'name_desc', label: 'Name Z–A' },
                            { value: 'email_asc', label: 'Email A–Z' },
                            { value: 'email_desc', label: 'Email Z–A' },
                        ]} />
                    </div>
                </div>
            </form>

            {#if users.data.length > 0}
                <div class={['data-table transition-opacity', loading && 'opacity-50 pointer-events-none']}>
                    <div class="data-table-header admin-users-table-grid">
                        <span>Name</span>
                        <span>Email</span>
                        <span class="text-right">Actions</span>
                    </div>
                    {#each users.data as user (user.id)}
                        <div class="data-table-row admin-users-table-grid border-b border-neutral-200 last:border-b-0 dark:border-white/[0.07]">
                            <div class="flex min-w-0 items-center gap-2">
                                <div class="flex size-7 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-[11px] font-semibold text-neutral-600 dark:bg-white/[0.06] dark:text-fg-dim">
                                    {user.initial}
                                </div>
                                <span class="truncate text-[13px] font-medium text-black dark:text-fg">
                                    {user.name}
                                </span>
                            </div>
                            <div class="truncate text-[12px] text-neutral-500 dark:text-fg-dim">
                                {user.email}
                            </div>
                            <div class="flex justify-end">
                                <ModalConfirmation title="Confirm User Deletion?" onsubmit={(payload) => deleteUser(user, payload)}
                                    actions={['The selected user and their default team resources will be permanently deleted.']}
                                    confirmationText={user.name}
                                    confirmationLabel="Enter the user name to confirm deletion"
                                    shortConfirmationLabel="User name">
                                    {#snippet trigger()}
                                        <button type="button"
                                            class="icon-button shrink-0 text-red-500 hover:text-red-600 dark:text-red-400 dark:hover:text-red-300"
                                            title="Delete user" aria-label="Delete {user.name}">
                                            <Reicon name="trash" class="size-3.5" />
                                        </button>
                                    {/snippet}
                                </ModalConfirmation>
                            </div>
                        </div>
                    {/each}
                </div>

                <TablePagination class="min-h-14 border-t border-neutral-200 dark:border-white/[0.08]"
                    from={users.from} to={users.to} total={users.total} currentPage={users.currentPage} lastPage={users.lastPage}
                    {loading} onprevious={() => load({ page: users.currentPage - 1 })} onnext={() => load({ page: users.currentPage + 1 })}>
                    {#snippet pageSize()}
                        <PageSizeSelect storageKey="coolify.page-size.team-admin"
                            onapply={(size) => { if (size !== filters.perPage) load({ perPage: size }); }} />
                    {/snippet}
                </TablePagination>
            {:else}
                <Empty title="No users found" description="Try a different name or email address." iconName="teams" size="sm" />
            {/if}
        </SettingsSection>
    </div>
</TeamLayout>

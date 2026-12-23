<script lang="ts">
    // livewire/team/member/index.blade.php with livewire/team/member.blade.php (rows), livewire/team/member/access.blade.php
    // (access editor), livewire/team/invite-link.blade.php, and livewire/team/invitations.blade.php
    // (App\Http\Controllers\Web\Team\TeamMemberController).
    import { router } from '@inertiajs/svelte';
    import AccessEditor, { type AccessEditorData, type AccessRow } from '@/components/team/AccessEditor.svelte';
    import TeamLayout, { type TeamLayoutProps } from '@/components/team/TeamLayout.svelte';
    import TwoFactorBadge from '@/components/team/TwoFactorBadge.svelte';
    import { postTeam } from '@/components/team/request';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import ClientPagination from '@/components/ui/ClientPagination.svelte';
    import CopyButton from '@/components/ui/CopyButton.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import RowAction from '@/components/ui/table/RowAction.svelte';
    import RowActions from '@/components/ui/table/RowActions.svelte';
    import SortHeader from '@/components/ui/table/SortHeader.svelte';
    import { submitConfirmation } from '@/lib/confirmation';

    type Grant = { scope: string; uuid: string | null; levels: string[] };
    type Member = {
        id: number;
        name: string;
        email: string;
        role: string;
        roleRank: number;
        avatarUrl: string | null;
        initial: string;
        twoFactor: boolean | null;
        accessSummary: string | null;
        accessRows: AccessRow[] | null;
    };
    type Invitation = { id: number; email: string; via: string; role: string; roleRank: number; accessSummary: string | null; link: string };
    type Invite = {
        email: string;
        grants: Grant[];
        summary: string;
        rows: AccessRow[];
        roleOptions: { value: string; label: string }[];
        emailEnabled: boolean;
        showEmailWarning: boolean;
    };

    let {
        teamLayout,
        team,
        authId,
        actorRole,
        canManageMembers,
        canManageInvitations,
        members,
        membersWithoutTwoFactorCount,
        accessEditor,
        invite,
        invitations,
    }: {
        teamLayout: TeamLayoutProps;
        team: { id: number; name: string };
        authId: number;
        actorRole: string | null;
        canManageMembers: boolean;
        canManageInvitations: boolean;
        members: Member[];
        membersWithoutTwoFactorCount: number | null;
        accessEditor: AccessEditorData | null;
        invite: Invite | null;
        invitations: Invitation[] | null;
    } = $props();

    // The x-data of the member list: search, role filter, sort, and pages run in the browser.
    let searchInput = $state('');
    let search = $state('');
    let searchTimer: ReturnType<typeof setTimeout> | undefined;
    function onSearchInput(): void {
        page = 1;
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => (search = searchInput), 150);
    }
    function clearSearch(): void {
        clearTimeout(searchTimer);
        searchInput = '';
        search = '';
        page = 1;
    }
    $effect(() => () => clearTimeout(searchTimer));
    let roleFilter = $state<string>('all');
    let sortBy = $state('name-asc');
    let page = $state(1);
    let perPage = $state(10);

    const filteredMembers = $derived.by(() => {
        const query = search.trim().toLowerCase();
        const filtered = members.filter((member) => {
            const matchesSearch = !query || [member.name, member.email, member.role].some((value) => String(value || '').toLowerCase().includes(query));
            const matchesRole = roleFilter === 'all' || member.role === roleFilter;
            return matchesSearch && matchesRole;
        });
        const [column, direction] = sortBy.split('-');
        const order = direction === 'desc' ? -1 : 1;
        const byName = (left: Member, right: Member) => String(left.name || '').localeCompare(String(right.name || ''));
        const compare = ({
            name: byName,
            email: (left: Member, right: Member) => String(left.email || '').localeCompare(String(right.email || '')),
            role: (left: Member, right: Member) => left.roleRank - right.roleRank,
            twofa: (left: Member, right: Member) => Number(left.twoFactor) - Number(right.twoFactor),
        } as Record<string, (left: Member, right: Member) => number>)[column] || byName;
        return filtered.sort((left, right) => order * compare(left, right) || byName(left, right));
    });
    const lastPage = $derived(Math.max(1, Math.ceil(filteredMembers.length / perPage)));
    const firstVisibleRow = $derived(filteredMembers.length === 0 ? 0 : (page - 1) * perPage + 1);
    const lastVisibleRow = $derived(Math.min(page * perPage, filteredMembers.length));
    const visibleIds = $derived(new Set(filteredMembers.slice((page - 1) * perPage, (page - 1) * perPage + perPage).map((member) => member.id)));
    const memberOrder = (id: number): number => filteredMembers.findIndex((member) => member.id === id);
    function goToPage(target: number): void {
        page = Math.min(Math.max(target, 1), lastPage);
    }
    function setRoleFilter(value: unknown): void {
        roleFilter = String(value);
        page = 1;
    }
    function setSort(value: unknown): void {
        sortBy = String(value);
        page = 1;
    }

    const plural = (word: string, count: number): string => (count === 1 ? word : `${word}s`);
    const isOwner = $derived(actorRole === 'owner');
    const isAdmin = $derived(actorRole === 'admin' || actorRole === 'owner');

    // Row actions: the rows of Livewire\Team\Member reload the window after a change.
    async function changeRole(member: Member, role: 'owner' | 'admin' | 'member'): Promise<void> {
        const { ok, body } = await postTeam('/team/members/role', { teamId: team.id, memberId: member.id, role });
        if (ok && !body.toast) {
            router.reload();
        }
    }
    function removeMember(member: Member) {
        return submitConfirmation('/team/members/remove', { password: '', selectedActions: [] }, { data: { teamId: team.id, memberId: member.id } });
    }

    // The access editor (one at a time, like the single Livewire\Team\Member\Access of the page).
    type EditorState = { key: number; title: string; subtitle: string; forInvitation: boolean; rows: AccessRow[]; memberId: number | null };
    let editorState = $state<EditorState | null>(null);
    let editorOpen = $state(false);
    let editorCounter = 0;
    function openMemberAccess(member: Member): void {
        editorState = {
            key: ++editorCounter,
            title: `Access for ${member.name}`,
            subtitle: `Current access: ${member.accessSummary}`,
            forInvitation: false,
            rows: member.accessRows ?? [],
            memberId: member.id,
        };
        editorOpen = true;
    }

    // The invite form (Livewire\Team\InviteLink).
    // svelte-ignore state_referenced_locally (the initial values of mount())
    let inviteEmail = $state(invite?.email ?? '');
    let inviteRole = $state<string>('member');
    // svelte-ignore state_referenced_locally
    let inviteGrants = $state<Grant[]>(invite?.grants ?? []);
    // svelte-ignore state_referenced_locally
    let inviteSummary = $state(invite?.summary ?? '');
    // svelte-ignore state_referenced_locally
    let inviteRows = $state<AccessRow[]>(invite?.rows ?? []);
    let inviting = $state<'link' | 'email' | null>(null);

    function openInvitationAccess(): void {
        editorState = {
            key: ++editorCounter,
            title: 'Access for the invited member',
            subtitle: 'The member gets these scopes when they accept the invitation.',
            forInvitation: true,
            rows: inviteRows,
            memberId: null,
        };
        editorOpen = true;
    }

    async function saveAccess(rows: AccessRow[]): Promise<Record<string, string[]> | null> {
        if (!editorState) {
            return null;
        }
        if (editorState.forInvitation) {
            const { ok, status, body } = await postTeam<{ access: Grant[]; summary: string; rows: AccessRow[] }>('/team/members/invitation-access', { teamId: team.id, grants: rows });
            if (status === 422 && body.errors) {
                return body.errors;
            }
            if (ok) {
                inviteGrants = body.access;
                inviteSummary = body.summary;
                inviteRows = body.rows;
                return null;
            }
            return {};
        }
        const { ok, status, body } = await postTeam('/team/members/access', { teamId: team.id, memberId: editorState.memberId, grants: rows });
        if (status === 422 && body.errors) {
            return body.errors;
        }
        if (ok) {
            router.reload();
            return null;
        }
        return {};
    }

    async function sendInvite(via: 'link' | 'email'): Promise<void> {
        inviting = via;
        try {
            const { ok, body } = await postTeam('/team/members/invitations', { teamId: team.id, email: inviteEmail, role: inviteRole, access: inviteGrants, via });
            if (ok && body.toast?.type === 'success') {
                inviteEmail = inviteEmail.toLowerCase();
                router.reload({ only: ['invitations'] });
            }
        } finally {
            inviting = null;
        }
    }

    // The pending invitations (Livewire\Team\Invitations): null keeps the loaded order.
    let invitationSort = $state<string | null>(null);
    const sortedInvitations = $derived.by(() => {
        const list = [...(invitations ?? [])];
        if (invitationSort === null) {
            return list;
        }
        const [column, direction] = invitationSort.split('-');
        const order = direction === 'desc' ? -1 : 1;
        const value = (invitation: Invitation): number | string => (column === 'role' ? invitation.roleRank : String(invitation[column as 'email' | 'via'] ?? '').toLowerCase());
        const spaceship = (left: number | string, right: number | string): number => (left < right ? -1 : left > right ? 1 : 0);
        return list.sort((left, right) => order * spaceship(value(left), value(right)) || spaceship(left.email.toLowerCase(), right.email.toLowerCase()));
    });
    // x-table.sort-header with action="setSort": the header binds the current value (empty while unsorted).
    let invitationSortBy = $state('');
    function applyInvitationSort(): void {
        invitationSort = invitationSortBy;
    }

    function revokeInvitation(invitation: Invitation) {
        return submitConfirmation('/team/members/invitations/revoke', { password: '', selectedActions: [] }, { data: { teamId: team.id, invitationId: invitation.id }, only: ['invitations'] });
    }
</script>

<TeamLayout layout={teamLayout}>
    <div class="application-settings-form flex flex-col gap-6">
        <SettingsSection title="Members" flush>
            <div class="flex flex-col gap-2 border-b border-neutral-200 p-3 sm:flex-row sm:items-center sm:justify-between dark:border-white/[0.08]">
                <div class="relative w-full max-w-sm">
                    <Reicon name="search"
                        class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                    <input bind:value={searchInput} oninput={onSearchInput} type="search"
                        placeholder="Search members" aria-label="Search members"
                        class="h-8! w-full rounded-lg! border-neutral-200! bg-white! py-0! pr-8! pl-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint">
                    {#if searchInput}
                        <button onclick={clearSearch} type="button"
                            class="absolute top-1/2 right-2 flex size-5 -translate-y-1/2 items-center justify-center rounded text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.07] dark:hover:text-fg"
                            aria-label="Clear search">
                            <Reicon name="x" class="size-3" />
                        </button>
                    {/if}
                </div>
                <div class="flex w-full gap-2 sm:w-auto">
                    <div class="w-full sm:w-36">
                        <Listbox id="member-role-filter" value={roleFilter} onchange={setRoleFilter} options={[
                            { value: 'all', label: 'All roles' },
                            { value: 'owner', label: 'Owner' },
                            { value: 'admin', label: 'Admin' },
                            { value: 'member', label: 'Member' },
                        ]} />
                    </div>
                    <div class="w-full sm:w-40 min-[901px]:hidden">
                        <Listbox id="member-sort" value={sortBy} onchange={setSort} options={[
                            { value: 'name-asc', label: 'Name A–Z' },
                            { value: 'name-desc', label: 'Name Z–A' },
                            { value: 'email-asc', label: 'Email A–Z' },
                            { value: 'email-desc', label: 'Email Z–A' },
                            { value: 'role-desc', label: 'Role' },
                        ]} />
                    </div>
                </div>
            </div>

            {#if canManageMembers && membersWithoutTwoFactorCount !== null}
                <div class="border-b border-neutral-200 px-4 py-2.5 text-[12px] dark:border-white/[0.08]">
                    {#if membersWithoutTwoFactorCount > 0}
                        <span class="text-warning-700 dark:text-warning">{membersWithoutTwoFactorCount} of {members.length} {plural('member', members.length)} {membersWithoutTwoFactorCount === 1 ? 'does' : 'do'} not have two-factor authentication enabled.</span>
                    {:else}
                        <span class="text-neutral-500 dark:text-fg-dim">All members have two-factor authentication enabled.</span>
                    {/if}
                </div>
            {/if}

            <div class="data-table flex flex-col" style:display={filteredMembers.length > 0 ? null : 'none'}>
                <div class={['data-table-header team-members-table-grid', canManageMembers && 'team-members-table-grid-2fa']}>
                    <SortHeader label="Name" asc="name-asc" desc="name-desc" bind:sortBy then={() => (page = 1)} />
                    <SortHeader label="Email" asc="email-asc" desc="email-desc" bind:sortBy then={() => (page = 1)} />
                    <SortHeader label="Role" asc="role-asc" desc="role-desc" first="desc" bind:sortBy then={() => (page = 1)} />
                    {#if canManageMembers}
                        <SortHeader label="2FA" asc="twofa-asc" desc="twofa-desc" bind:sortBy then={() => (page = 1)} />
                    {/if}
                    <span class="text-right">Actions</span>
                </div>
                {#each members as member (member.id)}
                    <div style:display={visibleIds.has(member.id) ? null : 'none'} style:order={memberOrder(member.id)}
                        class={['data-table-row team-members-table-grid border-b border-neutral-200 last:border-b-0 dark:border-white/[0.07]', canManageMembers && 'team-members-table-grid-2fa']}>
                        <div>
                            <div class="flex items-center gap-2">
                                {#if member.avatarUrl}
                                    <img src={member.avatarUrl} alt={member.name} class="size-7 shrink-0 rounded-lg object-cover">
                                {:else}
                                    <div class="flex size-7 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-[11px] font-semibold text-neutral-600 dark:bg-white/[0.06] dark:text-fg-dim">
                                        {member.initial}
                                    </div>
                                {/if}
                                <span class="truncate text-[13px] font-medium text-black dark:text-fg">{member.name}</span>
                                {#if member.id === authId}
                                    <span class="rounded-full bg-coollabs/10 px-1.5 py-0.5 text-[10px] font-medium text-coollabs dark:bg-brand/15 dark:text-brand-light">
                                        You
                                    </span>
                                {/if}
                            </div>
                        </div>
                        <div class="min-w-0">
                            <div class="truncate text-[12px] text-neutral-500 dark:text-fg-dim">{member.email}</div>
                            {#if canManageMembers && member.role === 'member' && member.accessSummary !== null}
                                <div class="mt-0.5 truncate text-[11px] text-neutral-400 dark:text-fg-faint" title="Access: {member.accessSummary}">
                                    Access: {member.accessSummary}
                                </div>
                            {/if}
                        </div>
                        <div>
                            <button type="button"
                                class="table-filter-value table-filter-badge inline-flex rounded-full border border-transparent bg-neutral-100 px-2 py-0.5 text-[10px] font-medium capitalize text-neutral-600 dark:bg-white/[0.06] dark:text-fg-dim"
                                title="Filter by {member.role}"
                                onclick={() => { roleFilter = roleFilter === member.role ? 'all' : member.role; page = 1; }}>
                                {member.role}
                            </button>
                        </div>
                        {#if canManageMembers}
                            <div class="flex items-center">
                                <TwoFactorBadge enabled={!!member.twoFactor} />
                            </div>
                        {/if}
                        <div class="flex justify-end">
                            {#if canManageMembers}
                                <!-- The root user stays an owner of the root team. -->
                                {#if member.id !== authId && !(member.id === 0 && team.id === 0)}
                                    {#if member.role === 'owner' && !isOwner}
                                        <ModalConfirmation title="Remove team member?" onsubmit={() => removeMember(member)}
                                            actions={['This user loses access to all resources of this team.']}
                                            confirmWithText={false} confirmWithPassword={false} step2ButtonText="Remove member">
                                            {#snippet trigger()}
                                                <button type="button"
                                                    class="icon-button shrink-0 text-red-500 hover:text-red-600 dark:text-red-400 dark:hover:text-red-300"
                                                    title="Remove member" aria-label="Remove {member.name}">
                                                    <Reicon name="trash" class="size-3.5" />
                                                </button>
                                            {/snippet}
                                        </ModalConfirmation>
                                    {:else}
                                        <RowActions label="Member actions">
                                            {#if isOwner}
                                                {#if member.role !== 'owner'}
                                                    <RowAction onclick={() => changeRole(member, 'owner')}>Make owner</RowAction>
                                                {/if}
                                                {#if member.role !== 'admin'}
                                                    <RowAction onclick={() => changeRole(member, 'admin')}>Make admin</RowAction>
                                                {/if}
                                                {#if member.role !== 'member'}
                                                    <RowAction onclick={() => changeRole(member, 'member')}>Make member</RowAction>
                                                {/if}
                                            {:else if isAdmin}
                                                {#if member.role === 'admin'}
                                                    <RowAction onclick={() => changeRole(member, 'member')}>Make member</RowAction>
                                                {:else if member.role === 'member'}
                                                    <RowAction onclick={() => changeRole(member, 'admin')}>Make admin</RowAction>
                                                {/if}
                                            {/if}
                                            {#if member.role === 'member'}
                                                <RowAction onclick={() => openMemberAccess(member)}>
                                                    Edit access
                                                </RowAction>
                                            {/if}
                                            {#snippet danger()}
                                                <ModalConfirmation title="Remove team member?" buttonFullWidth onsubmit={() => removeMember(member)}
                                                    actions={['This user loses access to all resources of this team.']}
                                                    confirmWithText={false} confirmWithPassword={false} step2ButtonText="Remove member">
                                                    {#snippet trigger()}
                                                        <RowAction>Remove member</RowAction>
                                                    {/snippet}
                                                </ModalConfirmation>
                                            {/snippet}
                                        </RowActions>
                                    {/if}
                                {/if}
                            {/if}
                        </div>
                    </div>
                {/each}
            </div>

            <div style:display={filteredMembers.length === 0 ? null : 'none'}>
                <Empty size="sm" title="No matching members" description="Try a different name, email address, or role." />
            </div>

            <ClientPagination total={filteredMembers.length} show={filteredMembers.length > 0}
                summary="{firstVisibleRow}-{lastVisibleRow} of {filteredMembers.length}"
                bind:page totalPages={lastPage} storageKey="coolify.page-size.team-members"
                onpagesize={(size) => { perPage = size; goToPage(page); }} />
        </SettingsSection>

        {#if canManageMembers}
            <div>
                {#if editorState && accessEditor}
                    {#key editorState.key}
                        <AccessEditor editor={accessEditor} title={editorState.title} subtitle={editorState.subtitle}
                            forInvitation={editorState.forInvitation} initialRows={editorState.rows}
                            canSave={canManageMembers} bind:open={editorOpen} onsave={saveAccess} />
                    {/key}
                {/if}
            </div>
        {/if}

        {#if canManageInvitations && invite}
            <div>
                <form onsubmit={(event) => { event.preventDefault(); sendInvite('link'); }}>
                    <SettingsSection title="Invite a member" description="Create a reusable invitation link or deliver it by email.">
                        {#snippet actions()}
                            {#if invite.emailEnabled}
                                <Button onclick={() => sendInvite('email')} loading={inviting === 'email'}>
                                    <Reicon name="notifications" class="size-3.5" />
                                    Send email
                                </Button>
                            {/if}
                            <Button type="submit" class="button-highlighted" loading={inviting === 'link'}>
                                <Reicon name="plus" class="size-3.5" />
                                Generate link
                            </Button>
                        {/snippet}

                        {#if invite.showEmailWarning}
                            <Callout type="warning" title="Email delivery is not configured">
                                Configure transactional email in instance settings to send invitations directly.
                            </Callout>
                        {/if}

                        <div class="mt-4 grid gap-4 lg:grid-cols-2">
                            <Input id="email" type="email" label="Email address" placeholder="teammate@example.com" required bind:value={inviteEmail} />
                            <div class="flex items-end gap-2">
                                <div class="min-w-0 flex-1">
                                    <Listbox id="role" label="Role" bind:value={inviteRole as string} options={invite.roleOptions} />
                                </div>
                                {#if inviteRole === 'member'}
                                    <div class="shrink-0">
                                        <Button class="button-highlighted" title={inviteSummary} onclick={openInvitationAccess}>
                                            <Reicon name="keys" class="size-3.5" />
                                            Scopes
                                        </Button>
                                    </div>
                                {/if}
                            </div>
                            {#if inviteRole === 'member'}
                                <p class="text-[12px] text-neutral-500 lg:col-span-2 dark:text-fg-faint">
                                    Scopes: <span class="text-neutral-700 dark:text-fg-dim">{inviteSummary}</span>
                                </p>
                            {/if}
                        </div>
                    </SettingsSection>
                </form>
            </div>
            <div>
                {#if invitations && invitations.length > 0}
                    <SettingsSection title="Pending invitations" description="Invitation links that have not been accepted yet." flush>
                        <div class="overflow-x-auto">
                            <div class="data-table min-w-[600px] transition-opacity">
                                <div class="data-table-header grid-cols-[minmax(13rem,1fr)_7rem_10rem_4rem_4.5rem]">
                                    <SortHeader label="Email" asc="email-asc" desc="email-desc" bind:sortBy={invitationSortBy} then={applyInvitationSort} />
                                    <SortHeader label="Method" asc="via-asc" desc="via-desc" bind:sortBy={invitationSortBy} then={applyInvitationSort} />
                                    <SortHeader label="Role" asc="role-asc" desc="role-desc" first="desc" bind:sortBy={invitationSortBy} then={applyInvitationSort} />
                                    <span>Link</span>
                                    <span class="text-right">Actions</span>
                                </div>
                                {#each sortedInvitations as invitation (invitation.id)}
                                    <div class="data-table-row grid-cols-[minmax(13rem,1fr)_7rem_10rem_4rem_4.5rem] border-b border-neutral-200 last:border-b-0 dark:border-white/[0.07]">
                                        <div class="truncate text-[12px] font-medium text-black dark:text-fg">
                                            {invitation.email}
                                        </div>
                                        <div class="text-[12px] capitalize text-neutral-500 dark:text-fg-dim">
                                            {invitation.via}
                                        </div>
                                        <div class="min-w-0 text-[12px] text-neutral-500 dark:text-fg-dim">
                                            <div class="capitalize">{invitation.role}</div>
                                            {#if invitation.role === 'member' && invitation.accessSummary !== null}
                                                <div class="truncate text-[11px] text-neutral-400 dark:text-fg-faint" title={invitation.accessSummary}>
                                                    {invitation.accessSummary}
                                                </div>
                                            {/if}
                                        </div>
                                        <div class="flex items-center">
                                            <CopyButton value={invitation.link} label="Copy invitation link" />
                                        </div>
                                        <div class="flex justify-end">
                                            <ModalConfirmation title="Revoke invitation?" onsubmit={() => revokeInvitation(invitation)}
                                                actions={[`The invitation link for ${invitation.email} stops working.`]}
                                                confirmWithText={false} confirmWithPassword={false} step2ButtonText="Revoke invitation">
                                                {#snippet trigger()}
                                                    <button type="button"
                                                        class="icon-button shrink-0 text-red-500 hover:text-red-600 dark:text-red-400 dark:hover:text-red-300"
                                                        title="Revoke invitation" aria-label="Revoke invitation for {invitation.email}">
                                                        <Reicon name="trash" class="size-3.5" />
                                                    </button>
                                                {/snippet}
                                            </ModalConfirmation>
                                        </div>
                                    </div>
                                {/each}
                            </div>
                        </div>
                    </SettingsSection>
                {/if}
            </div>
        {/if}
    </div>
</TeamLayout>

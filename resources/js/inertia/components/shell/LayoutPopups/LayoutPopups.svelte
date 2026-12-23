<script lang="ts" module>
    import type { ReleaseAnnouncementData } from '../WhatsNew/ReleaseAnnouncement.svelte';

    /** The `popups` prop: HandleInertiaRequests::popups() (App\Actions\Team\LoadLayoutPopups). Null when the shell shows none. */
    export type LayoutPopupsProp = {
        isDevelopment: boolean;
        realtimeWarning: boolean;
        sponsorship: boolean;
        subscriptionPastDue: boolean;
        serverOverflow: boolean;
        notificationReminder: boolean;
        subscriptionCancelled: boolean;
        subscriptionActivated: boolean;
        subscriptionUrl: string;
        notificationsUrl: string;
        contactUrl: string;
        announcement: ReleaseAnnouncementData | null;
        currentVersion: string;
    };
</script>

<script lang="ts">
    // livewire:layout-popups (resources/views/livewire/layout-popups.blade.php). Livewire renders it again on
    // every page visit, so the popups start over on each visit to another page or team here too.
    import { page } from '@inertiajs/svelte';
    import ReleaseAnnouncement from '../WhatsNew/ReleaseAnnouncement.svelte';
    import Popups from './Popups.svelte';

    const popups = $derived((page.props as { popups?: LayoutPopupsProp | null }).popups ?? null);
    const teamId = $derived((page.props as { auth?: { team?: { id: number } | null } }).auth?.team?.id ?? null);
    const pathname = $derived(new URL(page.url, window.location.origin).pathname);
</script>

{#if popups?.announcement}
    <ReleaseAnnouncement announcement={popups.announcement} currentVersion={popups.currentVersion} />
{/if}
{#if popups}
    {#key `${pathname}|${teamId}`}
        <Popups {popups} {teamId} />
    {/key}
{/if}

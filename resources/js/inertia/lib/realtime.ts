import { router, page } from '@inertiajs/svelte';
import { onDestroy } from 'svelte';
import { getEcho } from '@/lib/echo';

/**
 * Reloads the given props when the server broadcasts `event` on the private channel of the current team
 * (App\Traits\BroadcastsToTeam). Some events encrypt their payload, so pages reload props and do not
 * read the payload. Call it during component initialisation.
 */
export function onTeamEvent(event: string, only: string[]): void {
    const teamId = (page.props.auth as { team?: { id: number } | null } | undefined)?.team?.id;
    const echo = getEcho();
    if (teamId === undefined || !echo) {
        return;
    }

    const channel = echo.private(`team.${teamId}`);
    const listener = () => router.reload({ only });
    channel.listen(`.${event}`, listener);
    onDestroy(() => channel.stopListening(`.${event}`, listener));
}

import { router, page } from '@inertiajs/svelte';
import { onDestroy } from 'svelte';
import { getEcho } from '@/lib/echo';

/** The id of the current team, or undefined on a signed-out page. */
export const currentTeamId = (): number | undefined => (page.props.auth as { team?: { id: number } | null } | undefined)?.team?.id;

/**
 * Reloads the given props when the server broadcasts `event` on the private channel of the current team
 * (App\Traits\BroadcastsToTeam). Some events encrypt their payload, so pages reload props and do not
 * read the payload. `also` runs with each reload, for state that is no prop. Call it during component initialisation.
 */
export function onTeamEvent(event: string, only: string[], also?: () => void): void {
    const teamId = currentTeamId();
    const echo = getEcho();
    if (teamId === undefined || !echo) {
        return;
    }

    const channel = echo.private(`team.${teamId}`);
    const listener = () => {
        router.reload({ only });
        also?.();
    };
    channel.listen(event, listener);
    onDestroy(() => channel.stopListening(event, listener));
}

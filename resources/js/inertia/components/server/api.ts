import { getEcho } from '@/lib/echo';

/**
 * Livewire's @teleport('#id'): moves the node into the element with this id (a slot of layouts/AppLayout.svelte).
 * The slot can render in the same update as the page, so a missing slot is looked up again on the next frame.
 */
export function teleport(node: HTMLElement, id: string): { destroy(): void } {
    let frame = 0;
    const place = (retry: boolean) => {
        const target = document.getElementById(id);
        if (target) {
            node.style.display = '';
            target.appendChild(node);
        } else if (retry) {
            frame = requestAnimationFrame(() => place(false));
        }
    };
    node.style.display = 'none';
    place(true);

    return {
        destroy() {
            cancelAnimationFrame(frame);
            node.remove();
        },
    };
}

/**
 * Calls `callback` with the payload when the server broadcasts `event` on the private channel of the current team
 * (lib/realtime.ts onTeamEvent reloads props instead). `event` is the class name without the namespace: no event
 * sets broadcastAs(), so Laravel broadcasts `App\Events\<event>`, and Echo adds its App.Events namespace to a name
 * without a leading dot. Returns the cleanup; use it in an $effect.
 */
export function listenTeamEvent(teamId: number | undefined, event: string, callback: (payload: Record<string, unknown>) => void): () => void {
    const echo = getEcho();
    if (teamId === undefined || !echo) {
        return () => {};
    }
    const channel = echo.private(`team.${teamId}`);
    const listener = (payload: unknown) => callback((payload ?? {}) as Record<string, unknown>);
    channel.listen(event, listener);
    return () => channel.stopListening(event, listener);
}

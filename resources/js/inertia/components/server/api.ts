import { toast } from '@/lib/toast';
import { getEcho } from '@/lib/echo';

/** The answer of a server JSON endpoint: the body, or null after an error (the error toast is shown). */
export async function requestJson<T>(url: string, { method = 'GET', data }: { method?: 'GET' | 'POST'; data?: Record<string, unknown> } = {}): Promise<T | null> {
    try {
        const response = await fetch(url, {
            method,
            credentials: 'same-origin',
            headers: {
                Accept: 'application/json',
                ...(method === 'GET' ? {} : { 'Content-Type': 'application/json' }),
                'X-Requested-With': 'XMLHttpRequest',
                'X-CSRF-TOKEN': document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '',
            },
            body: method === 'GET' ? undefined : JSON.stringify(data ?? {}),
        });
        const body = (await response.json().catch(() => ({}))) as T & { message?: string; errors?: Record<string, string[]> };
        if (!response.ok) {
            const firstError = body.errors ? Object.values(body.errors)[0]?.[0] : undefined;
            toast('error', 'Error', firstError ?? body.message ?? 'Something went wrong.');
            return null;
        }
        return body;
    } catch {
        return null;
    }
}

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

/** A toast of a server JSON answer: [type, title or null, description]. A null title is the Livewire default
 *  ("Success", "Error", "Info", "Warning"), like a one-argument dispatch('success', $message). */
export type ServerToast = ['success' | 'error' | 'info' | 'warning', string | null, string];

const defaultTitles = { success: 'Success', error: 'Error', info: 'Info', warning: 'Warning' } as const;

export function showToasts(toasts: ServerToast[] | undefined): void {
    for (const [type, title, description] of toasts ?? []) {
        toast(type, title ?? defaultTitles[type], description);
    }
}

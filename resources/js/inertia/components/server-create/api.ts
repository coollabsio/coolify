import { router } from '@inertiajs/svelte';
import { showToasts, type ServerToast } from '@/components/server/api';
import { toast } from '@/lib/toast';

/** The answer of a ServerCreateController JSON endpoint. */
export type CreateAnswer<T = Record<string, unknown>> = T & {
    /** Livewire redirectRoute(): the page to open. */
    redirect?: string;
    /** Livewire validate() / addError(): the first error of each field (status 422). */
    errors?: Record<string, string>;
    /** Livewire `success` / `error` events. */
    toasts?: ServerToast[];
};

/**
 * Sends a request to a ServerCreateController endpoint, shows its toasts, and opens its redirect.
 * Returns the answer, or null when the request failed (an error toast is shown).
 */
export async function requestCreate<T = Record<string, unknown>>(url: string, { method = 'POST', data }: { method?: 'GET' | 'POST'; data?: Record<string, unknown> } = {}): Promise<CreateAnswer<T> | null> {
    let response: Response;
    try {
        response = await fetch(url, {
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
    } catch {
        toast('error', 'Error', 'Something went wrong.');
        return null;
    }
    const body = (await response.json().catch(() => ({}))) as CreateAnswer<T> & { message?: string };
    if (!response.ok && response.status !== 422) {
        toast('error', 'Error', body.message || 'Something went wrong.');
        return null;
    }
    showToasts(body.toasts);
    if (body.redirect) {
        router.visit(body.redirect);
    }
    return body;
}

/** A GET URL with the team that the page was opened for (AuthorizesCloudProviderAccess). */
export function withTeam(url: string, teamId: number | null): string {
    return `${url}${url.includes('?') ? '&' : '?'}teamId=${teamId ?? ''}`;
}

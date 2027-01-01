import { router } from '@inertiajs/svelte';
import { sendJson, showAnswer } from '@/lib/http';
import { showAnswerToasts, type ServerToast } from '@/lib/toast';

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
    const answer = await sendJson<CreateAnswer<T>>(url, { method, data: method === 'GET' ? undefined : (data ?? {}) });
    if (!answer.ok && answer.status !== 422) {
        showAnswer(answer);
        return null;
    }
    const body = answer.body ?? ({} as CreateAnswer<T>);
    showAnswerToasts(body);
    if (body.redirect) {
        router.visit(body.redirect);
    }
    return body;
}

/** A GET URL with the team that the page was opened for (AuthorizesCloudProviderAccess). */
export function withTeam(url: string, teamId: number | null): string {
    return `${url}${url.includes('?') ? '&' : '?'}teamId=${teamId ?? ''}`;
}

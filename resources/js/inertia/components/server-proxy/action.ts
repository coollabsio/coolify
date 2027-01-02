import { requestJson } from '@/lib/http';
import { showToasts, toastType, type ServerToast } from '@/lib/toast';

/** The JSON answer of a proxy, log drain, or Cloudflare Tunnel action (Concerns\AnswersWithToasts). */
export type ActionAnswer<T = object> = T & {
    toasts: ServerToast[];
    /** Validation errors by field: the first message of each. */
    errors?: Record<string, string>;
};

/** Posts to an action endpoint and shows its toasts (the Livewire `success` / `error` events). Null after a failed request. */
export async function postAction<T = object>(url: string, data: Record<string, unknown> = {}): Promise<ActionAnswer<T> | null> {
    const body = await requestJson<ActionAnswer<T>>(url, { method: 'POST', data });
    if (body) {
        showToasts(body.toasts);
    }
    return body;
}

/** True when the answer has no error toast (the Livewire method did not reach handleError()). */
export function succeeded(answer: ActionAnswer | null): boolean {
    return answer !== null && !answer.toasts.some((item) => toastType(item) === 'error');
}

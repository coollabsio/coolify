import { showAnswerToasts, toast, type ServerToast } from '@/lib/toast';

type JsonMethod = 'GET' | 'POST' | 'PATCH' | 'PUT' | 'DELETE';

/** `status` is 0 when no answer came (a network error). `body` is null when the answer has no JSON. */
export type JsonAnswer<T = unknown> = { ok: boolean; status: number; body: T | null };

/**
 * Sends a request with the headers of the web endpoints and reads the JSON answer. It never throws and shows no
 * toast: the caller shows a failure with showAnswer(), or stays silent for a background refresh.
 */
export async function sendJson<T = Record<string, unknown>>(
    url: string,
    { method = 'GET', data, ...options }: { method?: JsonMethod; data?: Record<string, unknown> | FormData } & Pick<RequestInit, 'keepalive' | 'signal' | 'cache'> = {},
): Promise<JsonAnswer<T>> {
    const headers: Record<string, string> = { Accept: 'application/json', 'X-Requested-With': 'XMLHttpRequest' };
    if (method !== 'GET') {
        headers['X-CSRF-TOKEN'] = document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '';
    }
    let body: BodyInit | undefined;
    if (data instanceof FormData) {
        body = data;
    } else if (data) {
        headers['Content-Type'] = 'application/json';
        body = JSON.stringify(data);
    }
    try {
        const response = await fetch(url, { ...options, method, credentials: 'same-origin', headers, body });

        return { ok: response.ok, status: response.status, body: (await response.json().catch(() => null)) as T | null };
    } catch {
        return { ok: false, status: 0, body: null };
    }
}

/** The text of a failed request: the message of the server, like handleError() of a Livewire action. */
export function errorMessage({ status, body }: JsonAnswer): string {
    if (status === 401 || status === 419) {
        return 'This page has expired. Reload the page and try again.';
    }
    const { message, errors } = (body ?? {}) as { message?: string; errors?: Record<string, string[] | string> };

    return message || Object.values(firstErrors(errors))[0] || 'Something went wrong.';
}

/** Shows the toasts of an answer. A failed request without a toast shows an error toast. */
export function showAnswer(answer: JsonAnswer): void {
    const body = answer.body as { toast?: ServerToast; toasts?: ServerToast[] } | null;
    if (body?.toast || body?.toasts?.length) {
        showAnswerToasts(body);
    } else if (!answer.ok) {
        toast('error', 'Error', errorMessage(answer));
    }
}

/** The first message of each field of a 422 answer, for the `error` prop of the inputs. */
export function firstErrors(errors: Record<string, string[] | string> | undefined): Record<string, string> {
    return Object.fromEntries(Object.entries(errors ?? {}).map(([field, messages]) => [field, Array.isArray(messages) ? (messages[0] ?? '') : messages]));
}

/** The body of the answer, or null after an error (the error toast is shown, except with `quiet`: a background refresh). */
export async function requestJson<T>(
    url: string,
    { method = 'GET', data, quiet = false }: { method?: 'GET' | 'POST'; data?: Record<string, unknown>; quiet?: boolean } = {},
): Promise<T | null> {
    const answer = await sendJson<T>(url, { method, data: method === 'GET' ? undefined : (data ?? {}) });
    if (!answer.ok) {
        if (!quiet) {
            showAnswer(answer);
        }
        return null;
    }

    return answer.body ?? ({} as T);
}

export type SubmitResult<T = Record<string, unknown>> = {
    ok: boolean;
    /** The 422 validation errors, by field (the first message of each). */
    errors: Record<string, string>;
    body: T | null;
};

/**
 * Sends a form or an action and shows the toasts of the answer. A 422 answer returns the errors by field and shows no
 * toast (the form shows them under the fields), any other error shows an error toast, except with `quiet`.
 */
export async function submitJson<T = Record<string, unknown>>(
    url: string,
    data: Record<string, unknown> = {},
    { method = 'POST', quiet = false }: { method?: Exclude<JsonMethod, 'GET'>; quiet?: boolean } = {},
): Promise<SubmitResult<T>> {
    const answer = await sendJson<T & { errors?: Record<string, string[]> }>(url, { method, data });
    const { ok, status, body } = answer;
    if (status === 422 && body?.errors) {
        return { ok, errors: firstErrors(body.errors), body };
    }
    if (ok || !quiet) {
        showAnswer(answer);
    }

    return { ok, errors: {}, body };
}

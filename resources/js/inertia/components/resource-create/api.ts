// The JSON endpoints of Web\Project\ResourceCreateController: {redirect}, a 422 {toast} (the error toast of the
// Livewire form), or a 422 {errors} (the field errors of the Livewire form).
import { sendJson, showAnswer } from '@/lib/http';
import { showAnswerToasts, type FlashToast } from '@/lib/toast';

export type FieldErrors = Record<string, string[]>;

export type Answer<T> = T & {
    redirect?: string;
    toast?: FlashToast;
    errors?: FieldErrors;
    values?: Record<string, string>;
    ok: boolean;
};

export async function post<T = Record<string, unknown>>(url: string, data: Record<string, unknown>): Promise<Answer<T>> {
    const answer = await sendJson<Answer<T>>(url, { method: 'POST', data });
    if (answer.body?.errors) {
        showAnswerToasts(answer.body);
    } else {
        showAnswer(answer);
    }

    return { ...answer.body, ok: answer.ok } as Answer<T>;
}

/** Opens the page of the new resource. */
export { openPage } from '@/lib/shell.svelte';

/** The destination of the page URL (?destination=), which every form submits like the Livewire forms read it. */
export function pageDestination(): string {
    return new URLSearchParams(window.location.search).get('destination') ?? '';
}

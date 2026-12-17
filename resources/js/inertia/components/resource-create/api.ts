import { keepSvelteUi } from '@/lib/shell.svelte';
// The JSON endpoints of Web\Project\ResourceCreateController: {redirect}, a 422 {toast} (the error toast of the
// Livewire form), or a 422 {errors} (the field errors of the Livewire form).
import { toast, type FlashToast } from '@/lib/toast';

export type FieldErrors = Record<string, string[]>;

export type Answer<T> = T & {
    redirect?: string;
    toast?: FlashToast;
    errors?: FieldErrors;
    values?: Record<string, string>;
    ok: boolean;
};

export async function post<T = Record<string, unknown>>(url: string, data: Record<string, unknown>): Promise<Answer<T>> {
    let response: Response;
    try {
        response = await fetch(url, {
            method: 'POST',
            credentials: 'same-origin',
            headers: {
                Accept: 'application/json',
                'Content-Type': 'application/json',
                'X-Requested-With': 'XMLHttpRequest',
                'X-CSRF-TOKEN': document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '',
            },
            body: JSON.stringify(data),
        });
    } catch {
        toast('error', 'Error', 'Something went wrong.');
        return { ok: false } as Answer<T>;
    }
    const body = (await response.json().catch(() => ({}))) as Answer<T> & { message?: string };
    body.ok = response.ok;
    if (body.toast) {
        showToast(body.toast);
    } else if (!response.ok && !body.errors) {
        toast('error', 'Error', body.message || 'Something went wrong.');
    }
    return body;
}

export function showToast(answer: FlashToast | undefined): void {
    if (answer?.title) {
        toast(answer.type ?? 'error', answer.title, answer.description ?? '');
    }
}

/** Opens the page of the new resource (a Livewire page loads in full, as AppLink does). */
export function openPage(url: string): void {
    if (window.__coolifyInertiaVisit) {
        window.__coolifyInertiaVisit(url);
    } else {
        window.location.href = keepSvelteUi(url);
    }
}

/** The first message of each field, for the `error` prop of the inputs. */
export function firstErrors(errors: FieldErrors | undefined): Record<string, string> {
    return Object.fromEntries(Object.entries(errors ?? {}).map(([field, messages]) => [field, messages[0] ?? '']));
}

/** The destination of the page URL (?destination=), which every form submits like the Livewire forms read it. */
export function pageDestination(): string {
    return new URLSearchParams(window.location.search).get('destination') ?? '';
}

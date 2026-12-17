import { toast, type ToastType } from '@/lib/toast';

/**
 * POSTs JSON to an environment variable endpoint (types.ts) and shows the `toasts` of the answer
 * ({toasts: [{type, title, description}]}, App\Http\Controllers\Web\Resource\SectionResponse). A 422 answer returns
 * the first message of each field in `errors` and shows no toast. `quiet` hides the error toast of a failed request.
 */
export async function postJson<T = Record<string, unknown>>(
    url: string,
    data: Record<string, unknown> = {},
    { quiet = false }: { quiet?: boolean } = {},
): Promise<{ ok: boolean; errors: Record<string, string>; data: T | null }> {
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
        if (!quiet) {
            toast('error', 'Error', 'Something went wrong.');
        }
        return { ok: false, errors: {}, data: null };
    }

    const body = (await response.json().catch(() => null)) as
        | (T & { toasts?: { type: ToastType; title: string; description?: string }[]; message?: string; errors?: Record<string, string[]> })
        | null;
    if (response.status === 422 && body?.errors) {
        const errors = Object.fromEntries(Object.entries(body.errors).map(([field, messages]) => [field, messages[0] ?? '']));
        return { ok: false, errors, data: body };
    }
    if (!response.ok) {
        if (!quiet) {
            toast('error', 'Error', body?.message || 'Something went wrong.');
        }
        return { ok: false, errors: {}, data: body };
    }
    for (const item of body?.toasts ?? []) {
        toast(item.type, item.title, item.description ?? '');
    }

    return { ok: true, errors: {}, data: body };
}

/** Escapes text for the HTML `helper` of ui/Helper.svelte (Blade e()). */
export function escapeHtml(text: string): string {
    return text.replace(/[&<>"']/g, (char) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[char] ?? char);
}

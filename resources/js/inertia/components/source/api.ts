import { toast, type ToastType } from '@/lib/toast';

/** The JSON answer of the source page actions (Web\Source\GithubAppController, Web\Source\GitOAuthSourceController). */
export type SourceAnswer = {
    toast?: { type: ToastType; title: string; description?: string };
    /** Validation messages by field (GitHub save). */
    errors?: Record<string, string>;
    redirect?: string;
    [key: string]: unknown;
};

/**
 * Sends a source action and shows its toast, like the Livewire `success` / `error` / `info` events.
 * Returns the answer and whether the request succeeded (2xx), or null after a network error.
 */
export async function sendSourceAction(url: string, data: Record<string, unknown> = {}, method: 'POST' | 'DELETE' = 'POST'): Promise<{ ok: boolean; body: SourceAnswer } | null> {
    try {
        const response = await fetch(url, {
            method,
            credentials: 'same-origin',
            headers: {
                Accept: 'application/json',
                'Content-Type': 'application/json',
                'X-Requested-With': 'XMLHttpRequest',
                'X-CSRF-TOKEN': document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '',
            },
            body: JSON.stringify(data),
        });
        const body = (await response.json().catch(() => ({}))) as SourceAnswer & { message?: string };
        if (body.toast) {
            toast(body.toast.type, body.toast.title, body.toast.description);
        } else if (!response.ok && !body.errors) {
            toast('error', 'Error', body.message ?? 'Something went wrong.');
        }
        return { ok: response.ok, body };
    } catch {
        toast('error', 'Error', 'Something went wrong.');
        return null;
    }
}

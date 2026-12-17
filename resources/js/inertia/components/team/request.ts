import { toast, type ToastType } from '@/lib/toast';

export type TeamResponse<T = Record<string, never>> = T & {
    toast?: { type: ToastType; title: string; description?: string };
    redirect?: string;
    message?: string;
    errors?: Record<string, string[]>;
};

/**
 * Sends a JSON POST to an endpoint of the team pages (App\Http\Controllers\Web\Team\*) with the CSRF header, shows
 * the `toast` of the answer, and returns the status and the body. A failed request without a toast shows the first
 * error as an error toast, except 422 field errors, which the caller shows.
 */
export async function postTeam<T = Record<string, never>>(url: string, data: Record<string, unknown>): Promise<{ ok: boolean; status: number; body: TeamResponse<T> }> {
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
        toast('error', 'Something went wrong.');
        return { ok: false, status: 0, body: {} as TeamResponse<T> };
    }
    const body = (await response.json().catch(() => ({}))) as TeamResponse<T>;
    if (body.toast) {
        toast(body.toast.type, body.toast.title, body.toast.description);
    } else if (!response.ok && response.status !== 422) {
        const firstError = body.errors ? Object.values(body.errors)[0]?.[0] : undefined;
        toast('error', firstError ?? body.message ?? 'Something went wrong.');
    }

    return { ok: response.ok, status: response.status, body };
}

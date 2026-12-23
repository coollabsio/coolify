import { router } from '@inertiajs/svelte';
import type { ConfirmationPayload } from '@/lib/confirmation';
import { toast, type ToastType } from '@/lib/toast';

/** The JSON answer of a Keys & Tokens action endpoint (Web\Security\*Controller). */
export type SecurityActionBody = {
    toast?: { type: ToastType; title: string; description?: string };
    redirect?: string;
    [key: string]: unknown;
};

/**
 * Posts a Keys & Tokens action as JSON (with the confirmation payload of ModalConfirmation, when given), shows its
 * toast, and visits its `redirect`. Returns the body, or throws after an error toast (ModalConfirmation then opens
 * again on the same step).
 */
export async function postAction(url: string, data: Record<string, unknown> = {}, payload?: ConfirmationPayload): Promise<SecurityActionBody> {
    const response = await fetch(url, {
        method: 'POST',
        credentials: 'same-origin',
        headers: {
            Accept: 'application/json',
            'Content-Type': 'application/json',
            'X-Requested-With': 'XMLHttpRequest',
            'X-CSRF-TOKEN': document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '',
        },
        body: JSON.stringify(payload ? { ...data, password: payload.password, selectedActions: payload.selectedActions } : data),
    });
    const body = (await response.json().catch(() => ({}))) as SecurityActionBody & { message?: string; errors?: Record<string, string[]> };
    if (!response.ok) {
        const firstError = body.errors ? Object.values(body.errors)[0]?.[0] : undefined;
        toast('error', 'Error', firstError ?? body.message ?? 'Something went wrong.');
        throw new Error(`Request failed with status ${response.status}.`);
    }
    if (body.toast) {
        toast(body.toast.type, body.toast.title, body.toast.description);
    }
    if (body.redirect) {
        router.visit(body.redirect);
    }

    return body;
}

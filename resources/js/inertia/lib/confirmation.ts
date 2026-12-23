import { router } from '@inertiajs/svelte';
import { toast, type ToastType } from '@/lib/toast';

/**
 * What components/ui/ModalConfirmation.svelte passes to its `onsubmit`, like the arguments that
 * modal-confirmation.blade.php adds to the Livewire call (resources/js/modal-confirmation.js):
 * `password` is always set ('' when the password step is skipped), `selectedActions` holds the ids of
 * the checked checkboxes.
 */
export type ConfirmationPayload = {
    password: string;
    selectedActions: string[];
};

/**
 * The result of `onsubmit`, like the return value of the Livewire method:
 * `true` = done (the dialog closes and resets), a string = the password error (the dialog opens the
 * password step again and shows it under the field). Anything else closes and resets the dialog.
 * A thrown error opens the dialog again on the same step.
 */
export type ConfirmationResult = true | string | void | undefined | null | false;

type SuccessBody = {
    /** Visit this URL after the action (for example the index page after a delete). */
    redirect?: string;
    /** Shown as a toast, like Inertia::flash('toast', ...) on a page render. */
    toast?: { type: ToastType; title: string; description?: string };
};

/**
 * Sends the confirmation of a destructive action to a controller endpoint as JSON and maps the answer
 * to a ConfirmationResult. The endpoint contract is in the doc comment of ModalConfirmation.svelte:
 * - 2xx: done. JSON body `{redirect?, toast?}` (or 204). Without `redirect`, the page reloads the props
 *   named in `only` (all props when `only` is empty), or calls `reload` with the body instead.
 * - 422 `{errors: {password: ["..."]}}`: the message is shown under the password field.
 * - 422 with other errors, or any other status: an error toast, and the dialog opens again.
 */
export async function submitConfirmation(
    url: string,
    payload: ConfirmationPayload,
    { method = 'POST', only = [], data = {}, reload }: {
        method?: 'POST' | 'DELETE' | 'PATCH' | 'PUT';
        only?: string[];
        data?: Record<string, unknown>;
        reload?: (body: SuccessBody) => void;
    } = {},
): Promise<ConfirmationResult> {
    const response = await fetch(url, {
        method,
        credentials: 'same-origin',
        headers: {
            Accept: 'application/json',
            'Content-Type': 'application/json',
            'X-Requested-With': 'XMLHttpRequest',
            'X-CSRF-TOKEN': document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '',
        },
        body: JSON.stringify({ ...data, password: payload.password, selectedActions: payload.selectedActions }),
    });

    const body = (await response.json().catch(() => ({}))) as SuccessBody & { message?: string; errors?: Record<string, string[]> };

    if (response.status === 422 && body.errors?.password?.[0]) {
        return body.errors.password[0];
    }
    if (!response.ok) {
        const firstError = body.errors ? Object.values(body.errors)[0]?.[0] : undefined;
        toast('error', firstError ?? body.message ?? 'Something went wrong.');
        throw new Error(`Confirmation request failed with status ${response.status}.`);
    }

    if (body.toast) {
        toast(body.toast.type, body.toast.title, body.toast.description);
    }
    if (body.redirect) {
        router.visit(body.redirect);
    } else if (reload) {
        reload(body);
    } else {
        router.reload(only.length ? { only } : {});
    }

    return true;
}

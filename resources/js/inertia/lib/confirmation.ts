import { router } from '@inertiajs/svelte';
import { sendJson, showAnswer } from '@/lib/http';
import { showAnswerToasts, type FlashToast } from '@/lib/toast';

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
    toast?: FlashToast;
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
        reload?: (body: SuccessBody & Record<string, unknown>) => void;
    } = {},
): Promise<ConfirmationResult> {
    const answer = await sendJson<SuccessBody & Record<string, unknown> & { errors?: Record<string, string[]> }>(url, {
        method,
        data: { ...data, password: payload.password, selectedActions: payload.selectedActions },
    });
    if (answer.status === 422 && answer.body?.errors?.password?.[0]) {
        return answer.body.errors.password[0];
    }
    if (!answer.ok) {
        showAnswer(answer);
        throw new Error(`Confirmation request failed with status ${answer.status}.`);
    }

    const body = answer.body ?? {};
    showAnswerToasts(body);
    if (body.redirect) {
        router.visit(body.redirect);
    } else if (reload) {
        reload(body);
    } else {
        router.reload(only.length ? { only } : {});
    }

    return true;
}

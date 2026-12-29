/**
 * Svelte pages use the same toasts as Livewire pages: window.toast (lib/toaster.svelte.ts, a port of components/toast.blade.php).
 * The server sends one with Inertia::flash('toast', ['type' => 'success', 'title' => '...', 'description' => '...']).
 */
export type ToastType = 'success' | 'error' | 'warning' | 'info' | 'default';

export type FlashToast = {
    type?: ToastType;
    title: string;
    description?: string;
};

/** components/toast.blade.php calls the error type "danger", as the Livewire.on('error') listener in layouts/base.blade.php sends it. */
export type TemplateToastType = 'success' | 'danger' | 'warning' | 'info' | 'default';

const templateTypes: Record<ToastType, TemplateToastType> = {
    success: 'success',
    error: 'danger',
    warning: 'warning',
    info: 'info',
    default: 'default',
};

const successListeners = new Set<() => void>();

/**
 * Livewire dispatch('success') is also a window event, on which the password fields (forms/input, forms/textarea,
 * forms/env-var-input) mask a revealed value again. Returns the function that removes the listener.
 */
export function onSuccessToast(listener: () => void): () => void {
    successListeners.add(listener);

    return () => successListeners.delete(listener);
}

export function toast(type: ToastType, title: string, description = ''): void {
    window.toast?.(title, { type: templateTypes[type], description });
    if (type === 'success') {
        successListeners.forEach((listener) => listener());
    }
}

/**
 * A toast that the server sends: an object, or [type, title, description]. Without a title, the toast has the default
 * title of its type, like a Livewire dispatch('success', $message).
 */
export type ServerToast = FlashToast | ['success' | 'error' | 'info' | 'warning', string | null, string];

const defaultTitles: Record<ToastType, string> = { success: 'Success', error: 'Error', info: 'Info', warning: 'Warning', default: '' };

export const toastType = (item: ServerToast): ToastType => (Array.isArray(item) ? item[0] : item.type) ?? 'success';

export function showToast(item: ServerToast | null | undefined): void {
    if (!item) {
        return;
    }
    const type = toastType(item);
    const [title, description] = Array.isArray(item) ? item.slice(1) : [item.title, item.description];
    if (title || description) {
        toast(type, title || defaultTitles[type], description ?? '');
    }
}

export function showToasts(items: ServerToast[] | null | undefined): void {
    items?.forEach(showToast);
}

/** Shows the `toast` and the `toasts` of a JSON answer or of Inertia::flash(). */
export function showAnswerToasts(answer: object | null | undefined): void {
    const { toast: item, toasts } = (answer ?? {}) as { toast?: ServerToast; toasts?: ServerToast[] };
    showToast(item);
    showToasts(toasts);
}

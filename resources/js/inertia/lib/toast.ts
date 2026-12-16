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

export function toast(type: ToastType, title: string, description = ''): void {
    window.toast?.(title, { type: templateTypes[type], description });
}

export function showFlashToast(flash: Record<string, unknown> | undefined): void {
    const flashToast = flash?.toast as FlashToast | undefined;
    if (flashToast?.title) {
        toast(flashToast.type ?? 'success', flashToast.title, flashToast.description ?? '');
    }
    // Several toasts of one action, in order (Inertia::flash('toasts', [...])).
    for (const item of (flash?.toasts as FlashToast[] | undefined) ?? []) {
        if (item?.title) {
            toast(item.type ?? 'success', item.title, item.description ?? '');
        }
    }
}

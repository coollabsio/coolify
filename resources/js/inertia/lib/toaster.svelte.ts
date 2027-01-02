import { tick } from 'svelte';
import { sanitizeHTML } from '@/lib/sanitize';
import { copyText } from '../../clipboard.js';
import type { TemplateToastType } from '@/lib/toast';

/**
 * The toast list of components/toast.blade.php (the x-data of its <ul>) for Svelte pages, which load no Alpine.
 * Importing this module defines window.toast with the signature of the Blade component; components/ui/Toaster.svelte
 * renders the list.
 */
export type ToastPosition = 'top-right' | 'top-left' | 'top-center' | 'bottom-right' | 'bottom-left' | 'bottom-center';

export type ToastOptions = {
    type?: TemplateToastType;
    description?: string;
    position?: ToastPosition;
    html?: string;
    persistent?: boolean;
};

export type ToastItem = {
    id: string;
    visible: boolean;
    message: string;
    description: string;
    type: TemplateToastType;
    html: string;
    timeout: ReturnType<typeof setTimeout> | undefined;
    persistent: boolean;
    copied: boolean;
    copiedTimeout: ReturnType<typeof setTimeout> | undefined;
};

export const toaster = $state<{ toasts: ToastItem[]; position: ToastPosition }>({ toasts: [], position: 'bottom-right' });

/** DOMPurify with the allowed HTML of the Blade toast. */
export { sanitizeHTML as sanitize } from '@/lib/sanitize';

function find(id: string): ToastItem | undefined {
    return toaster.toasts.find((item) => item.id === id);
}

function addToast(message: string, options: ToastOptions = {}): void {
    toaster.position = options.position || 'bottom-right';

    const toast: ToastItem = {
        id: `toast-${Math.random().toString(16).slice(2)}`,
        visible: false,
        message,
        description: options.description ?? '',
        type: options.type ?? 'default',
        html: options.html ? sanitizeHTML(options.html) : '',
        timeout: undefined,
        persistent: options.persistent === true,
        copied: false,
        copiedTimeout: undefined,
    };

    toaster.toasts.unshift(toast);
    if (toaster.toasts.length > 4) {
        const index = toaster.toasts.map((item) => item.persistent).lastIndexOf(false);
        if (index !== -1) {
            const [removed] = toaster.toasts.splice(index, 1);
            clearTimeout(removed.timeout);
            clearTimeout(removed.copiedTimeout);
        }
    }

    // Alpine $nextTick: the toast renders hidden first, then shows with its enter transition.
    tick().then(() => {
        const activeToast = find(toast.id);
        if (!activeToast) {
            return;
        }
        activeToast.visible = true;
        scheduleToast(activeToast, 4000);
    });
}

export function scheduleToast(toast: ToastItem, delay = 2000): void {
    clearTimeout(toast.timeout);
    if (toast.persistent) {
        return;
    }
    toast.timeout = setTimeout(() => removeToast(toast.id), delay);
}

export function pauseToast(toast: ToastItem): void {
    clearTimeout(toast.timeout);
}

export async function copyToast(toast: ToastItem): Promise<void> {
    await copyText(toast.description);
    toast.copied = true;
    clearTimeout(toast.copiedTimeout);
    toast.copiedTimeout = setTimeout(() => {
        toast.copied = false;
    }, 2000);
}

export function removeToast(id: string): void {
    const toast = find(id);
    if (!toast) {
        return;
    }
    toast.visible = false;
    clearTimeout(toast.timeout);
    clearTimeout(toast.copiedTimeout);
    setTimeout(() => {
        toaster.toasts = toaster.toasts.filter((item) => item.id !== id);
    }, 150);
}

window.toast = (message, options = {}) => {
    try {
        addToast(message, options);
    } catch (error) {
        console.error('Error showing toast:', error);
    }
};

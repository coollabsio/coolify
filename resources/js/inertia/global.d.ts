import type { TemplateToastType } from '@/lib/toast';

type EchoChannel = {
    listen(event: string, callback: (payload: unknown) => void): EchoChannel;
    stopListening(event: string, callback?: (payload: unknown) => void): EchoChannel;
};

declare global {
    interface Window {
        /** lib/toaster.svelte.ts on Svelte pages, components/toast.blade.php on Livewire pages. */
        toast?: (message: string, options?: { type?: TemplateToastType; description?: string; html?: string; persistent?: boolean }) => void;
        /** layouts/base.blade.php: DOMPurify with the allowed HTML of toasts. */
        sanitizeHTML?: (html: string) => string;
        /** layouts/base.blade.php (Reverb) */
        Echo?: { private(channel: string): EchoChannel };
        /** Set by app.ts; layouts/base.blade.php sends wire:navigate visits to it. */
        __coolifyInertiaVisit?: (url: string) => void;
    }
}

export {};

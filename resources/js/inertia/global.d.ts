import type { TemplateToastType } from '@/lib/toast';

type EchoChannel = {
    listen(event: string, callback: (payload: unknown) => void): EchoChannel;
    stopListening(event: string, callback?: (payload: unknown) => void): EchoChannel;
};

declare global {
    interface Window {
        /** lib/toaster.svelte.ts on Svelte pages, components/toast.blade.php on Livewire pages. */
        toast?: (message: string, options?: { type?: TemplateToastType; description?: string; html?: string; persistent?: boolean }) => void;
        /** layouts/base.blade.php (Reverb) on Livewire pages; a getter of lib/echo.ts on Svelte pages (app.ts). */
        Echo?: { private(channel: string): EchoChannel };
        /** Set by app.ts; layouts/base.blade.php sends wire:navigate visits to it. */
        __coolifyInertiaVisit?: (url: string) => void;
    }
}

export {};

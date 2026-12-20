declare global {
    interface Window {
        /** layouts/base.blade.php: URI patterns of the pages that this session shows with Svelte. */
        __coolifySvelteUris?: string[];
        /** layouts/base.blade.php: App\Support\UiStack::preferred(), the stack of a full page load without ?ui=. */
        __coolifyUiPreferred?: 'livewire' | 'svelte' | null;
        /** layouts/base.blade.php: applies the saved theme to <html>. */
        applyStoredTheme?: () => void;
        __coolifyMarkScrolled?: () => void;
    }
}

export {};

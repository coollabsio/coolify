declare global {
    interface Window {
        /** layouts/base.blade.php: URI patterns of the pages that this session shows with Svelte. */
        __coolifySvelteUris?: string[];
        /** layouts/base.blade.php: applies the saved theme to <html>. */
        applyStoredTheme?: () => void;
        /** Pages with settings or sections register the items that the command palette searches. */
        currentPageSearchItems?: () => unknown[];
        __coolifyMarkScrolled?: () => void;
    }
}

export {};

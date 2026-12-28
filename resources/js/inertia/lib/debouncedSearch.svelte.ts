/** The text of a search input (Blade x-model.debounce.150ms): `apply` gets it 150 ms after the last keystroke, and at once on clear(). */
export function debouncedSearch(apply: (search: string) => void) {
    let text = $state('');
    let timer: ReturnType<typeof setTimeout> | undefined;
    $effect(() => () => clearTimeout(timer));

    return {
        get text(): string {
            return text;
        },
        set text(value: string) {
            text = value;
            clearTimeout(timer);
            timer = setTimeout(() => apply(value), 150);
        },
        clear(): void {
            clearTimeout(timer);
            text = '';
            apply('');
        },
    };
}

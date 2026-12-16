/**
 * The CSS timing function of a theme token (resources/css/app.css @theme, for example --ease-out) for the Web
 * Animations API, which cannot read var(). Tailwind's ease-in and ease-out classes use these tokens.
 */
export function cssEasing(property: string, fallback: string): string {
    const value = getComputedStyle(document.documentElement).getPropertyValue(property).trim();
    return value || fallback;
}

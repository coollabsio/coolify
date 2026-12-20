/** An item of the "This page" scope of the command palette. */
export type PageSearchItem = { key?: string; label: string; breadcrumb: string; search_text: string; href: string; navigate?: boolean; element?: HTMLElement; action?: () => void };

export function vulnerabilitySearchItem(query: string, url: string | null): { name: string; type: string; description: string; link: string; search_text: string } | null;
export function scrollToSettingsSection(target: string | HTMLElement): void;
export function currentPageSearchItems(): PageSearchItem[];
export function scrollToHashSettingsSection(): void;

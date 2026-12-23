import type { PageSearchItem } from './page-globals.js';

/** The starred pages per menu (application, service, database, server): route names in the saved order. */
export type StarredMenus = Record<string, string[]>;

export type StarredMenuStore = {
    menus: StarredMenus;
    saved: StarredMenus;
    keys(menu: string): string[];
    isStarred(menu: string, key: string): boolean;
    toggle(menu: string, key: string): void;
    /** Moves `key` to the position of `targetKey`, without a save (drag in progress). */
    move(menu: string, key: string, targetKey: string): void;
    save(menu: string): void;
};

export function initializeStarredMenu(): void;
export function readStarredMenus(): StarredMenus;
export function registerStarredMenuStore(store: StarredMenuStore): void;
export function createStarredMenuStore(initialMenus: StarredMenus): StarredMenuStore;
export function starredMenuCommands(): PageSearchItem[];

// The starred pages of the resource and server menus on Svelte pages: the store of resources/js/starred-menu.js
// (the Alpine store on Livewire pages), made reactive with $state. It reads the saved stars once per full page
// load (#starred-menu-items of layouts/base.blade.php); after that the store is the source.
import { createStarredMenuStore, readStarredMenus, registerStarredMenuStore } from '../../starred-menu.js';

export const starredMenu = $state(createStarredMenuStore(readStarredMenus()));

// The command palette (starredMenuCommands() of resources/js/starred-menu.js) reads this store.
registerStarredMenuStore(starredMenu);

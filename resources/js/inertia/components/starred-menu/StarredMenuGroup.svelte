<script lang="ts">
    // components/starred-menu/group.blade.php: the "Starred" group at the top of a resource or server menu. It shows
    // the starred pages that this menu has, in the saved order; drag or Alt+Up/Down reorders them. The
    // data-starred-menu attribute gives the command palette its starred-page commands (resources/js/starred-menu.js).
    import Reicon from '@/components/ui/Reicon.svelte';
    import { visit } from '@/lib/shell.svelte';
    import { starredMenu } from '@/lib/starredMenu.svelte';
    import StarredMenuToggle from './StarredMenuToggle.svelte';
    import type { StarrableMenuItem } from './types';

    let { menu, items }: { menu: string; items: StarrableMenuItem[] } = $props();

    let dragging = $state<string | null>(null);

    const starred = $derived(
        starredMenu.keys(menu)
            .map((key) => items.find((item) => item.key === key))
            .filter((item): item is StarrableMenuItem => item !== undefined),
    );
    const paletteData = $derived(JSON.stringify({
        menu,
        items: items.map(({ key, label, href, active, navigate }) => ({ key, label, href, active, navigate })),
    }));

    function dragStart(event: DragEvent, key: string): void {
        dragging = key;
        if (event.dataTransfer) {
            event.dataTransfer.effectAllowed = 'move';
            event.dataTransfer.setData('text/plain', key);
        }
    }

    function dragOver(event: DragEvent, key: string): void {
        event.preventDefault();
        if (dragging && dragging !== key) {
            starredMenu.move(menu, dragging, key);
        }
    }

    function dragEnd(): void {
        if (dragging) {
            dragging = null;
            starredMenu.save(menu);
        }
    }

    /** Keyboard reorder (Alt+Arrow): swaps with the next shown starred page. */
    function moveBy(event: KeyboardEvent, key: string): void {
        if (!event.altKey || (event.key !== 'ArrowUp' && event.key !== 'ArrowDown')) {
            return;
        }
        event.preventDefault();
        const index = starred.findIndex((item) => item.key === key);
        const neighbour = starred[index + (event.key === 'ArrowUp' ? -1 : 1)];
        if (neighbour) {
            starredMenu.move(menu, key, neighbour.key);
            starredMenu.save(menu);
        }
    }
</script>

<div class="starred-menu" hidden={starred.length === 0} data-starred-menu={paletteData}>
    <div class="starred-menu-title">
        <span class="flex items-center gap-1.5">
            <Reicon name="star-filled" class="size-3 text-warning" />
            Starred
        </span>
        <span>{starred.length}</span>
    </div>
    <div class="flex flex-col gap-0.5" role="list" aria-label="Starred pages">
        {#each starred as item (item.key)}
            <div role="listitem" class={['starred-menu-row starred-menu-item', dragging === item.key && 'is-dragging']} draggable="true"
                ondragstart={(event) => dragStart(event, item.key)} ondragover={(event) => dragOver(event, item.key)}
                ondrop={(event) => event.preventDefault()} ondragend={dragEnd}>
                <a href={item.href} use:visit={item.navigate} draggable="false" class={['menu-item', item.active && 'menu-item-active']}
                    title="{item.label} (drag or press Alt+Up/Down to reorder)" onkeydown={(event) => moveBy(event, item.key)}>
                    <Reicon name={item.icon} class="menu-item-icon" />
                    <span class="menu-item-label">{item.label}</span>
                </a>
                <StarredMenuToggle {menu} page={item.key} label={item.label} />
            </div>
        {/each}
    </div>
    <div class="my-2 border-t border-neutral-200 dark:border-white/[0.06]" aria-hidden="true"></div>
</div>

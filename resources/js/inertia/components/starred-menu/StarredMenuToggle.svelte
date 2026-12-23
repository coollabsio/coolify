<script lang="ts">
    // components/starred-menu/toggle.blade.php: the star button of one menu page. It sits next to the link
    // (a button cannot be inside a link).
    import Reicon from '@/components/ui/Reicon.svelte';
    import { starredMenu } from '@/lib/starredMenu.svelte';

    let { menu, page, label }: { menu: string; page: string; label: string } = $props();

    const starred = $derived(starredMenu.isStarred(menu, page));
</script>

<button type="button" class="starred-menu-toggle" aria-pressed={starred ? 'true' : 'false'}
    title={starred ? 'Remove from Starred' : 'Add to Starred'} aria-label="Star {label}"
    onclick={(event) => { event.preventDefault(); event.stopPropagation(); starredMenu.toggle(menu, page); }}>
    <!-- Both icons, like the Blade toggle (x-show), so the icon tooltip treats the button the same way. -->
    <Reicon name="star" shown={!starred} />
    <Reicon name="star-filled" shown={starred} />
</button>

<script lang="ts">
    // A link inside the app: a plain <a href> (relative href kept as given) that opens a Svelte page with an
    // Inertia visit and any other page with a full load. An Inertia visit to a Livewire page renders it on
    // the server, gets a 409, and loads it again. The rule lives in visit() of lib/shell.svelte.ts.
    import type { Snippet } from 'svelte';
    import type { HTMLAnchorAttributes } from 'svelte/elements';
    import { visit } from '@/lib/shell.svelte';

    let { href, navigate = true, children, ...rest }: HTMLAnchorAttributes & { href: string | null; navigate?: boolean; children?: Snippet } = $props();
</script>

<a {href} use:visit={navigate} {...rest}>{@render children?.()}</a>

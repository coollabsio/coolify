<script lang="ts" module>
    /** resource_logo() of bootstrap/helpers/services.php. */
    export type ResourceLogoData = { src: string; dark: string | null; fallback: string | null; padded: boolean; favicon: string | null };
</script>

<script lang="ts">
    // components/resource-logo.blade.php: the logo of a resource (resource_logo()), replaced by its favicon once
    // that loads, and the resource type icon when there is no logo or it fails to load (resourceLogoLoaded /
    // resourceLogoError of layouts/base.blade.php).
    import Reicon from '@/components/ui/Reicon.svelte';

    let { logo, icon, iconClass = 'size-4' }: {
        logo: ResourceLogoData | null;
        /** browser-code (application), layers (service), or database. */
        icon: string;
        iconClass?: string;
    } = $props();

    // svelte-ignore state_referenced_locally
    let src = $state(logo?.src ?? '');
    let imageHidden = $state(false);
    let faviconShown = $state(false);
    let faviconRemoved = $state(false);
    // svelte-ignore state_referenced_locally
    let iconHidden = $state(!!logo);

    function logoError(event: Event, withFallback: boolean): void {
        if (withFallback && logo?.fallback && (event.currentTarget as HTMLImageElement).src !== logo.fallback) {
            src = logo.fallback;
            return;
        }
        imageHidden = true;
        if (!faviconShown) {
            iconHidden = false;
        }
    }
</script>

<span class="contents" data-resource-logo>
    {#if logo}
        <span class="flex size-full items-center justify-center" data-resource-logo-image hidden={imageHidden}>
            <img {src} alt="" data-fallback={logo.fallback} onerror={(event) => logoError(event, true)}
                class={['size-full object-contain', logo.padded && 'p-1', logo.dark && 'dark:hidden']} />
            {#if logo.dark}
                <img src={logo.dark} alt="" onerror={(event) => logoError(event, false)} class={['hidden size-full object-contain dark:block', logo.padded && 'p-1']} />
            {/if}
        </span>
        {#if logo.favicon && !faviconRemoved}
            <img src={logo.favicon} alt="" hidden={!faviconShown} data-resource-logo-favicon
                onload={() => { imageHidden = true; faviconShown = true; }} onerror={() => (faviconRemoved = true)}
                class="size-full object-contain p-1" />
        {/if}
    {/if}
    {#if !iconHidden}
        <Reicon name={icon} class={iconClass} />
    {/if}
</span>

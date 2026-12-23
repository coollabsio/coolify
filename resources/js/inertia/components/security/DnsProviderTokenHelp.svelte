<script lang="ts" module>
    /** IntegrationToken::DNS_PROVIDERS and the DNS entries of IntegrationToken::PROVIDER_NAMES. */
    export const DNS_PROVIDER_NAMES: Record<string, string> = {
        cloudflare: 'Cloudflare',
        hetzner: 'Hetzner DNS',
        digitalocean: 'DigitalOcean DNS',
    };

    export const isDnsProvider = (provider: string): boolean => provider in DNS_PROVIDER_NAMES;
</script>

<script lang="ts">
    // components/dns-provider-token-help.blade.php: how to create a token of the Hetzner and DigitalOcean DNS
    // providers. `button` shows the link as a button (the "New token" dialog).
    import ExternalLink from '@/components/ui/ExternalLink.svelte';

    let { provider, button = false }: { provider: string; button?: boolean } = $props();

    const help = $derived(({
        hetzner: {
            title: 'Hetzner API token',
            url: 'https://docs.hetzner.com/cloud/api/getting-started/generating-api-token/',
            link: 'Read the Hetzner guide',
        },
        digitalocean: {
            title: 'DigitalOcean personal access token',
            url: 'https://docs.digitalocean.com/reference/api/create-personal-access-token/',
            link: 'Read the DigitalOcean guide',
        },
    } as Record<string, { title: string; url: string; link: string }>)[provider] ?? null);
</script>

{#if help}
    <div class="rounded-lg border border-neutral-200 bg-neutral-50 p-3 text-[11px] leading-5 text-neutral-600 dark:border-white/[0.08] dark:bg-white/[0.025] dark:text-fg-dim">
        <div class="font-medium text-black dark:text-fg">{help.title}</div>
        {#if provider === 'hetzner'}
            <p>Create an API token with <span class="font-medium">Read &amp; Write</span> permission in the Hetzner Console: open the project that holds your DNS zones, then <span class="font-medium">Security</span> &gt; <span class="font-medium">API Tokens</span>. The zones must be in primary mode.</p>
        {:else}
            <p>Create a personal access token in the DigitalOcean control panel under <span class="font-medium">API</span> &gt; <span class="font-medium">Tokens</span>. Select custom scopes and give <span class="font-medium">domain</span> the read, create, update, and delete scopes. Add your domain under <span class="font-medium">Networking</span> &gt; <span class="font-medium">Domains</span>, and point its nameservers to DigitalOcean.</p>
            <p>Coolify adds a TXT record <code>_coolify-&lt;type&gt;-&lt;name&gt;</code> next to each record it creates, to mark the record as its own.</p>
        {/if}
        {#if button}
            <a href={help.url} target="_blank" rel="noopener noreferrer" class="button mt-2">
                {help.link}
                <ExternalLink />
            </a>
        {:else}
            <a href={help.url} target="_blank" rel="noopener noreferrer"
                class="font-medium text-coollabs hover:underline dark:text-brand-light">
                {help.link}
            </a>
        {/if}
    </div>
{/if}

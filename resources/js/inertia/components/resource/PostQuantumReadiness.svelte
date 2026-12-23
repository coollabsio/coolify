<script lang="ts" module>
    export type AlgorithmBadge = { name: string | null; badge: { label: string; type: string } | null };

    export type PostQuantumProps = {
        proxy: string | null;
        proxyKeyExchange: AlgorithmBadge;
        proxyUpdateUrl: string | null;
        browserBadges: { postQuantum: AlgorithmBadge; classical: AlgorithmBadge };
        checkUrl: string;
    };
</script>

<script lang="ts">
    // livewire/project/application/post-quantum-readiness.blade.php (Livewire Project\Application\PostQuantumReadiness):
    // the key exchange of the browser and the proxy, and the TLS of each domain (checked after the page loads).
    import { onMount } from 'svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Helper from '@/components/ui/Helper.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';
    import { sectionRequest } from '@/components/resource/section';

    type Hop = {
        from: string;
        to: string;
        error: string | null;
        keyExchange: AlgorithmBadge;
        certificate: AlgorithmBadge;
        ca: string | null;
        tlsIssues: string[];
    };

    let { postQuantum }: { postQuantum: PostQuantumProps } = $props();

    const label = 'text-sm font-medium text-neutral-950 dark:text-fg';
    const muted = 'text-xs text-neutral-500 dark:text-fg-dim';

    let domains = $state<{ domain: string; hops: Hop[] | null }[] | null>(null);

    /** The browser and whether it supports a post quantum key exchange (the Alpine x-data of the Blade view). */
    const browser = (() => {
        const userAgent = typeof navigator === 'undefined' ? '' : navigator.userAgent;
        for (const [name, pattern, minimum] of [
            ['Firefox', /Android.*Firefox\/(\d+)/, 145],
            ['Firefox', /Firefox\/(\d+)/, 132],
            ['Edge', /Edg\/(\d+)/, 131],
            ['Chrome', /Chrome\/(\d+)/, 131],
            ['Safari', /Version\/(\d+)[\d.]* (Mobile\/\S+ )?Safari/, 26],
        ] as [string, RegExp, number][]) {
            const version = userAgent.match(pattern)?.[1];
            if (version) {
                return { name: `${name} ${version}`, postQuantum: (Number(version) >= minimum) as boolean | null };
            }
        }
        return { name: 'Unknown', postQuantum: null as boolean | null };
    })();

    const browserAlgorithm = $derived<AlgorithmBadge>(
        browser.postQuantum === true ? postQuantum.browserBadges.postQuantum
            : browser.postQuantum === false ? postQuantum.browserBadges.classical
                : { name: null, badge: null },
    );

    onMount(async () => {
        const result = await sectionRequest<{ domains: { domain: string; hops: Hop[] | null }[] }>(postQuantum.checkUrl, {}, { reload: [] });
        domains = result.body?.domains ?? [];
    });

    function capitalize(text: string): string {
        return text.charAt(0).toUpperCase() + text.slice(1);
    }
</script>

{#snippet algorithm(value: AlgorithmBadge)}
    {#if value.badge === null}
        <span class="text-xs text-neutral-400 dark:text-fg-faint">Unknown</span>
    {:else}
        <span class="inline-flex min-w-0 items-center gap-2">
            <StatusBadge label={value.badge.label} type={value.badge.type as StatusBadgeType} />
            <span class="truncate font-mono text-xs text-neutral-500 dark:text-fg-dim">{value.name}</span>
        </span>
    {/if}
{/snippet}

{#snippet sectionHelper()}
    Post quantum cryptography stays safe against future quantum computers.<br><br>The key exchange matters now, because recorded traffic could be decrypted later. The certificate matters only once such a computer exists.
{/snippet}

<div>
    <SettingsSection id="post-quantum-section" title="Post quantum readiness" helper={sectionHelper}>
        <div class="overflow-x-auto">
            <div class="grid min-w-[44rem] grid-cols-[10rem_13rem_12rem_minmax(0,1fr)] items-start gap-x-6 gap-y-3">
                <span></span>
                <span class="{muted} flex items-center gap-1">
                    Key exchange
                    <Helper helper="Agrees on the keys that encrypt the traffic. Post quantum keeps recorded traffic private, also from a future quantum computer." />
                </span>
                <span class="{muted} flex items-center gap-1">
                    Certificate
                    <Helper helper="Proves that the domain is yours, signed by a certificate authority (CA). Interim means P-384 or RSA 3072+, the best choice until post quantum certificates arrive." />
                </span>
                <span class="{muted} flex items-center gap-1">
                    TLS
                    <Helper helper="Modern means TLS 1.2 or newer, with forward secrecy. Without forward secrecy, a key that leaks later decrypts recorded traffic." />
                </span>

                <div class="min-w-0">
                    <p class={label}>Your browser</p>
                    <p class={muted}>{browser.name}</p>
                </div>
                <div class="min-w-0">{@render algorithm(browserAlgorithm)}</div>
                <span class={muted}>—</span>
                <span class={muted}>—</span>

                {#if postQuantum.proxy}
                    <div class="min-w-0">
                        <p class={label}>Proxy</p>
                        <p class="{muted} truncate">{postQuantum.proxy}</p>
                    </div>
                    <div class="flex min-w-0 items-center gap-2">
                        {@render algorithm(postQuantum.proxyKeyExchange)}
                        {#if postQuantum.proxyUpdateUrl}
                            <AppLink class="{muted} underline" href={postQuantum.proxyUpdateUrl}>Update</AppLink>
                        {/if}
                    </div>
                    <span class={muted}>—</span>
                    <span class={muted}>—</span>
                {/if}

                <div class="{muted} col-span-4 mt-3 flex items-center gap-1 border-t border-neutral-200 pt-5 font-medium dark:border-white/[0.08]">
                    Domains
                    <Helper helper="Checked from Coolify. With the Cloudflare proxy, visitors connect to Cloudflare, and Cloudflare connects to your proxy, so each connection gets a row." />
                </div>

                {#if domains === null}
                    <p class="{muted} col-span-4">Checking the domains...</p>
                {:else}
                    {#each domains as { domain, hops } (domain)}
                        <p class={[label, hops !== null && 'col-span-4', 'truncate']}>{domain}</p>
                        {#if hops === null}
                            <span class="{muted} col-span-3 leading-5">No HTTPS</span>
                        {:else}
                            {#each hops as hop, index (index)}
                                <span class="{muted} pl-3 leading-5">{hop.from} → {hop.to}</span>
                                {#if hop.error}
                                    <span class="{muted} col-span-3 leading-5">{hop.error}</span>
                                {:else}
                                    {@render algorithm(hop.keyExchange)}
                                    <div class="flex min-w-0 flex-col items-start">
                                        {@render algorithm(hop.certificate)}
                                        {#if hop.ca}
                                            <p class="{muted} font-mono">CA {hop.ca}</p>
                                        {/if}
                                    </div>
                                    <span class="flex min-w-0 flex-wrap items-center gap-x-2">
                                        <StatusBadge label={hop.tlsIssues.length ? 'Outdated' : 'Modern'} type={hop.tlsIssues.length ? 'warning' : 'success'} />
                                        <span class={muted}>{hop.tlsIssues.length ? capitalize(hop.tlsIssues.join(', ')) : 'TLS 1.2+'}</span>
                                    </span>
                                {/if}
                            {/each}
                        {/if}
                    {:else}
                        <p class="{muted} col-span-4">No domains.</p>
                    {/each}
                {/if}
            </div>
        </div>

        <p class="mt-5 text-[13px] leading-5 text-neutral-600 dark:text-fg-dim">
            Let's Encrypt plans post quantum certificates for 2027. Until then, Coolify requests P-384 certificates, the
            recommended interim.
            <a class="font-medium underline" href="https://coolify.io/docs/core/security/post-quantum" target="_blank">Learn how to fix each check.</a>
        </p>
    </SettingsSection>
</div>

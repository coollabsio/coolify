<script lang="ts" module>
    import type { StatusBadgeType } from '@/components/ui/StatusBadge.svelte';

    /** NodeInternalDnsPage::records(). */
    export type DnsRecord = {
        hostname: string;
        address: string;
        server: string;
        serverAddress: string;
        badge: { status: string; type: StatusBadgeType };
        updatedAt: string;
        updated: string;
    };
</script>

<script lang="ts">
    // One record of livewire/node/internal-dns.blade.php. The addresses stay hidden until the user shows them; copy
    // works without showing.
    import CopyButton from '@/components/ui/CopyButton.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';

    let { record, class: className }: { record: DnsRecord; class: string } = $props();
    let shown = $state(false);
</script>

<div class="{className} min-h-12 items-center text-[12px] last:border-b-0 dark:border-white/[0.07]">
    <div class="flex min-w-0 items-center gap-2">
        <span class="truncate font-mono text-[11px] text-black dark:text-fg">{record.hostname}</span>
        <CopyButton value={record.hostname} label="Copy internal hostname" />
    </div>
    <div class="flex min-w-0 items-center gap-2">
        {#if shown}
            <span class="font-mono text-[11px] text-neutral-600 dark:text-fg-dim">{record.address}</span>
        {:else}
            <span class="font-mono text-[11px] tracking-widest text-neutral-400 dark:text-fg-faint" aria-hidden="true">••••••••</span>
        {/if}
        <button type="button" class="icon-button size-6!" onclick={() => (shown = !shown)}
            aria-label={shown ? 'Hide addresses' : 'Show addresses'} title={shown ? 'Hide' : 'Show'}>
            <Reicon name={shown ? 'eye-off2' : 'eye'} class="size-3.5" />
        </button>
        <CopyButton value={record.address} label="Copy internal address" />
    </div>
    <div class="min-w-0">
        <p class="truncate text-black dark:text-fg">{record.server}</p>
        <p class="font-mono text-[10px] text-neutral-500 dark:text-fg-faint">
            {#if shown}<span>{record.serverAddress}</span>{:else}<span class="tracking-widest" aria-hidden="true">••••••••</span>{/if}
        </p>
    </div>
    <div class="justify-self-start"><StatusBadge status={record.badge.status} type={record.badge.type} /></div>
    <span class="text-neutral-500 dark:text-fg-faint" title={record.updatedAt}>{record.updated}</span>
</div>

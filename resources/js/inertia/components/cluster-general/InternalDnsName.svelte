<script lang="ts" module>
    export type InternalDnsNameData = {
        /** "application", "database". */
        kind: string;
        /** Empty until the workload is placed on a server. */
        name: string;
        suffix: string;
        /** The address in the stack, which does not change. */
        stackAddress: string | null;
    };
</script>

<script lang="ts">
    // livewire/project/cluster-application/partials/internal-dns-name.blade.php.
    import { untrack } from 'svelte';
    import Button from '@/components/ui/Button.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import FormInput from './FormInput.svelte';
    import { SavedForm } from './savedForm.svelte';

    let { dns, url, canUpdate }: { dns: InternalDnsNameData; url: string; canUpdate: boolean } = $props();

    const form = new SavedForm(untrack(() => ({ internalDnsName: dns.name })));
    $effect(() => {
        const next = { internalDnsName: dns.name };
        untrack(() => form.follow(next));
    });
</script>

<SettingsSection id="cluster-application-internal-dns-name" title="Internal DNS name"
    helper="The name that other applications in the cluster use to reach this {dns.kind}. A change applies right away, without a redeploy.">
    {#if !dns.name}
        <p class="text-sm text-neutral-500 dark:text-fg-dim">
            The internal DNS name is assigned when the {dns.kind} is placed on a server.
        </p>
    {:else}
        <form onsubmit={(event) => { event.preventDefault(); form.save(url); }} class="flex flex-col gap-3">
            <div class="flex flex-wrap items-end gap-2">
                <div class="min-w-0 flex-1">
                    <FormInput {form} id="internalDnsName" label="Internal DNS name" maxlength={63} required disabled={!canUpdate} />
                </div>
                <span class="mb-2 font-mono text-xs text-neutral-500 dark:text-fg-faint">{dns.suffix}</span>
                {#if canUpdate}
                    <Button type="submit" loading={form.saving}>Save</Button>
                {/if}
            </div>
            <p class="text-xs text-neutral-500 dark:text-fg-dim">
                Applications that connect to <span class="font-mono">{dns.name}{dns.suffix}</span>
                must use the new name after a change.
                {#if dns.stackAddress}
                    The stack address <span class="font-mono">{dns.stackAddress}</span> does not change.
                {/if}
            </p>
        </form>
    {/if}
</SettingsSection>

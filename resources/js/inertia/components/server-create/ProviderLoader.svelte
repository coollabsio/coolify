<script lang="ts">
    // The `wire:init` states of the cloud provider forms: "Loading X" while the provider lists load, and
    // "Unable to load X" when the token cannot read them.
    import type { Snippet } from 'svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import SkeletonForm from '@/components/ui/skeleton/Form.svelte';

    let { providerLabel, loadingDescription, loading, error, selectAnotherTokenUrl, spinner = false, children }: {
        providerLabel: string;
        loadingDescription: string;
        loading: boolean;
        error: string | null;
        selectAnotherTokenUrl: string;
        /** Hostinger: a spinner instead of the form skeleton. */
        spinner?: boolean;
        children: Snippet;
    } = $props();
</script>

<div>
    {#if loading}
        <SettingsSection title="Loading {providerLabel}" description={loadingDescription}>
            {#if spinner}
                <div class="flex min-h-40 items-center justify-center">
                    <Loading text="Loading {providerLabel} data..." />
                </div>
            {:else}
                <SkeletonForm fields={6} label="Loading {providerLabel} data" />
            {/if}
        </SettingsSection>
    {:else if error}
        <SettingsSection title="Unable to load {providerLabel}"
            description="The selected token could not access the provider API.">
            <Callout type="error" title="Provider request failed">
                <pre class="mt-2 whitespace-pre-wrap break-words text-[11px]">{error}</pre>
            </Callout>
            <div class="mt-4">
                <AppLink class="button" href={selectAnotherTokenUrl}>Select another token</AppLink>
            </div>
        </SettingsSection>
    {:else}
        {@render children()}
    {/if}
</div>

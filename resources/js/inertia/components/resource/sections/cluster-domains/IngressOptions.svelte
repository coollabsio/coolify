<script lang="ts">
    // livewire/project/cluster-application/proxy-options.blade.php (App\Support\ClusterProxyOptions): basic auth, the IP
    // allow list, headers, compression, and the path strip of all domains of a cluster application.
    import { untrack } from 'svelte';
    import FormInput from '@/components/cluster-general/FormInput.svelte';
    import { SavedForm } from '@/components/cluster-general/savedForm.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Listbox, { type ListboxOption, type ListboxValue } from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import { sectionRequest } from '../../section';
    import type { ClusterDomainsProps } from './types';

    let { options, canUpdate, urls }: { options: NonNullable<ClusterDomainsProps['options']>; canUpdate: boolean; urls: ClusterDomainsProps['urls'] } = $props();

    const form = new SavedForm(untrack(() => options.form));
    $effect(() => {
        const next = options.form;
        untrack(() => form.follow(next));
    });
    let generating = $state(false);

    async function generatePassword(): Promise<void> {
        generating = true;
        const { body } = await sectionRequest<{ password?: string }>(urls.password, {}, { reload: [] });
        generating = false;
        if (body?.password) {
            form.values.basicAuthPassword = body.password;
        }
    }
</script>

{#snippet toggle(field: 'basicAuthEnabled' | 'gzipEnabled' | 'stripPrefixEnabled', label: string, helper: string, options: ListboxOption[])}
    <Listbox id={field} {label} {helper} {options} disabled={!canUpdate}
        bind:value={() => String(form.values[field]), (value: ListboxValue) => (form.values[field] = value === 'true')} />
{/snippet}
{#snippet lines(field: 'allowedIps' | 'requestHeaders' | 'responseHeaders', label: string, helper: string, placeholder: string)}
    <Textarea id={field} {label} {helper} {placeholder} rows={3} monospace disabled={!canUpdate} dirty={form.isDirty(field)} error={form.errors[field]}
        bind:value={() => form.values[field] as string, (value) => (form.values[field] = value)} />
{/snippet}

<SettingsSection id="cluster-application-proxy-options" title="Ingress options"
    helper="Applies to all domains of this application. Ingress servers apply a change without a redeploy.">
    <form onsubmit={(event) => { event.preventDefault(); void form.save(urls.options); }} class="application-settings-form flex flex-col gap-4">
        {#if !options.supported}
            <Callout type="warning" title="Upgrade Sentinel to use these options">
                Basic auth, the IP allow list, headers, and compression need Sentinel with ingress.route_options.v1
                on every server of the cluster. Until then, Coolify cannot save basic auth or an IP allow list,
                and ingress does not apply headers and compression.
            </Callout>
        {/if}
        {#if form.errors.proxyOptions}
            <Callout type="danger" title="The ingress options were not saved">{form.errors.proxyOptions}</Callout>
        {/if}

        <div class="flex flex-col gap-3">
            <div class="grid gap-4 lg:grid-cols-2">
                {@render toggle('basicAuthEnabled', 'Basic auth',
                    'Ingress asks for a username and a password before a request reaches the application. Coolify sends only a bcrypt hash of the password to the servers.',
                    [{ value: 'false', label: 'None' }, { value: 'true', label: 'HTTP Basic Authentication' }])}
            </div>
            <!-- Hidden, not removed: the fields keep their text. -->
            <div class="grid gap-4 lg:grid-cols-2" style:display={form.values.basicAuthEnabled ? null : 'none'}>
                <FormInput {form} id="basicAuthUsername" label="Username" autocomplete="off" disabled={!canUpdate} />
                <div class="flex items-end gap-2">
                    <div class="grow">
                        <FormInput {form} type="password" id="basicAuthPassword" label="Password" autocomplete="new-password" disabled={!canUpdate}
                            helper="8 to 72 printable ASCII characters. Generate makes a random password." />
                    </div>
                    {#if canUpdate}
                        <Button onclick={generatePassword} loading={generating}>Generate</Button>
                    {/if}
                </div>
            </div>
        </div>

        {@render lines('allowedIps', 'IP allow list',
            'One IPv4 or IPv6 address or CIDR range on each line, at most 32. Other addresses get 403. Ingress checks the address that connects to it, so behind a CDN or a load balancer it sees the address of that proxy.',
            '203.0.113.0/24\n2001:db8::/32')}

        <div class="grid gap-4 lg:grid-cols-2">
            {@render lines('requestHeaders', 'Request headers',
                'One Name: Value on each line, at most 16. Ingress sets them on each request to the application. Every server of the cluster stores them as plain text, so do not put a token here.',
                'X-Team: web')}
            {@render lines('responseHeaders', 'Response headers',
                'One Name: Value on each line, at most 16. Ingress sets them on each response, also when the application sets the same header.',
                'X-Frame-Options: DENY')}
        </div>

        <div class="grid gap-4 lg:grid-cols-2">
            {@render toggle('gzipEnabled', 'Compression', 'Ingress compresses responses with zstd or gzip when the client accepts it.',
                [{ value: 'true', label: 'Enabled' }, { value: 'false', label: 'Disabled' }])}
            {@render toggle('stripPrefixEnabled', 'Path prefixes',
                'For a domain with a path, like /api, ingress removes the path before the request reaches the application.',
                [{ value: 'true', label: 'Strip prefixes' }, { value: 'false', label: 'Keep paths as-is' }])}
        </div>

        {#if canUpdate}
            <div class="flex justify-end">
                <Button type="submit" isHighlighted loading={form.saving}>Save</Button>
            </div>
        {/if}
    </form>
</SettingsSection>

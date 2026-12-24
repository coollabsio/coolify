<script lang="ts" module>
    export type IngressForm = {
        isHttpBasicAuthEnabled: boolean;
        httpBasicAuthUsername: string | null;
        httpBasicAuthPassword: string | null;
        httpBasicAuthHashAlgorithm: string;
        httpBasicAuthBcryptCost: number;
        httpBasicAuthArgon2idMemoryCost: number;
        httpBasicAuthArgon2idTimeCost: number;
        ipAllowlist: string | null;
        isGzipEnabled: boolean;
        isStripprefixEnabled: boolean;
        certificateResolverMode: string;
        certificateResolverName: string | null;
    };

    /** IngressOptionsController::props(). */
    export type IngressOptionsProps = {
        canUpdate: boolean;
        form: IngressForm;
        isTraefikProxy: boolean;
        serverCertificateResolver: string;
        labelsManagedByCoolify: boolean;
        isCompose: boolean;
        supportsArgon2id: boolean;
        argon2idDescription: string;
        urls: { basicAuth: string; ipAllowlist: string; proxyOptions: string; certificateResolver: string };
    };
</script>

<script lang="ts">
    // livewire/project/application/ingress-options.blade.php (IngressOptionsController): the proxy options that apply to
    // all domains of an application. A listbox saves its form at once; the text fields save from the unsaved bar.
    import { untrack } from 'svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxOption, type ListboxValue } from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { configurationChangedReload, sectionRequest } from '../../section';

    let { ingress, labelsUrl }: { ingress: IngressOptionsProps; labelsUrl: string } = $props();

    type Field = keyof IngressForm;
    const basicAuthFields: Field[] = ['isHttpBasicAuthEnabled', 'httpBasicAuthUsername', 'httpBasicAuthPassword', 'httpBasicAuthHashAlgorithm',
        'httpBasicAuthBcryptCost', 'httpBasicAuthArgon2idMemoryCost', 'httpBasicAuthArgon2idTimeCost'];

    // svelte-ignore state_referenced_locally
    let form = $state<IngressForm>({ ...ingress.form });
    // svelte-ignore state_referenced_locally
    let synced = $state<IngressForm>({ ...ingress.form });
    let errors = $state<Record<string, string>>({});
    let saving = $state(false);

    const isDirty = (field: Field): boolean => String(form[field] ?? '') !== String(synced[field] ?? '');

    // Every action of the Domains page reloads the props: a field with unsaved text keeps it.
    $effect.pre(() => {
        const next = ingress.form;
        untrack(() => {
            const typed = Object.fromEntries((Object.keys(next) as Field[]).filter(isDirty).map((field) => [field, form[field]]));
            form = { ...next, ...typed };
            synced = { ...next };
        });
    });

    const canUpdate = $derived(ingress.canUpdate);
    const usesArgon2id = $derived(form.httpBasicAuthHashAlgorithm === 'argon2id');

    async function save(url: string, fields: Field[], data: Record<string, unknown> = {}): Promise<void> {
        saving = true;
        const values = Object.fromEntries(fields.map((field) => [field, form[field]]));
        const result = await sectionRequest<{ saved?: boolean }>(url, { ...values, ...data }, { reload: configurationChangedReload });
        saving = false;
        errors = result.errors;
        if (result.body?.saved) {
            // The reload then brings the saved values, for example the normalized allowlist.
            synced = { ...synced, ...values };
        }
    }

    const saveBasicAuth = (): Promise<void> => save(ingress.urls.basicAuth, basicAuthFields, { httpBasicAuthPassword: undefined, password: form.httpBasicAuthPassword });
    const saveIpAllowlist = (): Promise<void> => save(ingress.urls.ipAllowlist, ['ipAllowlist']);
    const saveProxyOptions = (): Promise<void> => save(ingress.urls.proxyOptions, ['isGzipEnabled', 'isStripprefixEnabled']);
    const saveCertificateResolver = (): Promise<void> => save(ingress.urls.certificateResolver, ['certificateResolverMode', 'certificateResolverName']);

    function saveCertificateResolverMode(): Promise<void> | void {
        // A custom resolver waits for its name before it saves.
        if (form.certificateResolverMode === 'custom' && !form.certificateResolverName?.trim()) {
            errors = {};
            return;
        }
        return saveCertificateResolver();
    }

    const resolverOptions = $derived<ListboxOption[]>([
        { value: 'server', label: `Server setting (${ingress.serverCertificateResolver})` },
        { value: 'none', label: 'None (use your own certificates)' },
        { value: 'custom', label: 'Custom resolver' },
    ]);
    const range = (first: number, last: number): ListboxOption[] =>
        Array.from({ length: last - first + 1 }, (_, index) => ({ value: first + index, label: String(first + index) }));
</script>

{#snippet toggle(field: 'isHttpBasicAuthEnabled' | 'isGzipEnabled' | 'isStripprefixEnabled', label: string, helper: string, options: ListboxOption[], onchange: () => Promise<void>)}
    <Listbox id={field} {label} {helper} {options} disabled={!canUpdate} {onchange}
        bind:value={() => String(form[field]), (value: ListboxValue) => (form[field] = value === 'true')} />
{/snippet}

<div>
    <SettingsSection id="application-ingress-options" title="Ingress options"
        helper="Applies to all domains of this application. Redeploy the application to apply a change.">
        {#if !ingress.labelsManagedByCoolify}
            <Empty size="sm" title="Ingress options are managed through labels" iconName="globe"
                description="Container labels are managed manually for this application. Switch label management back to Coolify to configure the ingress options here.">
                <AppLink class="button" href={labelsUrl}>Go to Container labels</AppLink>
            </Empty>
        {:else}
            <div class="flex flex-col gap-5">
                {#if !ingress.isCompose}
                    <div>
                        {@render toggle('isHttpBasicAuthEnabled', 'Basic auth',
                            'The proxy asks for a username and a password before a request reaches the application. Coolify supports one username and password.',
                            [{ value: 'false', label: 'None' }, { value: 'true', label: 'HTTP Basic Authentication' }], saveBasicAuth)}
                        {#if form.isHttpBasicAuthEnabled}
                            <form onsubmit={(event) => { event.preventDefault(); void saveBasicAuth(); }}
                                class="mt-5 grid w-full gap-4 border-t border-neutral-200 pt-5 sm:grid-cols-2 dark:border-white/[0.07]">
                                <UnsavedBar dirty={isDirty('httpBasicAuthUsername') || isDirty('httpBasicAuthPassword')} {saving} onsave={saveBasicAuth} />
                                <Input id="httpBasicAuthUsername" label="Username" required autocomplete="off" disabled={!canUpdate}
                                    bind:value={form.httpBasicAuthUsername} dirty={isDirty('httpBasicAuthUsername')} />
                                <Input id="httpBasicAuthPassword" type="password" label="Password" required autocomplete="new-password" disabled={!canUpdate}
                                    bind:value={form.httpBasicAuthPassword} dirty={isDirty('httpBasicAuthPassword')} />
                            </form>
                            <div class="mt-5 border-t border-neutral-200 pt-5 dark:border-white/[0.07]">
                                <h3 class="mb-3 text-sm font-semibold text-black dark:text-fg">Password hashing</h3>
                                <div class={['grid w-full gap-4', usesArgon2id ? 'sm:grid-cols-3' : 'sm:grid-cols-2']}>
                                    <Listbox id="httpBasicAuthHashAlgorithm" label="Algorithm" disabled={!canUpdate} onchange={saveBasicAuth}
                                        helper="Algorithm that hashes the password for the proxy labels.<br><br>Traefik supports only bcrypt. Argon2id needs the Caddy proxy, version 2.11 or newer. With Argon2id, labels generated for Traefik use bcrypt."
                                        bind:value={() => form.httpBasicAuthHashAlgorithm, (value: ListboxValue) => (form.httpBasicAuthHashAlgorithm = String(value))}
                                        options={[
                                            { value: 'bcrypt', label: 'bcrypt', description: 'Works with every proxy' },
                                            { value: 'argon2id', label: 'Argon2id', disabled: !ingress.supportsArgon2id, description: ingress.argon2idDescription },
                                        ]} />
                                    {#if usesArgon2id}
                                        <div class="min-w-0">
                                            <Listbox id="httpBasicAuthArgon2idMemoryCost" label="Memory" disabled={!canUpdate} onchange={saveBasicAuth}
                                                helper="Memory that the proxy needs to check a password. More memory makes the hash harder to crack, but every login attempt that the proxy has not seen before uses this much memory on the server."
                                                bind:value={() => form.httpBasicAuthArgon2idMemoryCost, (value: ListboxValue) => (form.httpBasicAuthArgon2idMemoryCost = Number(value))}
                                                options={[8, 16, 32, 64, 128, 256].map((mebibytes) => ({ value: mebibytes * 1024, label: `${mebibytes} MiB` }))} />
                                        </div>
                                        <div class="min-w-0">
                                            <Listbox id="httpBasicAuthArgon2idTimeCost" label="Iterations" disabled={!canUpdate} onchange={saveBasicAuth}
                                                helper="Number of passes over the memory. More iterations make the hash harder to crack and a password check slower."
                                                bind:value={() => form.httpBasicAuthArgon2idTimeCost, (value: ListboxValue) => (form.httpBasicAuthArgon2idTimeCost = Number(value))}
                                                options={range(1, 12)} />
                                        </div>
                                    {:else}
                                        <div class="min-w-0">
                                            <Listbox id="httpBasicAuthBcryptCost" label="Cost factor" disabled={!canUpdate} onchange={saveBasicAuth}
                                                helper="Each step doubles the work to check or crack the password. Traefik checks the password on every request, so a higher cost makes every request slower."
                                                bind:value={() => form.httpBasicAuthBcryptCost, (value: ListboxValue) => (form.httpBasicAuthBcryptCost = Number(value))}
                                                options={range(4, 14)} />
                                        </div>
                                    {/if}
                                </div>
                            </div>
                        {/if}
                    </div>
                    <form onsubmit={(event) => { event.preventDefault(); void saveIpAllowlist(); }} class="w-full border-t border-neutral-200 pt-5 dark:border-white/[0.07]">
                        <UnsavedBar dirty={isDirty('ipAllowlist')} {saving} onsave={saveIpAllowlist} />
                        <Textarea id="ipAllowlist" label="IP allowlist" rows={3} monospace placeholder={'203.0.113.0/24\n2001:db8::/32'} disabled={!canUpdate}
                            helper="Only these IP addresses or CIDR ranges (IPv4 or IPv6, one on each line) can reach the application. Other clients get HTTP 403. Leave empty to allow everyone.<br><br>The proxy checks the IP that connects to it. If a CDN or another proxy (for example Cloudflare) is in front of Coolify, restrict access there instead."
                            bind:value={form.ipAllowlist} dirty={isDirty('ipAllowlist')} />
                    </form>
                {/if}

                <div class={['grid w-full gap-4 sm:grid-cols-2', !ingress.isCompose && 'border-t border-neutral-200 pt-5 dark:border-white/[0.07]']}>
                    {@render toggle('isGzipEnabled', 'Compression',
                        'The proxy compresses responses with gzip when the client accepts it. Some applications compress responses already. Then you do not need this.',
                        [{ value: 'true', label: 'Enabled' }, { value: 'false', label: 'Disabled' }], saveProxyOptions)}
                    {@render toggle('isStripprefixEnabled', 'Path prefixes',
                        'For a domain with a path, like /api, the proxy removes the path before the request reaches the application.',
                        [{ value: 'true', label: 'Strip prefixes' }, { value: 'false', label: 'Keep paths as-is' }], saveProxyOptions)}
                    {#if ingress.isTraefikProxy}
                        <Listbox id="certificateResolverMode" label="Certificate resolver" options={resolverOptions} disabled={!canUpdate} onchange={saveCertificateResolverMode}
                            helper="Traefik certificate resolver for the HTTPS routes of this application. Choose <span class='font-bold'>None</span> for domains that use certificates from the dynamic configuration of Traefik (for example Cloudflare Origin CA certificates). Redeploy the application to apply the change."
                            bind:value={() => form.certificateResolverMode, (value: ListboxValue) => (form.certificateResolverMode = String(value))} />
                        {#if form.certificateResolverMode === 'custom'}
                            <form onsubmit={(event) => { event.preventDefault(); void saveCertificateResolver(); }} class="w-full">
                                <UnsavedBar dirty={isDirty('certificateResolverName')} {saving} onsave={saveCertificateResolver} />
                                <Input id="certificateResolverName" label="Resolver name" placeholder="cloudflare" required disabled={!canUpdate}
                                    helper="Name of a certificate resolver in your Traefik configuration. Letters, numbers, hyphens, and underscores only."
                                    bind:value={form.certificateResolverName} dirty={isDirty('certificateResolverName')} error={errors.certificateResolverName} />
                            </form>
                        {/if}
                    {/if}
                </div>
            </div>
        {/if}
    </SettingsSection>
</div>

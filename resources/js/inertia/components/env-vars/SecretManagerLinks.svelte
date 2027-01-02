<script lang="ts" module>
    /** The props of Web\Resource\EnvironmentVariables\SecretManagerController::props(). */
    export type SecretManagerProps = {
        canUpdate: boolean;
        /** Gate useTeamCredentials: the provider settings fields (canGate of the Blade inputs). */
        canUseTeamCredentials: boolean;
        canViewIntegrationTokens: boolean;
        integrationTokensUrl: string;
        hasTokens: boolean;
        /** Only for users who may update the resource. */
        tokens: { value: string; label: string }[];
        /** An unavailable source (its token does not allow this environment) has no details. */
        link: { unavailable: true } | {
            unavailable: false;
            tokenUuid: string | null;
            provider: string | null;
            providerName: string | null;
            tokenName: string | null;
            dopplerTokenType: string | null;
            summary: string;
            /** Only for users who may update the resource. */
            settings: Record<string, string>;
        } | null;
        /** The named sources other than `default` ({{vault.<source>.KEY}}), read-only: coolify.json and the API manage them. */
        otherSources?: ({ name: string; reference: string } & ({ unavailable: true } | { unavailable: false; providerName: string; tokenName: string }))[];
        urls: Record<'token' | 'settings' | 'remove' | 'keys' | 'reference' | 'import', string>;
    };
</script>

<script lang="ts">
    // livewire/project/shared/secret-manager-links.blade.php (Livewire Project\Shared\SecretManagerLinks): the secret
    // manager source of a resource, its provider settings, and the remote key names ("Add as variable", "Import all").
    //
    // Props: secretManager (SecretManagerProps), onchanged() after a change that adds variables (reload the list).
    import { router } from '@inertiajs/svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { submitJson } from '@/lib/http';

    let { secretManager, onchanged }: { secretManager: SecretManagerProps; onchanged?: () => void } = $props();

    const description = 'Reference remote secrets in your environment variables with {{vault.KEY}}. Values are fetched at deployment time and are never stored in the Coolify database. Changing the source does not re-check existing references — missing keys fail the next deployment.';
    const removeSourceWarning = 'Existing {{vault.*}} reference variables will fail the next deployment until they are removed too.';

    const link = $derived(secretManager.link);
    let settings = $state<Record<string, string>>({});
    let errors = $state<Record<string, string>>({});
    let keys = $state<string[]>([]);
    let invalidKeys = $state<string[]>([]);
    let keysLoaded = $state(false);
    let keySearch = $state('');
    let busy = $state<string | null>(null);

    // The saved settings as text: a reload of the variable list must not drop unsaved settings.
    const savedSettings = $derived(link && !link.unavailable ? JSON.stringify(link.settings) : null);
    $effect.pre(() => {
        settings = savedSettings === null ? {} : JSON.parse(savedSettings);
        if (savedSettings === null) resetKeys();
    });

    const filteredKeys = $derived(keySearch.trim() === '' ? keys : keys.filter((key) => key.toLowerCase().includes(keySearch.toLowerCase())));

    function resetKeys(): void {
        keys = [];
        invalidKeys = [];
        keysLoaded = false;
        keySearch = '';
    }

    function reload(): void {
        router.reload({ only: ['sectionProps'] });
    }

    async function selectToken(value: ListboxValue): Promise<void> {
        // An unavailable source hides its settings. Leave them out, so the server keeps the saved ones when access has returned.
        const result = await submitJson(secretManager.urls.token, { integration_token_uuid: value, ...(link?.unavailable ? {} : { settings }) });
        errors = result.errors;
        if (result.ok) {
            resetKeys();
            reload();
        }
    }

    async function saveSettings(): Promise<void> {
        const result = await submitJson(secretManager.urls.settings, { settings });
        errors = result.errors;
        if (result.ok) {
            resetKeys();
            reload();
        }
    }

    async function loadKeys(): Promise<void> {
        busy = 'keys';
        const result = await submitJson<{ keys?: string[]; invalid?: string[]; unavailable?: boolean }>(secretManager.urls.keys);
        busy = null;
        if (result.body?.unavailable) {
            reload();
        } else if (result.ok && result.body?.keys) {
            keys = result.body.keys;
            invalidKeys = result.body.invalid ?? [];
            keysLoaded = true;
        }
    }

    async function addReference(key: string): Promise<void> {
        busy = `add-${key}`;
        await submitJson(secretManager.urls.reference, { key });
        busy = null;
        onchanged?.();
    }

    async function importAll(): Promise<void> {
        busy = 'import';
        await submitJson(secretManager.urls.import);
        busy = null;
        onchanged?.();
    }

    async function removeSource(): Promise<true> {
        const result = await submitJson(secretManager.urls.remove);
        if (result.ok) {
            resetKeys();
            reload();
        }
        return true;
    }

    function settingInput(id: string): { error: string | undefined } {
        return { error: errors[`settings.${id}`] };
    }
</script>

{#snippet setting(id: string, label: string, placeholder: string | null, required: boolean)}
    <Input {required} id="settings.{id}" {label} placeholder={placeholder ?? ''} bind:value={() => settings[id] ?? '', (value) => (settings[id] = String(value ?? ''))} error={settingInput(id).error}
        disabled={!secretManager.canUseTeamCredentials} onblur={saveSettings} />
{/snippet}

<div class="mt-8">
    <SettingsSection title="Secret manager" {description}>
        {#if link?.unavailable}
            <p class="text-sm text-warning">Access to this source has been revoked for this environment.</p>
        {/if}

        {#if !link && !secretManager.hasTokens}
            {#if secretManager.canViewIntegrationTokens}
                <Empty title="No tokens available for this environment"
                    description="Add a Doppler, Infisical, or HashiCorp Vault token or allow access to this environment." iconName="keys" size="sm">
                    <AppLink class="button" href={secretManager.integrationTokensUrl}>Integration tokens</AppLink>
                </Empty>
            {:else}
                <Empty title="No secret manager source" description="This resource does not use a secret manager." iconName="keys" size="sm" />
            {/if}
        {:else if secretManager.canUpdate}
            <div class="application-settings-form flex w-full flex-col gap-4">
                <div class="flex items-end gap-2">
                    {#if secretManager.hasTokens && (!link?.unavailable || secretManager.canUseTeamCredentials)}
                        <Listbox id="integration_token_uuid" label={link?.unavailable ? 'Replace token' : 'Integration token'}
                            placeholder="Select a secret manager token" value={link && !link.unavailable ? link.tokenUuid : null}
                            options={secretManager.tokens} error={errors.integration_token_uuid} onchange={selectToken} />
                    {/if}
                    {#if link}
                        <ModalConfirmation title="Remove secret manager source?" isErrorButton buttonTitle="Remove"
                            actions={[removeSourceWarning]} confirmWithText={false} confirmWithPassword={false}
                            step1ButtonText="Remove source" onsubmit={removeSource} />
                    {/if}
                </div>

                {#if link && !link.unavailable}
                    {#if link.provider === 'doppler'}
                        {#if link.dopplerTokenType === 'service_account'}
                            <div class="grid gap-4 lg:grid-cols-2">
                                {@render setting('project', 'Project (required)', null, true)}
                                {@render setting('config', 'Config (required)', 'prd', true)}
                            </div>
                        {:else}
                            <p class="text-[12px] text-neutral-500 dark:text-fg-dim">Project and config are fixed by this service token.</p>
                        {/if}
                    {:else if link.provider === 'infisical'}
                        <div class="grid gap-4 lg:grid-cols-3">
                            {@render setting('project_id', 'Project ID', null, true)}
                            {@render setting('environment', 'Environment slug', 'prod', true)}
                            {@render setting('secret_path', 'Secret path', '/', false)}
                        </div>
                    {:else if link.provider === 'vault'}
                        <div class="grid gap-4 lg:grid-cols-2">
                            {@render setting('mount', 'KV v2 mount', 'secret', true)}
                            {@render setting('path', 'Secret path', 'my-app/production', true)}
                        </div>
                    {/if}

                    <div class="flex flex-col gap-3">
                        <div class="flex items-center gap-2">
                            <Button onclick={loadKeys} loading={busy === 'keys'}>{keysLoaded ? 'Reload keys' : 'Browse keys'}</Button>
                            {#if keysLoaded}
                                <Button onclick={importAll} loading={busy === 'import'} isHighlighted>Import all keys</Button>
                            {/if}
                        </div>

                        {#if keysLoaded}
                            {#if keys.length === 0}
                                <div class="text-[12px] text-neutral-500 dark:text-fg-dim">No secrets found at this source.</div>
                            {:else}
                                <Input label="Search keys" placeholder="Filter key names" bind:value={keySearch} />
                                <div class="divide-y divide-neutral-200 rounded-lg border border-neutral-200 dark:divide-white/[0.07] dark:border-white/[0.08]">
                                    {#each filteredKeys as key (key)}
                                        <div class="flex items-center justify-between gap-3 px-3 py-2">
                                            <div class="flex min-w-0 flex-col">
                                                <span class="font-mono text-[12px] text-black dark:text-fg">{key}</span>
                                                <span class="font-mono text-[11px] text-neutral-400 dark:text-fg-dim">{`{{vault.${key}}}`}</span>
                                            </div>
                                            {#if invalidKeys.includes(key)}
                                                <span class="shrink-0 text-[11px] text-neutral-500 dark:text-fg-dim">Not a valid variable name</span>
                                            {:else}
                                                <Button onclick={() => addReference(key)} loading={busy === `add-${key}`}>Add as variable</Button>
                                            {/if}
                                        </div>
                                    {:else}
                                        <div class="px-3 py-2 text-[12px] text-neutral-500 dark:text-fg-dim">No keys match the search.</div>
                                    {/each}
                                </div>
                                <p class="text-[11px] text-neutral-500 dark:text-fg-dim">
                                    Key names only — values stay in the secret manager. "Add as variable" creates
                                    <span class="font-mono">{'KEY={{vault.KEY}}'}</span>; you can also paste a reference
                                    into any variable value, including inside a longer string.
                                </p>
                            {/if}
                        {/if}
                    </div>
                {/if}
            </div>
        {:else if link && !link.unavailable}
            <div class="px-1 py-2 text-[13px] text-black dark:text-fg">
                {link.providerName}
                <span class="text-neutral-500 dark:text-fg-dim">{link.tokenName} &middot; {link.summary}</span>
            </div>
        {:else if !link}
            <Empty title="No secret manager source" description="This resource does not use a secret manager." iconName="keys" size="sm" />
        {/if}

        {#if (secretManager.otherSources ?? []).length > 0}
            <div class="mt-6 flex flex-col gap-2">
                <div class="text-[13px] font-medium text-black dark:text-fg">Named sources</div>
                <div class="divide-y divide-neutral-200 rounded-lg border border-neutral-200 dark:divide-white/[0.07] dark:border-white/[0.08]">
                    {#each secretManager.otherSources ?? [] as source (source.name)}
                        <div class="flex flex-wrap items-center justify-between gap-3 px-3 py-2">
                            <div class="flex min-w-0 flex-col">
                                <span class="font-mono text-[12px] text-black dark:text-fg">{source.name}</span>
                                <span class="text-[12px] text-neutral-500 dark:text-fg-dim">
                                    {#if source.unavailable}
                                        Unavailable in this environment
                                    {:else}
                                        {source.providerName} &middot; {source.tokenName}
                                    {/if}
                                </span>
                            </div>
                            <span class="font-mono text-[11px] text-neutral-400 dark:text-fg-dim">{source.reference}</span>
                        </div>
                    {/each}
                </div>
                <p class="text-[11px] text-neutral-500 dark:text-fg-dim">
                    Reference a key of a named source with <span class="font-mono">{'{{vault.<source>.KEY}}'}</span>.
                    Manage these sources in <span class="font-mono">coolify.json</span> or through the API.
                </p>
            </div>
        {/if}
    </SettingsSection>
</div>

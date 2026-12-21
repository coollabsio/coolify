<script lang="ts">
    // livewire/settings-oauth.blade.php (/settings/oauth and /settings/oauth/{provider}). Web\Settings\OauthController
    // saves the registration policy (saveRegistrationPolicy), turns a provider on or off (toggleProvider), and saves
    // the form (submit: all providers, or only the provider of the URL). Client secrets are not sent to the browser:
    // the form sends a secret only after the user typed in its field, and the server keeps the saved secret otherwise.
    import { router } from '@inertiajs/svelte';
    import type { Page } from '@inertiajs/core';
    import SettingsLayout from '@/components/settings/SettingsLayout.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import Input from '@/components/ui/Input.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { scrollToSettingsSection } from '../../../page-globals.js';

    type ProviderFields = {
        enabled: boolean;
        client_id: string | null;
        redirect_uri: string | null;
        tenant: string | null;
        base_url: string | null;
        custom_label: string | null;
        scopes: string | null;
        allow_registration: boolean;
        auto_join_root_team: boolean;
        require_email_verified: boolean;
        use_pkce: boolean;
        clock_skew_seconds: string | null;
    };
    type Provider = ProviderFields & {
        provider: string;
        label: string;
        hasSecret: boolean;
        defaultRedirectUri: string;
        iconUrl: string;
        toggleUrl: string;
    };
    type PageProps = { providers: Provider[]; resetProvider: string | null };

    let { providers, selectedProvider, disableRegistrationWhenOauthEnabled, urls, errors = {} }: {
        providers: Provider[];
        selectedProvider: string | null;
        disableRegistrationWhenOauthEnabled: boolean;
        urls: { save: string; registration: string };
        resetProvider: string | null;
        errors?: Record<string, string>;
    } = $props();

    const fieldKeys = ['enabled', 'client_id', 'redirect_uri', 'tenant', 'base_url', 'custom_label', 'scopes', 'allow_registration',
        'auto_join_root_team', 'require_email_verified', 'use_pkce', 'clock_skew_seconds'] as const;

    function fieldsOf(provider: Provider): ProviderFields {
        return Object.fromEntries(fieldKeys.map((key) => [key, provider[key]])) as ProviderFields;
    }

    function mapOf(list: Provider[]): Record<string, ProviderFields> {
        return Object.fromEntries(list.map((provider) => [provider.provider, fieldsOf(provider)]));
    }

    // The form (oauth_settings_map) and the values that the server last received (wire:dirty).
    // svelte-ignore state_referenced_locally
    let values = $state(mapOf(providers));
    // svelte-ignore state_referenced_locally
    let synced = $state(mapOf(providers));
    // svelte-ignore state_referenced_locally
    const blankSecrets = (): Record<string, string> => Object.fromEntries(providers.map(({ provider }) => [provider, '']));
    let secrets = $state(blankSecrets());
    // A secret is sent only after the user typed in its field.
    let touched = $state<Record<string, boolean>>({});
    let syncedSecrets = $state(blankSecrets());
    // svelte-ignore state_referenced_locally
    let disableRegistration = $state(disableRegistrationWhenOauthEnabled);
    let saving = $state(false);

    const isDirty = $derived(
        providers.some(({ provider }) => fieldKeys.some((key) => (values[provider]?.[key] ?? '') !== (synced[provider]?.[key] ?? ''))
            || (secrets[provider] ?? '') !== (syncedSecrets[provider] ?? '')),
    );
    const isDirtyField = (provider: string, key: keyof ProviderFields): boolean => (values[provider]?.[key] ?? '') !== (synced[provider]?.[key] ?? '');

    function payloadMap(only?: string): Record<string, Record<string, unknown>> {
        const map: Record<string, Record<string, unknown>> = {};
        for (const { provider } of providers) {
            if (only && provider !== only) {
                continue;
            }
            map[provider] = { ...values[provider] };
            if (touched[provider]) {
                map[provider].client_secret = secrets[provider] ?? '';
            }
        }

        return map;
    }

    function resetProviderFields(list: Provider[], which: string): void {
        for (const provider of list) {
            if (which !== '*' && provider.provider !== which) {
                continue;
            }
            values[provider.provider] = fieldsOf(provider);
            synced[provider.provider] = fieldsOf(provider);
            secrets[provider.provider] = '';
            syncedSecrets[provider.provider] = '';
            touched[provider.provider] = false;
        }
    }

    /** Each Livewire request sends the deferred fields, so afterwards nothing is dirty, also after a failed action. */
    function post(url: string, data: Record<string, unknown>): Promise<void> {
        const sentValues = $state.snapshot(values);
        const sentSecrets = { ...secrets };

        return new Promise((resolve) => {
            router.post(url, { ...data, selectedProvider } as never, {
                preserveScroll: true,
                preserveState: true,
                onSuccess: (page: Page) => {
                    const props = page.props as unknown as PageProps;
                    synced = sentValues;
                    syncedSecrets = sentSecrets;
                    if (props.resetProvider) {
                        resetProviderFields(props.providers, props.resetProvider);
                    }
                },
                // A response with field errors calls onError instead of onSuccess.
                onError: () => {
                    synced = sentValues;
                    syncedSecrets = sentSecrets;
                },
                onFinish: () => resolve(),
            });
        });
    }

    async function submit(event?: SubmitEvent): Promise<void> {
        event?.preventDefault();
        saving = true;
        await post(urls.save, {
            oauth_settings_map: payloadMap(selectedProvider ?? undefined),
            disable_registration_when_oauth_enabled: disableRegistration,
        });
        saving = false;
    }

    function saveRegistrationPolicy(checked: boolean): void {
        post(urls.registration, { disable_registration_when_oauth_enabled: checked });
    }

    let toggling = $state<string | null>(null);

    /** Enable checks the required fields of the section first, like the browser validation of the Livewire page. */
    async function toggleProvider(provider: Provider, event: MouseEvent): Promise<void> {
        if (!provider.enabled) {
            const section = (event.currentTarget as HTMLElement).closest('section');
            const invalidField = [...(section?.querySelectorAll<HTMLInputElement>('input[required]') ?? [])]
                .filter((field) => !(field.type === 'password' && provider.hasSecret && !touched[provider.provider]))
                .find((field) => !field.checkValidity());
            if (invalidField) {
                invalidField.reportValidity();
                return;
            }
        }
        toggling = provider.provider;
        await post(provider.toggleUrl, { oauth_settings_map: payloadMap(provider.provider) });
        toggling = null;
    }

    // The submenu: the provider of the URL hash, else the provider of the URL, else the first.
    const hashProvider = (): string => location.hash.slice(1).replace('-oauth-section', '');
    // svelte-ignore state_referenced_locally
    let activeProvider = $state(hashProvider() || (selectedProvider ?? providers[0]?.provider ?? ''));

    function openProvider(event: MouseEvent, provider: string): void {
        event.preventDefault();
        activeProvider = provider;
        history.replaceState(history.state, '', `#${provider}-oauth-section`);
        scrollToSettingsSection(`${provider}-oauth-section`);
    }

    const fieldError = (provider: string, key: string): string | undefined => errors[`oauth_settings_map.${provider}.${key}`];
    const maskStyle = (url: string): string =>
        `mask: url('${url}') center / contain no-repeat; -webkit-mask: url('${url}') center / contain no-repeat;`;
</script>

<svelte:window onhashchange={() => (activeProvider = hashProvider())} />

<SettingsLayout>
    {#snippet submenu()}
        <div>
            <nav aria-label="OAuth providers" class="grid gap-0.5 py-1">
                {#each providers as provider (provider.provider)}
                    <a href="#{provider.provider}-oauth-section"
                        class={['menu-item min-h-8! py-1! text-[12px]!', activeProvider === provider.provider && 'menu-item-active']}
                        onclick={(event) => openProvider(event, provider.provider)}>
                        <span class="menu-item-icon shrink-0">
                            <span class="block size-4 bg-current" style={maskStyle(provider.iconUrl)}></span>
                        </span>
                        <span class="menu-item-label">{provider.label}</span>
                    </a>
                {/each}
            </nav>
        </div>
    {/snippet}

    <form onsubmit={submit} novalidate class="application-settings-form flex w-full min-w-0 flex-col gap-6">
        <UnsavedBar dirty={isDirty} {saving} onsave={() => submit()} />

        <SettingsSection title="Registration"
            description="Control password registration when an OAuth provider is available.">
            <Checkbox id="disable_registration_when_oauth_enabled" bind:checked={disableRegistration}
                label="Disable password registration when OAuth is enabled"
                helper="OAuth providers can still create users when registration is enabled for that provider."
                onchange={saveRegistrationPolicy} />
        </SettingsSection>

        {#each providers as provider (provider.provider)}
            {@const name = provider.provider}
            {@const fields = values[name]}
            <SettingsSection id="{name}-oauth-section" class="scroll-mt-28" title={provider.label}>
                {#snippet actions()}
                    <div>
                        <Button type="button" isHighlighted={!provider.enabled} loading={toggling === name}
                            onclick={(event: MouseEvent) => toggleProvider(provider, event)}>
                            {provider.enabled ? 'Disable' : 'Enable'}
                        </Button>
                    </div>
                {/snippet}

                <div class="grid gap-4 lg:grid-cols-2">
                    <Input id="oauth_settings_map.{name}.redirect_uri" bind:value={fields.redirect_uri}
                        dirty={isDirtyField(name, 'redirect_uri')} error={fieldError(name, 'redirect_uri')}
                        placeholder={provider.defaultRedirectUri} label="Redirect URI" />
                    {#if name === 'oidc'}
                        <Input id="oauth_settings_map.{name}.base_url" bind:value={fields.base_url} label="Issuer URL" required
                            dirty={isDirtyField(name, 'base_url')} error={fieldError(name, 'base_url')}
                            helper="OpenID Provider issuer URL, for example https://example.okta.com. Coolify uses it to discover the authorization, token, userinfo, and JWKS endpoints. For Microsoft Entra ID, use https://login.microsoftonline.com/&lt;tenant ID&gt;/v2.0 and add the optional ID token claims email and xms_edov to the app registration." />
                    {/if}
                    <Input id="oauth_settings_map.{name}.client_id" bind:value={fields.client_id} label="Client ID" required
                        dirty={isDirtyField(name, 'client_id')} error={fieldError(name, 'client_id')} />
                    <Input id="oauth_settings_map.{name}.client_secret" type="password" label="Client secret"
                        autocomplete="new-password" required bind:value={secrets[name]}
                        oninput={() => (touched[name] = true)} dirty={(secrets[name] ?? '') !== (syncedSecrets[name] ?? '')}
                        error={fieldError(name, 'client_secret')}
                        placeholder={provider.hasSecret && !touched[name] ? '••••••••' : ''} />
                    {#if name === 'oidc'}
                        <Input id="oauth_settings_map.{name}.scopes" bind:value={fields.scopes} label="Scopes"
                            dirty={isDirtyField(name, 'scopes')} error={fieldError(name, 'scopes')}
                            helper="Must include openid. Common scopes are openid email profile groups." />
                        <Input id="oauth_settings_map.{name}.clock_skew_seconds" type="number" bind:value={fields.clock_skew_seconds}
                            dirty={isDirtyField(name, 'clock_skew_seconds')} error={fieldError(name, 'clock_skew_seconds')}
                            label="Clock skew (seconds)" />
                        <div class="lg:col-span-2">
                            <Input id="oauth_settings_map.{name}.custom_label" bind:value={fields.custom_label}
                                dirty={isDirtyField(name, 'custom_label')} error={fieldError(name, 'custom_label')}
                                label="Login button label" placeholder="Login with SSO" />
                        </div>
                    {/if}

                    {#if name === 'azure'}
                        <Input id="oauth_settings_map.{name}.tenant" bind:value={fields.tenant} label="Tenant" required
                            dirty={isDirtyField(name, 'tenant')} error={fieldError(name, 'tenant')} />
                    {/if}

                    {#if name === 'google'}
                        <Input id="oauth_settings_map.{name}.tenant" bind:value={fields.tenant}
                            dirty={isDirtyField(name, 'tenant')} error={fieldError(name, 'tenant')}
                            helper="Optional Google Workspace domain, for example example.com. Only accounts from this domain can sign in. Use * to allow any Workspace account but no personal Google accounts."
                            label="Hosted domain" />
                    {/if}

                    {#if ['authentik', 'clerk', 'zitadel', 'gitlab'].includes(name)}
                        <Input id="oauth_settings_map.{name}.base_url" bind:value={fields.base_url} label="Base URL"
                            dirty={isDirtyField(name, 'base_url')} error={fieldError(name, 'base_url')}
                            required={['authentik', 'clerk'].includes(name)} />
                    {/if}
                </div>

                <div class="mt-4 grid gap-3 lg:grid-cols-2">
                    <Checkbox id="oauth_settings_map.{name}.allow_registration" bind:checked={fields.allow_registration}
                        label="Allow user creation"
                        helper="Allow a successful login with this provider to create a user when registration is disabled in Advanced settings." />
                    {#if name === 'oidc'}
                        <Checkbox id="oauth_settings_map.{name}.use_pkce" bind:checked={fields.use_pkce} label="Use PKCE" />
                    {/if}
                    <Checkbox id="oauth_settings_map.{name}.require_email_verified" bind:checked={fields.require_email_verified}
                        label="Require verified email"
                        helper="Create a user only when the provider confirms the email address. Linking to an existing account also needs a verified email, except for the first sign-in of a user who signed in with OAuth before the upgrade and has no password." />
                    <Checkbox id="oauth_settings_map.{name}.auto_join_root_team" bind:checked={fields.auto_join_root_team}
                        label="Auto-join new users to Root team"
                        helper="Add newly-created OAuth users to the Root team as members without creating a personal team." />
                </div>
            </SettingsSection>
        {/each}
    </form>
</SettingsLayout>

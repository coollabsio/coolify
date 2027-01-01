<script lang="ts" module>
    /** AdvancedController::render(): the saved default theme, whether the user can change it, and the save URL. */
    export type InstanceCustomThemeProps = { code: string | null; canUpdate: boolean; url: string };
</script>

<script lang="ts">
    // livewire/settings/custom-theme.blade.php (Livewire\Settings\CustomTheme) with window.instanceThemeControls() of
    // layouts/base.blade.php as the state. Save theme posts the share code (null for the "Coolify" preset) to
    // AdvancedController::saveCustomTheme(), which answers with the saved code or the field error.
    import CustomThemeDialog, { type CustomThemeEditor } from '@/components/appearance/CustomThemeDialog.svelte';
    import Swatch, { type CustomTheme } from '@/components/appearance/Swatch.svelte';
    import Button from '@/components/ui/Button.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { submitJson } from '@/lib/http';

    let { code: savedCode, canUpdate, url }: InstanceCustomThemeProps = $props();

    // svelte-ignore state_referenced_locally
    let code = $state(savedCode);
    let error = $state<string | null>(null);

    type InstanceThemeControls = CustomThemeEditor & { customTheme: CustomTheme | null; openCustomDialog(): void };

    /** The `$wire.saveCustomTheme()` of the Blade page: the saved code, or undefined when the save failed. */
    async function saveCustomTheme(next: string | null): Promise<string | null | undefined> {
        const result = await submitJson<{ customTheme?: string | null }>(url, { code: next });
        error = result.errors.custom_theme ?? null;
        if (!result.ok) {
            return undefined;
        }
        code = result.body?.customTheme ?? null;
        return code;
    }

    let shareCodeInput = $state<HTMLInputElement>();
    const initial = (window as unknown as { instanceThemeControls: (wire: { saveCustomTheme: typeof saveCustomTheme }) => InstanceThemeControls })
        .instanceThemeControls({ saveCustomTheme });
    initial.$refs = {
        get shareCode() {
            return shareCodeInput;
        },
    };
    const c = $state(initial);
</script>

<SettingsSection id="default-theme-section" title="Default theme"
    description="The Custom theme for users who did not choose their own theme in Appearance.">
    <div class="flex flex-wrap items-center gap-4">
        {#if c.customTheme}
            <Swatch theme={c.customTheme} class="h-12 w-24 shrink-0" />
        {/if}
        <p class="min-w-0 flex-1 text-sm text-neutral-600 dark:text-fg-dim">
            {#if code}
                <span class="font-mono">{code}</span>
            {:else}
                No default theme. Users see the built-in Dark theme until they choose one.
            {/if}
        </p>
        {#if canUpdate}
            <Button type="button" onclick={() => c.openCustomDialog()}>Edit default theme</Button>
        {/if}
    </div>
    {#if error}
        <p class="mt-2 text-xs text-error">{error}</p>
    {/if}
</SettingsSection>

<CustomThemeDialog {c} bind:shareCodeInput description="The default colors of this instance. Select Coolify to remove the default theme." />

<script lang="ts">
    // components/environment-variable-warning.blade.php: the "Caution" callout when a buildtime variable has a value
    // that breaks builds (for example NODE_ENV=production skips devDependencies).
    //
    // Props: problematicVariables (types.ts ProblematicVariables), key, value, isBuildtime.
    import Callout from '@/components/ui/Callout.svelte';
    import type { ProblematicVariables } from './types';

    let { problematicVariables, key, value, isBuildtime }: {
        problematicVariables: ProblematicVariables;
        key: string;
        value: string | null;
        isBuildtime: boolean;
    } = $props();

    const config = $derived(isBuildtime && key && Object.hasOwn(problematicVariables, key) ? problematicVariables[key] : null);
    const show = $derived(!!config?.problematic_values?.some((item) => item.toLowerCase() === String(value).toLowerCase()));
</script>

{#if show && config}
    <Callout type="warning" title="Caution">
        <div class="text-sm">{config.issue}</div>
        <div class="text-sm">Recommendation: {config.recommendation}</div>
    </Callout>
{/if}

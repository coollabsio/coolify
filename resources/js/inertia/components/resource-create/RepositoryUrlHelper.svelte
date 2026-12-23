<script lang="ts" module>
    export type RepositoryUrlHelperProps = {
        labels: { examples: string; public: string; private: string; branch: string };
        examples: { url: string; branch: string }[];
    };
</script>

<script lang="ts">
    // components/repository-url-helper.blade.php: the examples of the Repository URL field.
    let { labels, examples }: RepositoryUrlHelperProps = $props();
</script>

<div class="flex flex-col gap-2">
    <div class="text-helper">{labels.examples}</div>
    <div class="grid grid-cols-[auto_1fr] items-baseline gap-x-3 gap-y-0.5">
        <span>{labels.public}</span><code class="font-mono text-[12px]">https://…</code>
        <span>{labels.private}</span><code class="font-mono text-[12px]">git@…</code>
    </div>
    <div>{labels.branch}</div>
    <ul class="flex flex-col gap-1.5">
        {#each examples as example (example.url)}
            <li class="flex flex-col items-start gap-0.5"><code class="font-mono text-[12px]">{#each example.url.replace(/^https:\/\//, '').split('/') as part, index (index)}{#if index > 0}/<wbr />{/if}<span class="whitespace-nowrap">{part}</span>{/each}</code><code
                    class="rounded bg-black/10 px-1 font-mono text-[11px] dark:bg-white/10">{example.branch}</code></li>
        {/each}
    </ul>
</div>

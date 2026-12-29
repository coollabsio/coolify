<script lang="ts">
    // livewire/activity-monitor.blade.php: the output of a remote process, polled each second until it exits.
    // `url` is the activity endpoint (null = waiting for the process to start).
    import Loading from '@/components/ui/Loading.svelte';
    import { requestJson } from '@/lib/http';

    let { url, header = null, fullHeight = false, onfinished }: { url: string | null; header?: string | null; fullHeight?: boolean; onfinished?: (exitCode: number) => void } = $props();

    let output = $state<string | null>(null);
    let exitCode = $state<number | null>(null);
    // A task that timed out or lost its worker fails without an exit code.
    let failure = $state<string | null>(null);
    let log = $state<HTMLElement>();
    let autoScroll = true;

    const activityStatus = $derived(output === null ? null : failure !== null ? 'failed' : exitCode === null ? 'running' : Number(exitCode) === 0 ? 'finished' : 'failed');

    $effect(() => {
        const activityUrl = url;
        output = null;
        exitCode = null;
        failure = null;
        autoScroll = true;
        if (!activityUrl) {
            return;
        }
        let stopped = false;
        let timer: ReturnType<typeof setTimeout> | undefined;
        const poll = async (quiet = false) => {
            const body = await requestJson<{ output: string; exitCode: number | null; error: string | null }>(activityUrl, { quiet });
            if (stopped) {
                return;
            }
            if (body) {
                output = body.output;
                exitCode = body.exitCode;
                failure = body.error;
                if (failure !== null) {
                    return;
                }
                if (body.exitCode !== null) {
                    onfinished?.(Number(body.exitCode));
                    return;
                }
            }
            timer = setTimeout(() => poll(true), 1000);
        };
        poll();
        return () => {
            stopped = true;
            clearTimeout(timer);
        };
    });

    // Scrolls to the end on new output while the user stays at the bottom.
    $effect(() => {
        void output;
        void failure;
        if (log && autoScroll) {
            const element = log;
            queueMicrotask(() => (element.scrollTop = element.scrollHeight));
        }
    });

    function onScroll(): void {
        if (log) {
            autoScroll = log.scrollTop + log.clientHeight >= log.scrollHeight - 5;
        }
    }
</script>

<div data-activity-status={activityStatus} class={fullHeight ? 'h-full flex flex-col overflow-hidden' : 'overflow-hidden'}>
    {#if output !== null}
        {#if header}
            <div class="flex gap-2 pb-2 flex-shrink-0">
                <h3>{header}</h3>
                {#if activityStatus === 'running'}
                    <Loading />
                {/if}
            </div>
        {/if}
        <div bind:this={log} onscroll={onScroll}
            class={[
                'activity-monitor-log flex flex-col w-full min-w-0 max-w-full px-4 py-2 overflow-y-auto bg-white border border-solid rounded-sm dark:text-white dark:bg-coolgray-100 scrollbar border-neutral-300 dark:border-coolgray-300',
                fullHeight ? 'flex-1 min-h-0' : 'max-h-96',
            ]}>
            <pre class="font-logs min-w-0 max-w-full whitespace-pre-wrap wrap-anywhere">{output}</pre>
            {#if failure !== null}
                <div class="font-logs text-error">{failure}</div>
            {/if}
        </div>
    {:else if !header}
        <div class="flex justify-start">
            <Loading text="Waiting for the process to start..." />
        </div>
    {/if}
</div>

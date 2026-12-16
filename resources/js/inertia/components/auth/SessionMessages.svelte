<script lang="ts">
    // The session status and the validation errors at the top of the auth views:
    // session('status'), session('error') (login only), and $errors->all().
    import AuthAlert from './AuthAlert.svelte';

    let { status = null, error = null, errorMessages = [] }: {
        status?: string | null;
        error?: string | null;
        errorMessages?: string[];
    } = $props();
</script>

{#if status}
    <AuthAlert type="success">{status}</AuthAlert>
{/if}

{#if error}
    <AuthAlert type="error">{error}</AuthAlert>
{/if}

{#if errorMessages.length > 0}
    <AuthAlert type="error">
        <div class="flex flex-col gap-1">
            {#each errorMessages as message, index (index)}
                <p>{message}</p>
            {/each}
        </div>
    </AuthAlert>
{/if}

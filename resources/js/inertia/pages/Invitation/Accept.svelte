<script module lang="ts">
    export { default as layout } from '@/layouts/GuestLayout.svelte';
</script>

<script lang="ts">
    // invitation/accept.blade.php (Controller::invitationPage). The form posts natively to formAction, like the Blade view.
    import AuthAlert from '@/components/auth/AuthAlert.svelte';
    import AuthShell from '@/components/auth/AuthShell.svelte';
    import Guidance from '@/components/auth/Guidance.svelte';
    import Button from '@/components/ui/Button.svelte';
    import CsrfField from '@/components/ui/CsrfField.svelte';

    let { teamName, role, alreadyMember, formAction, token }: {
        teamName: string;
        role: string;
        alreadyMember: boolean;
        formAction: string;
        token: string | null;
    } = $props();
</script>

<AuthShell title="Coolify" description="Review your invitation to join a team.">
    <div class="flex flex-col gap-4">
        <Guidance icon="teams">
            <p>You have been invited to collaborate on Coolify.</p>
        </Guidance>

        <dl class="divide-y divide-neutral-200 rounded-lg border border-neutral-200 text-sm dark:divide-white/10 dark:border-white/10">
            <div class="flex items-center justify-between gap-4 px-3 py-2.5">
                <dt class="text-neutral-500 dark:text-fg-dim">Team</dt>
                <dd class="min-w-0 truncate font-medium text-neutral-900 dark:text-white">{teamName}</dd>
            </div>
            <div class="flex items-center justify-between gap-4 px-3 py-2.5">
                <dt class="text-neutral-500 dark:text-fg-dim">Role</dt>
                <dd class="font-medium text-neutral-900 dark:text-white">{role}</dd>
            </div>
        </dl>

        {#if alreadyMember}
            <AuthAlert type="warning">You are already a member of this team. Dismiss the invitation to continue.</AuthAlert>
        {/if}

        <form method="POST" action={formAction}>
            <CsrfField />
            {#if token}
                <input type="hidden" name="token" value={token}>
            {/if}
            <Button class="w-full justify-center" type="submit" isHighlighted>
                {alreadyMember ? 'Dismiss invitation' : 'Accept invitation'}
            </Button>
        </form>
    </div>
</AuthShell>

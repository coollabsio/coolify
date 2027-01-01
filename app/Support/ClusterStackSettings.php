<?php

namespace App\Support;

use App\Actions\Node\DeleteNodeVolumeData;
use App\Actions\Node\QueueNodeWorkloadLifecycle;
use App\Actions\Node\RenameNodeStackDnsLabel;
use App\Actions\Node\SyncNodeStackCompose;
use App\Actions\Node\UpdateNodeWorkloadSettings;
use App\Enums\NodeWorkloadAction;
use App\Models\NodeStack;
use App\Models\NodeVolume;
use App\Models\User;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use RuntimeException;

/**
 * The actions of the cluster stack pages, for both UIs: Livewire Project\ClusterStack\Show and the
 * Web\Resource\Sections\ClusterStack*Section classes (Svelte). ClusterLifecycle has the heading actions.
 *
 * Each action authorizes the user and answers the text of the success toast, which is HTML with escaped dynamic
 * text. It throws a ValidationException with the names of the form fields, or an exception whose message the caller
 * shows as an error toast.
 */
final class ClusterStackSettings
{
    /**
     * Restarts one service of the stack, from the Compose resources table.
     *
     * @throws RuntimeException
     */
    public static function restartService(NodeStack $stack, string $workloadUuid, User $user): string
    {
        Gate::forUser($user)->authorize('deploy', $stack);
        $workload = $stack->workloads()->where('uuid', $workloadUuid)->firstOrFail();
        $result = QueueNodeWorkloadLifecycle::run($workload, NodeWorkloadAction::RESTART, $user);
        if ($result['operations'] === []) {
            throw new RuntimeException(implode(' ', $result['failures']) ?: 'No server accepted the restart.');
        }

        return 'Restart of '.e($workload->stack_service).' queued.';
    }

    /**
     * @return ?string Null when the name did not change.
     *
     * @throws ValidationException
     */
    public static function saveName(NodeStack $stack, ?string $name, User $user): ?string
    {
        Gate::forUser($user)->authorize('update', $stack);
        Validator::make(['name' => $name], ['name' => ['required', 'string', 'min:1', 'max:255']])->validate();
        if (trim($name) === $stack->name) {
            return null;
        }
        $stack->update(['name' => trim($name)]);

        return 'Stack saved.';
    }

    /**
     * Changes the DNS label of the stack. The new service addresses work right away; the services
     * reach each other by their bare names again after a redeploy, which sets the new search domain.
     *
     * @throws ValidationException
     */
    public static function saveDnsLabel(NodeStack $stack, string $label, User $user): string
    {
        Gate::forUser($user)->authorize('update', $stack);
        $changed = RenameNodeStackDnsLabel::run($stack, $label, $user, 'dnsLabel');
        $stack->refresh();

        return $changed
            ? 'Stack DNS label updated. Redeploy the stack so its services reach each other by their names again.'
            : 'The stack DNS label did not change.';
    }

    /**
     * Saves the Git options of a Git stack, like the v4 Advanced > Git settings.
     *
     * @param  array<string, bool>  $options  See UpdateNodeWorkloadSettings::gitOptions().
     */
    public static function saveGitOptions(NodeStack $stack, array $options, User $user): string
    {
        Gate::forUser($user)->authorize('update', $stack);
        UpdateNodeWorkloadSettings::make()->gitOptions($stack, $options);

        return 'Git settings saved. The next deploy uses them.';
    }

    /** Saves the automatic failover setting of the stack (decision 0039). */
    public static function saveFailover(NodeStack $stack, bool $enabled, User $user): string
    {
        Gate::forUser($user)->authorize('update', $stack);
        UpdateNodeWorkloadSettings::make()->failover($stack, $enabled);

        return 'Failover setting saved.';
    }

    /**
     * Saves a new Compose file of a stack without Git (decision 0029); the next deploy applies it.
     *
     * @throws ValidationException|RuntimeException
     */
    public static function saveCompose(NodeStack $stack, ?string $compose, User $user): string
    {
        Gate::forUser($user)->authorize('update', $stack);
        Validator::make(['composeRaw' => $compose], ['composeRaw' => ['required', 'string', 'max:262144']])->validate();
        $changes = SyncNodeStackCompose::make()->edit($stack, $compose, $user);
        $stack->refresh();

        return $changes === null ? 'The Compose file did not change.' : 'Compose file saved. Deploy the stack to apply it.';
    }

    /**
     * Deletes a shared volume that no service of the stack mounts anymore (decision 0024).
     *
     * @throws RuntimeException
     */
    public static function deleteVolume(NodeStack $stack, string $volumeUuid, User $user): string
    {
        Gate::forUser($user)->authorize('delete', $stack);
        $volume = NodeVolume::query()
            ->where('node_stack_id', $stack->id)
            ->where('team_id', $stack->team_id)
            ->where('uuid', $volumeUuid)
            ->firstOrFail();
        DeleteNodeVolumeData::run($volume);

        return 'Volume deleted.';
    }
}

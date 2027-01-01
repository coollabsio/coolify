<?php

namespace App\Support;

use App\Models\NodeStack;
use App\Models\NodeWorkload;
use Illuminate\Http\Request;

/**
 * The Git options of a cluster application or a Git stack (decision 0033) in the Svelte UI:
 * components/cluster-git-options/ClusterGitOptions.svelte, the version of
 * livewire/project/shared/partials/cluster-git-options.blade.php. UpdateNodeWorkloadSettings::gitOptions() saves them.
 */
final class ClusterGitOptions
{
    /** The fields of the form and the attributes of the model. */
    private const FIELDS = [
        'isGitSubmodulesEnabled' => 'is_git_submodules_enabled',
        'isGitLfsEnabled' => 'is_git_lfs_enabled',
        'isGitShallowCloneEnabled' => 'is_git_shallow_clone_enabled',
    ];

    /**
     * @return array{isGitSubmodulesEnabled: bool, isGitLfsEnabled: bool, isGitShallowCloneEnabled: bool}
     */
    public static function form(NodeWorkload|NodeStack $resource): array
    {
        return array_map(fn (string $attribute): bool => (bool) $resource->{$attribute}, self::FIELDS);
    }

    /**
     * The input of UpdateNodeWorkloadSettings::gitOptions() from a request with the fields of the form.
     *
     * @return array<string, bool>
     */
    public static function fromRequest(Request $request): array
    {
        $input = $request->validate(array_map(fn (): array => ['required', 'boolean'], self::FIELDS));

        return collect(self::FIELDS)->mapWithKeys(fn (string $attribute, string $field): array => [$attribute => (bool) $input[$field]])->all();
    }
}

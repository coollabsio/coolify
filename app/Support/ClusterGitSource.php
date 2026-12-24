<?php

namespace App\Support;

use App\Actions\Node\Build\CreateClusterGitWorkload;
use App\Actions\Node\UpdateNodeWorkloadSettings;
use App\Enums\NodeGitSourceKind;
use App\Models\NodeWorkload;
use App\Models\User;
use Illuminate\Support\Facades\Gate;
use Illuminate\Validation\ValidationException;

/**
 * The form of the Git Source page of a cluster application, for both UIs: Livewire Project\ClusterApplication\GitSource
 * and Sections\ClusterGitSourceSection (Svelte).
 */
final class ClusterGitSource
{
    /** The form field with the selected source of each kind. */
    public const SOURCE_ID_FIELDS = [
        'github-app' => 'githubAppId',
        'gitlab-app' => 'gitlabAppId',
        'gitea-app' => 'giteaAppId',
        'deploy-key' => 'privateKeyId',
    ];

    public const SAVED_MESSAGE = 'Git source saved. Deploy to build it.';

    /**
     * @return array{gitRepository: string, gitBranch: string, gitCommitSha: string, sourceKind: string, githubAppId: ?int, gitlabAppId: ?int, giteaAppId: ?int, privateKeyId: ?int}
     *                                                                                                                                                                               `sourceKind` is `public` or a NodeGitSourceKind value.
     */
    public static function form(NodeWorkload $workload): array
    {
        return [
            'gitRepository' => (string) $workload->git_repository,
            'gitBranch' => (string) $workload->git_branch,
            'gitCommitSha' => (string) $workload->git_commit_sha,
            'sourceKind' => NodeGitSourceKind::of($workload)?->value ?? 'public',
            ...collect(NodeGitSourceKind::cases())
                ->mapWithKeys(fn (NodeGitSourceKind $kind): array => [self::SOURCE_ID_FIELDS[$kind->value] => $workload->{$kind->column()}])
                ->all(),
        ];
    }

    /**
     * Saves the form. The caller authorizes `update`. UpdateNodeWorkloadSettings checks the team credential.
     *
     * @param  array<string, mixed>  $form  The fields of form().
     *
     * @throws ValidationException with the names of the form fields.
     */
    public static function save(NodeWorkload $workload, array $form, User $user): void
    {
        $sourceKind = (string) ($form['sourceKind'] ?? 'public');
        $kind = NodeGitSourceKind::tryFrom($sourceKind);
        if ($kind === null && $sourceKind !== 'public') {
            throw ValidationException::withMessages(['sourceKind' => 'Choose a source.']);
        }
        try {
            UpdateNodeWorkloadSettings::make()->gitSource($workload, [
                'git_repository' => $form['gitRepository'] ?? '',
                'git_branch' => $form['gitBranch'] ?? '',
                'git_commit_sha' => $form['gitCommitSha'] ?? '',
                'source_kind' => $kind?->value,
                'source_id' => $kind === null ? null : ($form[self::SOURCE_ID_FIELDS[$kind->value]] ?? null),
            ], $user);
        } catch (ValidationException $exception) {
            $fields = [
                'git_repository' => 'gitRepository',
                'git_branch' => 'gitBranch',
                'git_commit_sha' => 'gitCommitSha',
                'source_kind' => 'sourceKind',
                'source_id' => self::SOURCE_ID_FIELDS[$sourceKind] ?? 'sourceKind',
            ];

            throw ValidationException::withMessages(collect($exception->errors())
                ->mapWithKeys(fn (array $messages, string $key): array => [$fields[$key] ?? $key => $messages[0]])
                ->all());
        }
    }

    /**
     * The sources of each kind of the workload's team. A user without `useTeamCredentials` sees
     * only the credential that the application uses now, like the v4 Source page.
     *
     * @return array<string, list<array{value: int, label: string}>>
     */
    public static function sourceOptions(NodeWorkload $workload): array
    {
        $teamId = (int) $workload->team_id;
        $mayUseTeamCredentials = Gate::allows('useTeamCredentials', $workload);
        $options = [];
        foreach (NodeGitSourceKind::cases() as $kind) {
            $options[$kind->value] = $kind->query($teamId)
                ->when(! $mayUseTeamCredentials, fn ($query) => $query->whereKey($workload->{$kind->column()} ?? -1))
                ->orderBy('name')
                ->get()
                // A cluster build reads a token source over https://, so an http:// source is left out unless it is the current one.
                ->filter(fn ($source): bool => ! $kind->usesToken()
                    || CreateClusterGitWorkload::sourceUsesHttps($source)
                    || $source->id === $workload->{$kind->column()})
                ->map(fn ($source): array => ['value' => $source->id, 'label' => $source->name])
                ->values()
                ->all();
        }

        return $options;
    }
}

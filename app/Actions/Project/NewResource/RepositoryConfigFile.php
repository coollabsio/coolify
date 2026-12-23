<?php

namespace App\Actions\Project\NewResource;

use App\Jobs\PlanEnvironmentConfigJob;
use App\Models\Application;
use App\Models\Environment;
use App\Models\EnvironmentConfigLink;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\PrivateKey;
use App\Models\User;
use App\Policies\ResourceCreatePolicy;
use App\Services\ProjectConfig\ConfigLinkPreview;
use App\Services\ProjectConfig\ConfigLinks;
use App\Services\ProjectConfig\ConfigTemplate;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Validation\ValidationException;

/**
 * coolify.json that Smart Scan found in a repository of the "New resource" page: the plan of the file for the
 * environment, the resources created one time from it ('template'), or the environment linked to it ('file').
 * App\Traits\HasRepositoryDetection (Livewire) and Web\Project\ResourceCreateController (Svelte) use this class.
 * The caller finds the environment in the session team; the destination is the ?destination= of the page.
 */
final class RepositoryConfigFile
{
    /** How to create the resources: from the file one time, managed by the file, or without the file. */
    public const SOURCES = ['template', 'file', 'manual'];

    /**
     * Repository, branch, and git source of the unsaved application of the form, in the shape of a link request.
     *
     * @return array{repository: string, branch: string, file_path: string, source_type: string, source_uuid: ?string}
     */
    public static function linkData(Application $application, ?string $baseDirectory, ?string $configFile): array
    {
        $source = $application->getRelation('source');
        [$type, $uuid] = match (true) {
            $application->private_key_id !== null => ['deploy_key', PrivateKey::query()->find($application->private_key_id)?->uuid],
            $source instanceof GitlabApp => ['gitlab_app', $source->uuid],
            $source instanceof GiteaApp => ['gitea_app', $source->uuid],
            $source instanceof GithubApp && (int) $source->id !== 0 => ['github_app', $source->uuid],
            default => ['public', null],
        };
        $directory = trim((string) ($baseDirectory ?? '/'), '/');

        return [
            'repository' => (string) $application->git_repository,
            'branch' => (string) $application->git_branch,
            'file_path' => ltrim(($directory === '' ? '' : $directory.'/').($configFile ?? 'coolify.json'), '/'),
            'source_type' => $type,
            'source_uuid' => $uuid,
        ];
    }

    /**
     * A template needs only the right to create resources. A link needs a team admin.
     */
    public static function canCreate(User $user, Environment $environment, string $configSource): bool
    {
        if ($configSource !== 'template') {
            return self::canLink($user, $environment);
        }

        return app(ResourceCreatePolicy::class)->createAny($user, $environment);
    }

    public static function canLink(User $user, Environment $environment): bool
    {
        return $user->isAdminOfTeam((int) $environment->project->team_id);
    }

    /**
     * Reads the file and plans it for the environment. Nothing is saved.
     *
     * @param  array{repository: string, branch: string, file_path: string, source_type: string, source_uuid: ?string}  $data
     * @return array{plan: ?array, error: ?string}
     */
    public static function plan(User $user, Environment $environment, ?string $destinationUuid, array $data, string $configSource): array
    {
        $link = self::unsavedLink($user, $environment, $destinationUuid, $data);
        $result = $configSource === 'template'
            ? app(ConfigTemplate::class)->plan($link, $user)
            : app(ConfigLinkPreview::class)->plan($link, $user);

        return [
            'plan' => $result['plan'] === null ? null
                : $result['plan'] + ['link' => ['repository' => $data['repository'], 'branch' => $data['branch'], 'file_path' => $data['file_path']]],
            'error' => $result['error'],
        ];
    }

    /**
     * The message of an exception of plan(), safe to show.
     */
    public static function planErrorMessage(\Throwable $e): string
    {
        return $e instanceof \RuntimeException || $e instanceof AuthorizationException || $e instanceof ValidationException
            ? $e->getMessage()
            : 'Coolify could not read coolify.json.';
    }

    /**
     * Creates the resources from the file one time, at the commit of the plan that the user saw.
     *
     * @param  array{repository: string, branch: string, file_path: string, source_type: string, source_uuid: ?string}  $data
     * @return list<Model>
     */
    public static function createFromTemplate(User $user, Environment $environment, ?string $destinationUuid, array $data, ?string $commit): array
    {
        return app(ConfigTemplate::class)->create(self::unsavedLink($user, $environment, $destinationUuid, $data), $user, $commit);
    }

    /**
     * The route after createFromTemplate(): the one new application, else the resources of the environment.
     *
     * @param  list<Model>  $created
     * @return array{0: string, 1: array<string, string>}
     */
    public static function createdRoute(Environment $environment, array $created): array
    {
        $parameters = ['project_uuid' => $environment->project->uuid, 'environment_uuid' => $environment->uuid];
        if (count($created) === 1 && $created[0] instanceof Application) {
            return ['project.application.configuration', $parameters + ['application_uuid' => $created[0]->uuid]];
        }

        return ['project.resource.index', $parameters];
    }

    /**
     * Links the environment to the file on the branch and plans it. Only a team admin can do this.
     *
     * @param  array{repository: string, branch: string, file_path: string, source_type: string, source_uuid: ?string}  $data
     */
    public static function link(User $user, Environment $environment, ?string $destinationUuid, array $data): EnvironmentConfigLink
    {
        $teamId = (int) $environment->project->team_id;
        abort_unless($user->isAdminOfTeam($teamId), 403, 'Only a team admin can link coolify.json.');
        $destination = find_resource_destination_for_current_team($destinationUuid)
            ?? throw new \RuntimeException('Destination not found.');

        $link = app(ConfigLinks::class)->create($user, $teamId, $data + [
            'project' => $environment->project->name,
            'environment' => $environment->name,
            'mode' => EnvironmentConfigLink::MODE_GIT,
            'server_uuid' => $destination->server->uuid,
            'destination_uuid' => $destination->uuid,
        ]);
        PlanEnvironmentConfigJob::dispatch($link, 'link');

        return $link;
    }

    /**
     * A link that is not saved, to read and plan the file of the form.
     *
     * @param  array{repository: string, branch: string, file_path: string, source_type: string, source_uuid: ?string}  $data
     */
    private static function unsavedLink(User $user, Environment $environment, ?string $destinationUuid, array $data): EnvironmentConfigLink
    {
        $destination = find_resource_destination_for_current_team($destinationUuid)
            ?? throw new \RuntimeException('Destination not found.');

        return app(ConfigLinks::class)->unsavedGitLink($user, $environment, $data + [
            'server_uuid' => $destination->server->uuid,
            'destination_uuid' => $destination->uuid,
        ]);
    }
}

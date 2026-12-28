<?php

namespace App\Services\ProjectConfig;

use App\Enums\ConfigRevisionStatus;
use App\Http\Controllers\Api\ProjectConfigController;
use App\Models\Environment;
use App\Models\EnvironmentConfigLink;
use App\Models\EnvironmentConfigRevision;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\User;
use App\Rules\ValidGitBranch;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;

/**
 * The "Config as code" page of an environment (the coolify.json link, its revisions, plans, and actions). The Livewire
 * page (Livewire\Project\EnvironmentConfiguration) and its Svelte version (Web\Project\EnvironmentConfigurationController)
 * use it. The callers authorize: `viewConfiguration` on the environment for the page, a team admin of the environment's team for the
 * link actions, `update` for a retry, and `delete` for an approval.
 */
final class EnvironmentConfigurationPage
{
    /**
     * The URL of the page, or null for a user who cannot open it.
     */
    public static function url(Environment $environment, bool $absolute = true): ?string
    {
        return Gate::allows('viewConfiguration', $environment)
            ? route('project.environment.configuration', ['project_uuid' => $environment->project->uuid, 'environment_uuid' => $environment->uuid], $absolute)
            : null;
    }

    public static function link(Environment $environment): ?EnvironmentConfigLink
    {
        return EnvironmentConfigLink::query()->where('environment_id', $environment->id)->first();
    }

    /**
     * A revision of the link of the environment, else 404.
     */
    public static function revision(Environment $environment, string $uuid): EnvironmentConfigRevision
    {
        $link = self::link($environment) ?? abort(404);

        return $link->revisions()->where('uuid', $uuid)->firstOrFail();
    }

    /**
     * What the page shows.
     *
     * @return array{link: ?EnvironmentConfigLink, status: ?array<string, mixed>, revisions: Collection<int, EnvironmentConfigRevision>, waiting: ?EnvironmentConfigRevision, latest: ?EnvironmentConfigRevision, isTeamAdmin: bool, canApprove: bool, webhook: ?array{webhook_secret: ?string, webhook_urls: array<string, string>}, connectServers: list<array{uuid: string, server_uuid: string, name: string}>, connectSources: array<string, list<array{uuid: string, name: string}>>}
     */
    public static function state(Environment $environment, User $user): array
    {
        $link = self::link($environment);
        $revisions = $link?->revisions()->latest('id')->limit(20)->get() ?? collect();
        $teamId = (int) $environment->project->team_id;
        $isTeamAdmin = $user->isAdminOfTeam($teamId);

        return [
            'link' => $link,
            'status' => $link ? ConfigSyncStatus::forLink($link) : null,
            'revisions' => $revisions,
            'waiting' => $revisions->firstWhere('status', ConfigRevisionStatus::WaitingApproval),
            'latest' => $revisions->first(fn ($revision) => ! in_array($revision->status, [ConfigRevisionStatus::Skipped, ConfigRevisionStatus::Superseded], true)),
            'isTeamAdmin' => $isTeamAdmin,
            'canApprove' => $user->can('delete', $environment),
            'webhook' => $link?->isGit() && $isTeamAdmin ? ProjectConfigController::webhookDetails($link) : null,
            'connectServers' => $isTeamAdmin ? self::connectServers($teamId) : [],
            'connectSources' => $isTeamAdmin && ! $link ? self::connectSources($teamId) : [],
        ];
    }

    /**
     * Whether the page refreshes itself: while a sync applies, or for five minutes after a link that waits for its
     * first file was created.
     *
     * @param  array<string, mixed>|null  $status  ConfigSyncStatus::forLink()
     */
    public static function polls(?EnvironmentConfigLink $link, ?array $status): bool
    {
        $state = $status['state'] ?? null;

        return $link !== null && ($state === 'applying' || ($state === 'waiting_first' && $link->created_at?->gt(now()->subMinutes(5))));
    }

    /**
     * The validated data of the "Connect repository" form for ConfigLinks::create().
     *
     * @param  array{source_type: ?string, source_uuid: ?string, repository: ?string, branch: ?string, file_path: ?string, destination_uuid: ?string}  $input
     * @return array{project: string, environment: string, mode: string, repository: string, branch: string, file_path: string, source_type: string, source_uuid: ?string, server_uuid: string, destination_uuid: string}
     *
     * @throws ValidationException
     */
    public static function connectData(Environment $environment, array $input): array
    {
        $sourceType = (string) ($input['source_type'] ?? '');
        $data = Validator::make([
            'repository' => trim((string) ($input['repository'] ?? '')),
            'branch' => trim((string) ($input['branch'] ?? '')),
            'file_path' => ltrim(trim((string) ($input['file_path'] ?? '')), '/') ?: 'coolify.json',
            'source_type' => $sourceType,
            'source_uuid' => $sourceType === 'public' ? null : ($input['source_uuid'] ?? null),
            'destination_uuid' => $input['destination_uuid'] ?? null,
        ], [
            'repository' => 'required|string|max:500',
            'branch' => ['required', 'string', new ValidGitBranch],
            'file_path' => ['required', 'string', 'max:255', 'regex:#^[A-Za-z0-9._/-]+\z#', 'not_regex:#(^|/)\.\.(/|\z)#'],
            'source_type' => 'required|in:public,github_app,gitlab_app,gitea_app,deploy_key',
            'source_uuid' => 'required_unless:source_type,public|nullable|string',
            'destination_uuid' => 'required|string',
        ])->validate();
        $destination = collect(self::connectServers((int) $environment->project->team_id))->firstWhere('uuid', $data['destination_uuid'])
            ?? throw ValidationException::withMessages(['destination_uuid' => ['Use a server of this team that you can place resources on.']]);

        return $data + [
            'server_uuid' => $destination['server_uuid'],
            'project' => $environment->project->name,
            'environment' => $environment->name,
            'mode' => EnvironmentConfigLink::MODE_GIT,
        ];
    }

    /**
     * The plan of the file that the "Connect repository" form names, without saving the link.
     *
     * @param  array<string, mixed>  $data  connectData()
     * @return array{plan: ?array<string, mixed>, error: ?string}
     */
    public static function previewConnect(Environment $environment, User $user, array $data): array
    {
        $teamId = (int) $environment->project->team_id;
        $link = new EnvironmentConfigLink(['environment_id' => $environment->id, 'mode' => EnvironmentConfigLink::MODE_GIT]);
        $link->forceFill(app(ConfigLinks::class)->gitAttributes($user, $teamId, $data));
        $link->setRelation('environment', $environment);

        return app(ConfigLinkPreview::class)->plan($link, $user);
    }

    /**
     * The server and destination of the "Change server" form for ConfigLinks::previewServerChange() and changeServer().
     *
     * @param  string  $errorKey  the field that the validation error names
     * @return array{server_uuid: string, destination_uuid: string}
     *
     * @throws ValidationException
     */
    public static function serverData(Environment $environment, ?string $destinationUuid, string $errorKey = 'destination_uuid'): array
    {
        $destination = collect(self::connectServers((int) $environment->project->team_id))->firstWhere('uuid', $destinationUuid)
            ?? throw ValidationException::withMessages([$errorKey => ['Choose a server.']]);

        return ['server_uuid' => $destination['server_uuid'], 'destination_uuid' => $destination['uuid']];
    }

    /**
     * Approves a plan that waits for approval. Only removed resources can have their data deleted.
     *
     * @param  list<string>  $deleteData  keys of removed resources whose data the approval deletes
     * @return string|null the error, or null when the plan was approved
     */
    public static function approve(EnvironmentConfigRevision $revision, User $user, array $deleteData): ?string
    {
        if ($revision->status !== ConfigRevisionStatus::WaitingApproval) {
            return 'This plan does not wait for approval.';
        }
        $removed = collect($revision->plan['changes'] ?? [])->where('kind', 'remove')->pluck('key')->all();
        if (app(ConfigLinks::class)->approve($revision, $user, array_values(array_intersect($deleteData, $removed))) === null) {
            return 'This plan does not wait for approval.';
        }

        return null;
    }

    /**
     * The coolify.json file with the current settings of the environment. Commands and Compose files can hold
     * credentials, so only a team admin downloads it.
     */
    public static function exportFile(Environment $environment): string
    {
        return json_encode(app(ConfigExporter::class)->export($environment), JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n";
    }

    /**
     * One entry per destination. The label is the server name, with the network when the server has more than one.
     *
     * @return list<array{uuid: string, server_uuid: string, name: string}>
     */
    public static function connectServers(int $teamId): array
    {
        return Server::query()->where('team_id', $teamId)->orderBy('name')->get()
            ->filter(fn (Server $server) => ! $server->isTransferredAway() && Gate::allows('placeResource', $server))
            ->flatMap(function (Server $server) {
                $destinations = $server->destinations();

                return $destinations->map(fn ($destination) => [
                    'uuid' => $destination->uuid,
                    'server_uuid' => $server->uuid,
                    'name' => $destinations->count() > 1 ? "{$server->name} ({$destination->network})" : $server->name,
                ]);
            })
            ->values()->all();
    }

    /**
     * @return array<string, list<array{uuid: string, name: string}>>
     */
    public static function connectSources(int $teamId): array
    {
        $teamScope = fn ($query) => $query->where(fn ($inner) => $inner->where('team_id', $teamId)->orWhere('is_system_wide', true));

        return [
            'github_app' => GithubApp::query()->where('is_public', false)->tap($teamScope)->orderBy('name')->get(['uuid', 'name'])->toArray(),
            'gitlab_app' => GitlabApp::query()->where('is_public', false)->whereNotNull('access_token')->tap($teamScope)->orderBy('name')->get(['uuid', 'name'])->toArray(),
            'gitea_app' => GiteaApp::query()->tap($teamScope)->orderBy('name')->get(['uuid', 'name'])->toArray(),
            'deploy_key' => PrivateKey::query()->where('team_id', $teamId)->orderBy('name')->get(['uuid', 'name'])->toArray(),
        ];
    }
}

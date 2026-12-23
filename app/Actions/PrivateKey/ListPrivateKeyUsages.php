<?php

namespace App\Actions\PrivateKey;

use App\Models\Application;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\PrivateKey;
use App\Models\Server;
use Illuminate\Support\Collection;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The "Used by" list of the private key editor (Livewire\Security\PrivateKey\Show, Web\Security\PrivateKeyController):
 * what of the key's team uses the key, a count per type, and the first rows that match the search, with a link.
 */
class ListPrivateKeyUsages
{
    use AsAction;

    /** Rows shown in the "Used by" list. The counts always cover everything. */
    public const LIMIT = 20;

    /**
     * @return array{counts: array<string, int>, matches: int, rows: Collection<int, array{type: string, name: string, url: ?string}>}
     */
    public function handle(PrivateKey $privateKey, string $search = ''): array
    {
        $keyId = $privateKey->id;
        $teamId = $privateKey->team_id;

        $types = [
            'Server' => [
                Server::where('team_id', $teamId)->where('private_key_id', $keyId),
                fn (Server $server) => route('server.show', ['server_uuid' => $server->uuid]),
            ],
            'Application' => [
                Application::where('private_key_id', $keyId)
                    ->whereHas('environment.project', fn ($query) => $query->where('team_id', $teamId))
                    ->with('environment.project'),
                fn (Application $application) => $application->link(),
            ],
            'GitHub App' => [
                GithubApp::where('team_id', $teamId)->where('private_key_id', $keyId),
                fn (GithubApp $app) => route('source.github.show', ['github_app_uuid' => $app->uuid]),
            ],
            'GitLab App' => [
                GitlabApp::where('team_id', $teamId)->where('private_key_id', $keyId),
                fn (GitlabApp $app) => route('source.gitlab.show', ['gitlab_app_uuid' => $app->uuid]),
            ],
            'Gitea App' => [
                GiteaApp::where('team_id', $teamId)->where('private_key_id', $keyId),
                fn (GiteaApp $app) => route('source.gitea.show', ['gitea_app_uuid' => $app->uuid]),
            ],
        ];

        $search = trim($search);
        $pattern = '%'.addcslashes(mb_strtolower($search), '%_\\').'%';
        $counts = [];
        $matches = 0;
        $rows = collect();
        foreach ($types as $type => [$query, $url]) {
            $counts[$type] = (clone $query)->count();
            if ($search !== '') {
                $query->whereRaw("LOWER(name) LIKE ? ESCAPE '\\'", [$pattern]);
            }
            $typeMatches = $search === '' ? $counts[$type] : (clone $query)->count();
            $matches += $typeMatches;
            $missing = self::LIMIT - $rows->count();
            if ($typeMatches > 0 && $missing > 0) {
                $rows = $rows->concat($query->orderBy('name')->limit($missing)->get()
                    ->map(fn ($model) => ['type' => $type, 'name' => $model->name, 'url' => $url($model)]));
            }
        }

        return ['counts' => array_filter($counts), 'matches' => $matches, 'rows' => $rows->values()];
    }
}

<?php

namespace App\Actions\Project\NewResource;

use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Http;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Loads the repositories and branches that a GitHub, GitLab, or Gitea App of the team can read, for the private
 * repository forms of the "New resource" page (Livewire\Project\New\{Github,Gitlab,Gitea}PrivateRepository and their
 * Svelte version in Web\Project\ResourceCreateController). The caller authorizes the user (useTeamCredentials) and
 * loads the App for the team.
 */
class BrowseGitApp
{
    use AsAction;

    // Safety limit, same as GithubController::load_repositories(): the GitHub host must not decide how many pages one request loads.
    public const GITHUB_MAX_PAGES = 100;

    public const MAX_PAGES = 50;

    /**
     * @return array{repositories: Collection, total_count: int}
     */
    public function githubRepositories(GithubApp $githubApp): array
    {
        $page = 1;
        $token = generateGithubInstallationToken($githubApp);
        $result = loadRepositoryByPage($githubApp, $token, $page);
        $totalCount = $result['total_count'];
        $repositories = collect($result['repositories']);
        while ($repositories->count() < $totalCount && $page < self::GITHUB_MAX_PAGES) {
            $page++;
            $result = loadRepositoryByPage($githubApp, $token, $page);
            $totalCount = $result['total_count'];
            if (empty($result['repositories'])) {
                break; // No more repositories to load
            }
            $repositories = $repositories->concat(collect($result['repositories']));
        }

        return ['repositories' => $repositories->sortBy('name'), 'total_count' => $totalCount];
    }

    /**
     * The branches in the order of sortBranchesByPriority(). Throws when GitHub answers with an error.
     */
    public function githubBranches(GithubApp $githubApp, string $owner, string $repository): Collection
    {
        $branches = collect();
        $page = 1;
        do {
            $token = generateGithubInstallationToken($githubApp);
            $response = Http::GitHub($githubApp->api_url, $token)
                ->timeout(20)
                ->retry(3, 200, throw: false)
                ->get('/repos/'.encodeGithubPathSegment($owner).'/'.encodeGithubPathSegment($repository).'/branches', [
                    'per_page' => 100,
                    'page' => $page,
                ]);
            $json = $response->json();
            if ($response->status() !== 200) {
                $error = data_get($json, 'message', "HTTP {$response->status()}");

                throw new \RuntimeException("Failed to load branches of {$owner}/{$repository} with error: ".$error);
            }
            $count = count($json);
            $branches = $branches->concat(collect($json));
            $page++;
        } while ($count === 100 && $page <= self::GITHUB_MAX_PAGES);

        return sortBranchesByPriority($branches);
    }

    public function providerRepositories(GitlabApp|GiteaApp $app): Collection
    {
        $page = 1;
        $result = $this->providerRepositoryPage($app, $page);
        $repositories = collect($result['repositories']);
        while ($result['has_more'] && $page < self::MAX_PAGES) {
            $page++;
            $result = $this->providerRepositoryPage($app, $page);
            $repositories = $repositories->concat(collect($result['repositories']));
        }

        return $repositories->sortBy('name');
    }

    /**
     * @param  int|string  $repository  The project id (GitLab) or the full name (Gitea).
     */
    public function providerBranches(GitlabApp|GiteaApp $app, int|string $repository): Collection
    {
        $pageSize = $app instanceof GiteaApp ? GITEA_PAGE_SIZE : 100;
        $page = 1;
        $result = $this->providerBranchPage($app, $repository, $page);
        $branches = collect($result);
        while (count($result) === $pageSize && $page < self::MAX_PAGES) {
            $page++;
            $result = $this->providerBranchPage($app, $repository, $page);
            $branches = $branches->concat(collect($result));
        }

        return sortBranchesByPriority($branches);
    }

    /**
     * @return array{repositories: array, has_more: bool}
     */
    private function providerRepositoryPage(GitlabApp|GiteaApp $app, int $page): array
    {
        return $app instanceof GitlabApp ? loadGitlabRepositories($app, $page) : loadGiteaRepositories($app, $page);
    }

    private function providerBranchPage(GitlabApp|GiteaApp $app, int|string $repository, int $page): array
    {
        return $app instanceof GitlabApp ? loadGitlabBranches($app, (int) $repository, $page) : loadGiteaBranches($app, (string) $repository, $page);
    }
}

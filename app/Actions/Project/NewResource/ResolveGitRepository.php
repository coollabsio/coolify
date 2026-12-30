<?php

namespace App\Actions\Project\NewResource;

use App\Models\GithubApp;
use App\Rules\ValidGitRepositoryUrl;
use Carbon\Carbon;
use Illuminate\Support\Str;
use Lorisleiva\Actions\Concerns\AsAction;
use Spatie\Url\Url;

/**
 * Reads the repository, the Git source, and the branch from a repository URL for the "New resource" page: "Check
 * repository" of the public repository form (Livewire\Project\New\PublicGitRepository::loadBranch()) and the URL of the
 * deploy key form (Livewire\Project\New\GithubPrivateRepositoryDeployKey). Their Svelte version
 * (Web\Project\ResourceCreateController) uses this action too.
 *
 * @phpstan-type PublicState array{repository_url: string, rate_limit_remaining: int, rate_limit_reset: mixed, git_branch: string, base_directory: string, branchFound: bool, selectedBranch: string, git_source: GithubApp|string|null, git_host: ?string, git_repository: ?string}
 */
class ResolveGitRepository
{
    use AsAction;

    /**
     * The examples of the Repository URL helper (both UI stacks): a URL and the branch that it selects.
     *
     * @var list<array{url: string, branch: string}>
     */
    public const URL_EXAMPLES = [
        ['url' => 'https://github.com/coollabsio/coolify-examples', 'branch' => 'main'],
        ['url' => 'https://github.com/coollabsio/coolify-examples/tree/nodejs-fastify', 'branch' => 'nodejs-fastify'],
        ['url' => 'https://gitea.com/sedlav/expressjs.git', 'branch' => 'main'],
        ['url' => 'https://gitlab.com/andrasbacsai/nodejs-example.git', 'branch' => 'main'],
    ];

    /**
     * The path after /tree/ holds the branch name and the base directory, and each possible split costs one GitHub request.
     */
    private const MAX_BRANCH_LOOKUPS = 10;

    /**
     * "Check repository" of the public repository form. Takes the state of the form and returns it changed, with
     * `error` set when the form shows an error instead of the build configuration.
     *
     * @param  PublicState  $state
     * @return array{state: PublicState, error: ?\Throwable}
     */
    public function loadPublicBranch(array $state): array
    {
        try {
            $this->validateUrl($state['repository_url']);

            $httpsRepositoryUrl = sshGitUrlToHttps($state['repository_url']);
            if (is_string($httpsRepositoryUrl)) {
                $state['repository_url'] = $httpsRepositoryUrl;
            }
            $url = str($state['repository_url']);
            if (
                ($url->startsWith('https://') || $url->startsWith('http://')) &&
                ! $url->endsWith('.git') &&
                (! $url->contains('github.com') || ! $url->contains('git.sr.ht')) &&
                ! $url->contains('tangled')
            ) {
                $state['repository_url'] = $state['repository_url'].'.git';
            }
            if (str($state['repository_url'])->contains('github.com') && str($state['repository_url'])->endsWith('.git')) {
                $state['repository_url'] = str($state['repository_url'])->beforeLast('.git')->value();
            }
        } catch (\Throwable $e) {
            return ['state' => $state, 'error' => $e];
        }
        try {
            $state['branchFound'] = false;
            $this->publicGitSource($state);
            $this->publicBranch($state);
            if (str($state['repository_url'])->contains('tangled')) {
                $state['git_branch'] = 'master';
            }
            $state['selectedBranch'] = $state['git_branch'];
        } catch (\Throwable $e) {
            if ($state['rate_limit_remaining'] == 0) {
                $state['selectedBranch'] = $state['git_branch'];
                $state['branchFound'] = true;
            } elseif (! $state['branchFound'] && $state['git_branch'] === 'main') {
                try {
                    $state['git_branch'] = 'master';
                    $this->publicBranch($state);
                } catch (\Throwable $e) {
                    return ['state' => $state, 'error' => $e];
                }
            } else {
                return ['state' => $state, 'error' => $e];
            }
        }
        if ($state['branchFound']) {
            $state['selectedBranch'] = $state['git_branch'];
        }

        return ['state' => $state, 'error' => null];
    }

    /**
     * The Git source and repository of a public repository URL, without a request to the Git host.
     *
     * @param  PublicState  $state
     */
    public function publicGitSource(array &$state): void
    {
        $state['git_branch'] = 'main';
        $state['base_directory'] = '/';

        $this->validateUrl($state['repository_url']);

        $parsed = Url::fromString($state['repository_url'], ['http', 'https', 'git']);
        $state['git_host'] = $parsed->getHost();
        $state['git_repository'] = $parsed->getSegment(1).'/'.$parsed->getSegment(2);

        if ($parsed->getSegment(3) === 'tree') {
            $path = str($parsed->getPath())->trim('/');
            $state['git_branch'] = str($path)->after('tree/')->value();
            $state['base_directory'] = '/';
        } else {
            $state['git_branch'] = 'main';
        }
        if ($state['git_host'] === 'github.com') {
            $state['git_source'] = GithubApp::query()->whereKey(0)->where('is_public', true)->first();

            return;
        }
        $state['git_repository'] = $state['repository_url'];
        $state['git_source'] = 'other';
    }

    /**
     * @param  PublicState  $state
     */
    private function publicBranch(array &$state): void
    {
        if ($state['git_source'] === 'other') {
            $state['branchFound'] = true;

            return;
        }
        if (! $state['git_source'] instanceof GithubApp) {
            throw new \RuntimeException('The public GitHub source is missing.');
        }
        $originalBranch = $state['git_branch'];
        $branchToTry = $originalBranch;

        for ($lookup = 1; ; $lookup++) {
            try {
                $encodedBranch = urlencode($branchToTry);
                ['rate_limit_remaining' => $state['rate_limit_remaining'], 'rate_limit_reset' => $state['rate_limit_reset']] = githubApi(source: $state['git_source'], endpoint: "/repos/{$state['git_repository']}/branches/{$encodedBranch}");
                $state['rate_limit_reset'] = Carbon::parse((int) $state['rate_limit_reset'])->format('Y-M-d H:i:s');
                $state['git_branch'] = $branchToTry;

                $remaining = str($originalBranch)->after($branchToTry)->trim('/')->value();
                $state['base_directory'] = filled($remaining) ? '/'.$remaining : '/';

                $state['branchFound'] = true;

                return;
            } catch (\Throwable $e) {
                // Only a missing branch means that the split was wrong. A rate limit or an outage fails for every split.
                if ($e->getCode() === 404 && $lookup < self::MAX_BRANCH_LOOKUPS && str_contains($branchToTry, '/')) {
                    $branchToTry = str($branchToTry)->beforeLast('/')->value();

                    continue;
                }

                throw $e;
            }
        }
    }

    /**
     * The Git source and the repository (SSH form for another host) of the deploy key form.
     *
     * @return array{git_source: GithubApp|string|null, git_host: ?string, git_repository: string}
     */
    public function deployKeySource(string $repositoryUrl): array
    {
        $this->validateUrl($repositoryUrl);

        if (($scp = parseScpStyleGitUrl($repositoryUrl)) !== null) {
            return ['git_source' => 'other', 'git_host' => $scp['host'], 'git_repository' => $repositoryUrl];
        }

        // Keep ssh:// URLs as-is so a custom SSH port is preserved for deployments.
        if (str_starts_with($repositoryUrl, 'ssh://')) {
            return ['git_source' => 'other', 'git_host' => parse_url($repositoryUrl, PHP_URL_HOST), 'git_repository' => $repositoryUrl];
        }

        $parsed = Url::fromString($repositoryUrl);
        $host = $parsed->getHost();
        $repository = $parsed->getSegment(1).'/'.$parsed->getSegment(2);

        if ($host === 'github.com') {
            return ['git_source' => GithubApp::query()->whereKey(0)->where('is_public', true)->first(), 'git_host' => $host, 'git_repository' => $repository];
        }
        if (str($repositoryUrl)->startsWith('http')) {
            // Convert to SSH format for deploy key usage
            $repository = Str::finish("git@$host:$repository", '.git');
        } else {
            // If it's already in SSH format, just use it as-is
            $repository = $repositoryUrl;
        }

        return ['git_source' => 'other', 'git_host' => $host, 'git_repository' => $repository];
    }

    private function validateUrl(string $repositoryUrl): void
    {
        $validator = validator(['repository_url' => $repositoryUrl], [
            'repository_url' => ['required', 'string', new ValidGitRepositoryUrl],
        ]);

        if ($validator->fails()) {
            throw new \RuntimeException('Invalid repository URL: '.$validator->errors()->first('repository_url'));
        }
    }
}

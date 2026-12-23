<?php

namespace App\Actions\Application;

use App\Models\Application;
use App\Rules\ValidGitBranch;
use App\Rules\ValidGitRepositoryUrl;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the repository, branch, commit, SSH host keys, and HTTPS credentials of a git-based application (Source
 * page). Used by Livewire Project\Application\Source (syncData(true)) and the Svelte section (Sections\SourceSection).
 * The caller authorizes `update` and validates the values with rules() (the Livewire #[Validate] rules).
 */
class SaveApplicationSource
{
    use AsAction;

    /**
     * The #[Validate] rules of the Livewire properties.
     *
     * @return array<string, list<mixed>>
     */
    public static function rules(): array
    {
        return [
            'privateKeyName' => ['nullable', 'string'],
            'gitRepository' => ['required', 'string'],
            'gitBranch' => ['required', 'string', new ValidGitBranch],
            'gitCommitSha' => ['nullable', 'string', 'regex:/^[a-zA-Z0-9][a-zA-Z0-9._\-\/]*$/'],
            'gitSshKnownHosts' => ['nullable', 'string', 'max:65535'],
            'gitHttpsUsername' => ['nullable', 'string', 'max:255', 'regex:/^[^:\r\n]*$/'],
            'gitHttpsPassword' => ['nullable', 'string', 'max:2048', 'regex:/^[^\r\n]*$/'],
        ];
    }

    /**
     * The values of the form, as Livewire Source loads them (syncData(false)). The repository URL can hold
     * credentials, so only users who can update the application get it. The HTTPS password is never sent.
     *
     * @return array{gitRepository: string, gitBranch: ?string, gitCommitSha: ?string, privateKeyId: ?int, privateKeyName: ?string, gitHttpsUsername: ?string, gitHttpsPassword: null, hasGitHttpsPassword: bool, gitSshKnownHosts: ?string}
     */
    public static function fields(Application $application, bool $canUpdate): array
    {
        return [
            'gitRepository' => $canUpdate ? (string) $application->git_repository : (string) gitUrlWithoutCredentials($application->git_repository),
            'gitBranch' => $application->git_branch,
            'gitCommitSha' => $application->git_commit_sha,
            'privateKeyId' => $application->private_key_id,
            'privateKeyName' => data_get($application, 'private_key.name'),
            'gitHttpsUsername' => $application->git_https_username,
            'gitHttpsPassword' => null,
            'hasGitHttpsPassword' => filled($application->git_https_password),
            'gitSshKnownHosts' => $application->git_ssh_known_hosts,
        ];
    }

    /**
     * The checks of Livewire Source::submit() before the save. A gitSshKnownHosts error shows under the field (and
     * opens the manual editor); the other errors are toasts.
     *
     * @throws ValidationException
     */
    public static function validateSubmit(?string $knownHosts, ?string $loadedKnownHosts, ?string $httpsUsername, ?string $httpsPassword, bool $hasHttpsPassword): void
    {
        $knownHostsLines = collect(preg_split('/\R/', (string) $knownHosts))
            ->map(fn (string $line) => preg_replace('/\s+/', ' ', trim($line)))
            ->filter(fn (string $line) => $line !== '');
        if ($knownHostsLines->contains(fn (string $line) => ! isValidGitKnownHostsLine($line))) {
            throw ValidationException::withMessages(['gitSshKnownHosts' => 'Each line must be "host key-type key" (for example "[git.example.com]:2222 ssh-ed25519 AAAA..."). Hashed hosts and comments are not supported.']);
        }
        if (filled($httpsUsername) && blank($httpsPassword) && ! $hasHttpsPassword) {
            throw ValidationException::withMessages(['gitHttpsPassword' => 'Enter the password or token for this username.']);
        }
        $loadedKnownHostsLines = array_map(fn (string $line) => preg_replace('/\s+/', ' ', trim($line)), preg_split('/\R/', (string) $loadedKnownHosts));
        if ($knownHostsLines->contains(fn (string $line) => gitKnownHostsLineHasHostWithPublishedKeys($line) && ! in_array($line, $loadedKnownHostsLines, true))) {
            throw ValidationException::withMessages(['gitSshKnownHosts' => 'Coolify always uses the published host keys of '.implode(', ', gitHostsWithPublishedKeys()).'. Remove the lines of these hosts.']);
        }
    }

    /**
     * Writes the validated values. A changed repository URL is checked first, and for a Git App source it is read
     * from the source as owner/name with its repository ID. The host keys are written only when
     * the user changed them (compared with the keys when the form was loaded), so keys that a deployment saved after
     * the page opened stay. A blank password keeps the saved password.
     *
     * @param  array{gitRepository: string, gitBranch: string, gitCommitSha: ?string, gitSshKnownHosts: ?string, gitHttpsUsername: ?string, gitHttpsPassword: ?string}  $values
     *
     * @throws ValidationException
     */
    public function handle(Application $application, array $values, ?string $loadedKnownHosts, bool $hasHttpsPassword): void
    {
        $attributes = [
            'git_repository' => $values['gitRepository'],
            'git_branch' => $values['gitBranch'],
            'git_commit_sha' => $values['gitCommitSha'],
        ];
        if ($values['gitRepository'] !== $application->getOriginal('git_repository')) {
            Validator::make(['gitRepository' => $values['gitRepository']], ['gitRepository' => ['required', 'string', new ValidGitRepositoryUrl(allowRepositoryPath: true)]])->validate();
            // Clones and webhooks of a Git App need owner/name and the repository ID at the source.
            $source = $application->source;
            if ($source && ! $source->is_public && $application->deploymentType() === 'source') {
                $repository = resolveGitSourceRepository($source, $values['gitRepository']);
                $attributes['git_repository'] = $repository['repository'];
                $attributes['repository_project_id'] = $repository['repository_project_id'];
            }
        }
        if (gitKnownHostsLines($values['gitSshKnownHosts']) !== gitKnownHostsLines($loadedKnownHosts)) {
            $attributes['git_ssh_known_hosts'] = implode("\n", gitKnownHostsLines($values['gitSshKnownHosts'])) ?: null;
        }
        $application->fill($attributes);
        if (filled($values['gitHttpsPassword'])) {
            $application->git_https_username = $values['gitHttpsUsername'];
            $application->git_https_password = $values['gitHttpsPassword'];
        } elseif ($hasHttpsPassword) {
            $application->git_https_username = $values['gitHttpsUsername'];
        }
        $application->save();
        $application->refresh();
    }

    /**
     * Livewire Source::removeGitHttpsCredential().
     */
    public static function removeHttpsCredential(Application $application): void
    {
        $application->forceFill([
            'git_https_username' => null,
            'git_https_password' => null,
        ])->save();
    }

    /**
     * The SHA256 fingerprints of the saved host keys, in the format that `ssh-keygen -lf` shows.
     * The id identifies the line, because two hosts can have the same key.
     *
     * @return list<array{id: string, published: bool, host: string, type: string, fingerprint: string}>
     */
    public static function knownHostFingerprints(Application $application): array
    {
        return array_map(
            fn (string $line) => ['id' => sha1($line), 'published' => false, ...gitKnownHostFingerprint($line)],
            gitKnownHostsLines($application->git_ssh_known_hosts),
        );
    }

    /**
     * The keys that deployments use for a repository on GitHub, GitLab.com, or Bitbucket Cloud (gitProviderHostKeys()).
     *
     * @return list<array{id: string, published: bool, host: string, type: string, fingerprint: string}>
     */
    public static function publishedHostKeyFingerprints(Application $application): array
    {
        $host = strtolower($application->gitSshHost()['host'] ?? '');
        if (! in_array($host, gitPinnedHosts(), true)) {
            return [];
        }
        $lines = array_filter(gitProviderHostKeys(), fn (string $line) => in_array($host, gitKnownHostsLineHosts($line), true));

        return array_map(
            fn (string $line) => ['id' => 'published-'.sha1($line), 'published' => true, ...gitKnownHostFingerprint($line), 'host' => $host],
            array_values($lines),
        );
    }
}

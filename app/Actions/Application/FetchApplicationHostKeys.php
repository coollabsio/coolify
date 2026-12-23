<?php

namespace App\Actions\Application;

use App\Models\Application;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The SSH host keys of the Git host of an application (Source page, SSH host keys): fetch the keys that the host
 * sends now, accept them, or remove a saved key. Used by Livewire Project\Application\Source and the Svelte section
 * (Sections\SourceSection). The caller authorizes `update`.
 */
class FetchApplicationHostKeys
{
    use AsAction;

    /**
     * Livewire Source::fetchHostKeys(): reads the published keys of GitHub, GitLab.com, or Bitbucket Cloud over HTTPS,
     * and the keys that the other hosts send now, without the keys that are already built in.
     *
     * @return array{fetched: list<string>, toasts: list<array{0: 'success'|'error', 1: string}>}
     */
    public function handle(Application $application): array
    {
        $toasts = [];
        $sshHost = $application->gitSshHost();
        $hosts = $application->gitSshHostsToScan();
        if ($sshHost === null && $hosts === []) {
            return ['fetched' => [], 'toasts' => [['error', 'The repository does not use SSH.']]];
        }
        $providerHosts = $sshHost === null ? null : gitProviderHostKeySource($sshHost['host']);
        if ($providerHosts !== null) {
            $count = count(fetchGitProviderHostKeys($providerHosts));
            $toasts[] = ['success', "Deployments now use the {$count} host keys that {$sshHost['host']} publishes."];
        }
        if ($hosts === []) {
            return ['fetched' => [], 'toasts' => $toasts];
        }
        $fetchedHostKeys = $application->fetchGitSshHostKeys();
        // A gitlab.com key that is the same as a built-in key needs no accept.
        $builtInHostKeys = collect(gitProviderHostKeys())->flatMap(function (string $line) {
            [$hosts, $key] = explode(' ', $line, 2);

            return array_map(fn (string $host) => "{$host} {$key}", explode(',', $hosts));
        })->all();
        $fetched = array_values(array_diff($fetchedHostKeys, $builtInHostKeys));
        if ($fetchedHostKeys === []) {
            $names = implode(', ', array_map(fn (array $host) => "{$host['host']} (port {$host['port']})", $hosts));
            $toasts[] = ['error', "Could not read the host keys of {$names}. To add a key, click Edit manually and paste it."];
        } elseif ($fetched === []) {
            $toasts[] = ['success', 'The host sends the built-in published keys. Nothing to accept.'];
        }

        return ['fetched' => $fetched, 'toasts' => $toasts];
    }

    /**
     * Livewire Source::acceptFetchedHostKeys(): replaces the saved keys of the fetched host with the fetched keys.
     *
     * @param  list<string>  $fetchedHostKeys
     */
    public static function accept(Application $application, array $fetchedHostKeys): void
    {
        $lines = gitKnownHostsReplaceHostKeys($application->git_ssh_known_hosts, $fetchedHostKeys);
        $application->update(['git_ssh_known_hosts' => implode("\n", $lines) ?: null]);
    }

    /**
     * Livewire Source::removeHostKey(): removes the saved host key line with this id (sha1 of the line). The next
     * deployment saves the key that the host sends then.
     */
    public static function remove(Application $application, string $id): void
    {
        $lines = array_filter(
            gitKnownHostsLines($application->git_ssh_known_hosts),
            fn (string $line) => sha1($line) !== $id,
        );
        $application->update(['git_ssh_known_hosts' => implode("\n", $lines) ?: null]);
    }
}

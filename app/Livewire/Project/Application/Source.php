<?php

namespace App\Livewire\Project\Application;

use App\Actions\Application\ChangeApplicationSource;
use App\Actions\Application\FetchApplicationHostKeys;
use App\Actions\Application\SaveApplicationSource;
use App\Models\Application;
use App\Models\PrivateKey;
use App\Rules\ValidGitBranch;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Facades\Gate;
use Illuminate\Validation\ValidationException;
use Livewire\Attributes\Locked;
use Livewire\Attributes\Validate;
use Livewire\Component;

class Source extends Component
{
    use AuthorizesRequests;

    public Application $application;

    #[Locked]
    public $privateKeys;

    #[Validate(['nullable', 'string'])]
    public ?string $privateKeyName = null;

    #[Locked]
    public ?int $privateKeyId = null;

    #[Validate(['required', 'string'])]
    public string $gitRepository;

    #[Validate(['required', 'string', new ValidGitBranch])]
    public string $gitBranch;

    #[Validate(['nullable', 'string', 'regex:/^[a-zA-Z0-9][a-zA-Z0-9._\-\/]*$/'])]
    public ?string $gitCommitSha = null;

    #[Locked]
    public $sources;

    #[Validate(['nullable', 'string', 'max:65535'])]
    public ?string $gitSshKnownHosts = null;

    /**
     * The saved host keys when the form was loaded. Save writes the host keys only when the user changed
     * them, so it does not remove keys that a deployment saved after the page opened.
     */
    #[Locked]
    public ?string $loadedGitSshKnownHosts = null;

    /**
     * Host keys that the Git host sends now, which the user can accept or decline.
     *
     * @var list<string>
     */
    #[Locked]
    public array $fetchedHostKeys = [];

    #[Validate(['nullable', 'string', 'max:255', 'regex:/^[^:\r\n]*$/'])]
    public ?string $gitHttpsUsername = null;

    /**
     * Write-only: the saved password or token is never sent to the browser.
     */
    #[Validate(['nullable', 'string', 'max:2048', 'regex:/^[^\r\n]*$/'])]
    public ?string $gitHttpsPassword = null;

    #[Locked]
    public bool $hasGitHttpsPassword = false;

    public function mount()
    {
        try {
            $this->syncData();
            $this->getPrivateKeys();
            $this->getSources();
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function updatedGitRepository()
    {
        $this->gitRepository = trim($this->gitRepository);
    }

    public function updatedGitBranch()
    {
        $this->gitBranch = trim($this->gitBranch);
    }

    public function updatedGitCommitSha()
    {
        $this->gitCommitSha = trim($this->gitCommitSha);
    }

    private function syncData(bool $toModel = false): void
    {
        if ($toModel) {
            $this->validate();
            SaveApplicationSource::run($this->application, [
                'gitRepository' => $this->gitRepository,
                'gitBranch' => $this->gitBranch,
                'gitCommitSha' => $this->gitCommitSha,
                'gitSshKnownHosts' => $this->gitSshKnownHosts,
                'gitHttpsUsername' => $this->gitHttpsUsername,
                'gitHttpsPassword' => $this->gitHttpsPassword,
            ], $this->loadedGitSshKnownHosts, $this->hasGitHttpsPassword);
            $this->syncData(false);
        } else {
            $fields = SaveApplicationSource::fields($this->application, auth()->user()?->can('update', $this->application) ?? false);
            $this->gitRepository = $fields['gitRepository'];
            $this->gitBranch = $fields['gitBranch'];
            $this->gitCommitSha = $fields['gitCommitSha'];
            $this->privateKeyId = $fields['privateKeyId'];
            $this->privateKeyName = $fields['privateKeyName'];
            $this->gitHttpsUsername = $fields['gitHttpsUsername'];
            $this->gitHttpsPassword = null;
            $this->hasGitHttpsPassword = $fields['hasGitHttpsPassword'];
            $this->syncKnownHostsFromModel();
        }
    }

    private function syncKnownHostsFromModel(): void
    {
        $this->gitSshKnownHosts = $this->application->git_ssh_known_hosts;
        $this->loadedGitSshKnownHosts = $this->application->git_ssh_known_hosts;
    }

    /**
     * The SHA256 fingerprints of the saved host keys, in the format that `ssh-keygen -lf` shows.
     * The id identifies the line, because two hosts can have the same key.
     *
     * @return list<array{id: string, host: string, type: string, fingerprint: string}>
     */
    public function knownHostFingerprints(): array
    {
        return SaveApplicationSource::knownHostFingerprints($this->application);
    }

    /**
     * The keys that deployments use for a repository on GitHub, GitLab.com, or Bitbucket Cloud (gitProviderHostKeys()).
     */
    public function publishedHostKeyFingerprints(): array
    {
        return SaveApplicationSource::publishedHostKeyFingerprints($this->application);
    }

    /**
     * Removes the saved host key line with this id. The next deployment saves the key that the host sends then.
     */
    public function removeHostKey(string $id): void
    {
        try {
            $this->authorize('update', $this->application);
            FetchApplicationHostKeys::remove($this->application, $id);
            $this->syncKnownHostsFromModel();
            $this->dispatch('success', 'Host key removed.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    /**
     * @return list<array{host: string, type: string, fingerprint: string}>
     */
    public function fetchedHostKeyFingerprints(): array
    {
        return array_map(gitKnownHostFingerprint(...), $this->fetchedHostKeys);
    }

    public function fetchHostKeys(): void
    {
        try {
            $this->authorize('update', $this->application);
            $this->fetchedHostKeys = [];
            $result = FetchApplicationHostKeys::run($this->application);
            $this->fetchedHostKeys = $result['fetched'];
            foreach ($result['toasts'] as [$type, $message]) {
                $this->dispatch($type, $message);
            }
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    /**
     * Replaces the saved keys of the fetched host with the fetched keys.
     */
    public function acceptFetchedHostKeys(): void
    {
        try {
            $this->authorize('update', $this->application);
            FetchApplicationHostKeys::accept($this->application, $this->fetchedHostKeys);
            $this->fetchedHostKeys = [];
            $this->syncKnownHostsFromModel();
            $this->dispatch('success', 'Host keys saved. Later deployments accept only these keys.');
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function declineFetchedHostKeys(): void
    {
        $this->fetchedHostKeys = [];
    }

    /**
     * Other keys and sources of the team. Users without write access on the whole team keep the ones the
     * application already uses, so they only see those.
     */
    private function canUseTeamCredentials(): bool
    {
        return Gate::allows('useTeamCredentials', $this->application);
    }

    private function getPrivateKeys()
    {
        if (! $this->canUseTeamCredentials()) {
            $this->privateKeys = collect();

            return;
        }

        $this->privateKeys = PrivateKey::where('team_id', $this->application->team()->id)->get()->reject(function ($key) {
            return $key->id == $this->privateKeyId || Gate::denies('useAsDeployKey', $key);
        });
    }

    private function getSources()
    {
        if (! $this->canUseTeamCredentials()) {
            $this->sources = collect();

            return;
        }

        $this->sources = ChangeApplicationSource::otherSources($this->application);
    }

    public function setPrivateKey(int $privateKeyId)
    {
        try {
            $this->authorize('update', $this->application);
            $this->authorize('useTeamCredentials', $this->application);
            $key = PrivateKey::where('team_id', $this->application->team()->id)->findOrFail($privateKeyId);
            $this->authorize('useAsDeployKey', $key);
            // Only this method changes the key: Save does not write it, so a page opened before a key change cannot put the old key back.
            $this->application->private_key_id = $key->id;
            $this->syncData(true);
            $this->getPrivateKeys();
            $this->application->refresh();
            $this->privateKeyName = $this->application->private_key->name;
            $this->dispatch('success', 'Private key updated!');
            $this->dispatch('configurationChanged');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function submit()
    {

        try {
            $this->authorize('update', $this->application);
            if (str($this->gitCommitSha)->isEmpty()) {
                $this->gitCommitSha = 'HEAD';
            }
            SaveApplicationSource::validateSubmit($this->gitSshKnownHosts, $this->loadedGitSshKnownHosts, $this->gitHttpsUsername, $this->gitHttpsPassword, $this->hasGitHttpsPassword);
            $this->syncData(true);
            $this->dispatch('success', 'Application source updated!');
            $this->dispatch('configurationChanged');
        } catch (ValidationException $e) {
            if (array_key_exists('gitSshKnownHosts', $e->errors())) {
                $this->dispatch('known-hosts-invalid');
            }

            if (array_key_exists('gitSshKnownHosts', $e->errors())) {
                throw $e;
            }

            handleError($e, $this);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function removeGitHttpsCredential()
    {
        try {
            $this->authorize('update', $this->application);
            SaveApplicationSource::removeHttpsCredential($this->application);
            $this->syncData();
            $this->dispatch('success', 'HTTPS credentials removed.');
            $this->dispatch('configurationChanged');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Applies a source picked in the Source list, whose value is "<id>:<morph class>".
     */
    public function selectSource(string $source)
    {
        [$sourceId, $sourceType] = array_pad(explode(':', $source, 2), 2, '');

        return $this->changeSource((int) $sourceId, $sourceType);
    }

    public function changeSource(int $sourceId, string $sourceType)
    {
        try {
            $this->authorize('update', $this->application);
            $this->authorize('useTeamCredentials', $this->application);
            // The list shows the new source also when the repository lookup at the new source fails.
            ChangeApplicationSource::run($this->application, $sourceId, $sourceType, function (): void {
                $this->dispatch('configurationChanged');
                $this->getSources();
            });
            $this->dispatch('success', 'Source updated!');
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }
}

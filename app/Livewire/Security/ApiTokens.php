<?php

namespace App\Livewire\Security;

use App\Actions\ApiToken\ChangeApiToken;
use App\Actions\ApiToken\ListApiTokenScopes;
use App\Actions\ApiToken\ResolveApiTokenAccess;
use App\Actions\ApiToken\SaveApiToken;
use App\Livewire\Forms\ApiTokenForm;
use App\Livewire\Forms\TrustedPublisherForm;
use App\Models\TrustedPublisher;
use App\Services\Access\AccessResolver;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Laravel\Sanctum\PersonalAccessToken;
use Livewire\Attributes\Computed;
use Livewire\Attributes\Locked;
use Livewire\Component;

class ApiTokens extends Component
{
    use AuthorizesRequests;

    public ApiTokenForm $form;

    /**
     * The token in the edit modal. The browser fills it from ApiTokenForm::valuesOf(), so opening the modal needs no request.
     */
    public ApiTokenForm $editForm;

    public TrustedPublisherForm $publisherForm;

    public $tokens = [];

    public $trustedPublishers = [];

    /**
     * Search text of each listed token. Alpine filters and pages the list with it through $wire, so it must change with $tokens.
     *
     * @var list<array{id: string, search: string}>
     */
    #[Locked]
    public array $tokenSearchIndex = [];

    public array $expirationOptions = ResolveApiTokenAccess::EXPIRATION_OPTIONS;

    #[Locked]
    public bool $canUseRootPermissions = false;

    #[Locked]
    public bool $canUseWritePermissions = false;

    #[Locked]
    public bool $canUseDeployPermissions = false;

    #[Locked]
    public bool $canUseTerminalPermissions = false;

    #[Locked]
    public bool $canUseSensitivePermissions = false;

    #[Locked]
    public bool $canUseDeletePermissions = false;

    #[Locked]
    public bool $canUseTeamScope = false;

    public function render()
    {
        return view('livewire.security.api-tokens', [
            'scopeLabels' => $this->scopeLabels(),
        ]);
    }

    /**
     * @return Collection<string, string>
     */
    private function scopeLabels(): Collection
    {
        return ListApiTokenScopes::labels($this->scopeOptions);
    }

    /**
     * Projects, environments, resources, and servers of the current team that the user can see, for the scope picker.
     *
     * @return list<array{value: string, label: string, header?: bool, parents?: list<string>}>
     */
    #[Computed]
    public function scopeOptions(): array
    {
        return ListApiTokenScopes::run(auth()->user(), currentTeam()->id);
    }

    public function mount()
    {
        $this->canUseRootPermissions = auth()->user()->can('useRootPermissions', PersonalAccessToken::class);
        $this->canUseWritePermissions = auth()->user()->can('useWritePermissions', PersonalAccessToken::class);
        $this->canUseDeployPermissions = auth()->user()->can('useDeployPermissions', PersonalAccessToken::class);
        $this->canUseTerminalPermissions = auth()->user()->can('useTerminalPermissions', PersonalAccessToken::class);
        $this->canUseSensitivePermissions = auth()->user()->can('useSensitivePermissions', PersonalAccessToken::class);
        $this->canUseDeletePermissions = auth()->user()->can('useDeletePermissions', PersonalAccessToken::class);
        $this->canUseTeamScope = app(AccessResolver::class)->coversWholeTeam(auth()->user(), currentTeam()->id);
        $this->form->scopeMode = $this->canUseTeamScope ? 'team' : 'selected';
        $this->resetPublisherForm();
        $this->getTokens();
    }

    private function resetPublisherForm(): void
    {
        $this->publisherForm->reset();
        $this->publisherForm->scopeMode = $this->canUseTeamScope ? 'team' : 'selected';
        $this->publisherForm->audience = base_url();
    }

    private function getTokens()
    {
        // Tokens of trusted publishers live for minutes, so they are listed only as a count on their publisher.
        $this->tokens = auth()->user()->tokens()
            ->where('team_id', currentTeam()->id)
            ->whereNull('trusted_publisher_id')
            ->latest()
            ->get();
        $this->trustedPublishers = TrustedPublisher::query()
            ->where('user_id', auth()->id())
            ->where('team_id', currentTeam()->id)
            ->withCount(['tokens as active_tokens_count' => fn ($query) => $query->where('expires_at', '>', now())])
            ->latest()
            ->get();

        $this->tokenSearchIndex = ListApiTokenScopes::searchIndex($this->tokens, $this->scopeLabels());
    }

    public function addNewToken()
    {
        try {
            $this->authorize('create', PersonalAccessToken::class);

            $teamId = currentTeam()->id;
            ['permissions' => $permissions, 'scopes' => $storedScopes, 'expiresInDays' => $expiresInDays] = $this->validateTokenForm($this->form, $teamId);
            $token = SaveApiToken::run(auth()->user(), $teamId, null, $this->form->description, $permissions, $storedScopes, $expiresInDays);
            $this->getTokens();
            $this->form->reset();
            $this->form->scopeMode = $this->canUseTeamScope ? 'team' : 'selected';
            // Do NOT strip the numeric prefix (e.g. "69|...") — Sanctum uses it to index and look up tokens.
            $this->dispatch('api-token-issued', token: $token->plainTextToken);
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Let a CI workflow exchange its OIDC ID token for a short-lived token with these permissions and this access.
     */
    public function addTrustedPublisher()
    {
        try {
            $this->authorize('create', PersonalAccessToken::class);

            $teamId = currentTeam()->id;
            ['permissions' => $permissions, 'scopes' => $storedScopes] = $this->validateTokenForm($this->publisherForm, $teamId);
            if (array_diff($permissions, TrustedPublisher::ABILITIES) !== []) {
                throw new \Exception('A trusted publisher cannot issue tokens with root or terminal permissions.');
            }
            $attributes = $this->publisherForm->publisherAttributes();

            $publisher = TrustedPublisher::create([
                ...$attributes,
                'user_id' => auth()->id(),
                'team_id' => $teamId,
                'name' => $this->publisherForm->description,
                'abilities' => $permissions,
                'scopes' => $storedScopes,
            ]);
            auditLog('ui.trusted_publisher.created', [
                'team_id' => $teamId,
                'trusted_publisher_uuid' => $publisher->uuid,
                'trusted_publisher_name' => $publisher->name,
                'issuer' => $publisher->issuer,
                'subject' => $publisher->subject,
                'claims' => $publisher->claims,
                'abilities' => $permissions,
                'scopes' => $storedScopes,
            ]);
            $this->resetPublisherForm();
            $this->getTokens();
            $this->dispatch('trusted-publisher-created');
            $this->dispatch('success', 'Trusted publisher created.');
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Delete a trusted publisher. Its issued tokens stop working at once.
     */
    public function deleteTrustedPublisher(int $id)
    {
        try {
            $publisher = TrustedPublisher::query()
                ->where('user_id', auth()->id())
                ->where('team_id', currentTeam()->id)
                ->findOrFail($id);
            $publisher->tokens()->delete();
            $publisher->delete();
            auditLog('ui.trusted_publisher.deleted', [
                'team_id' => currentTeam()->id,
                'trusted_publisher_uuid' => $publisher->uuid,
                'trusted_publisher_name' => $publisher->name,
            ]);
            $this->getTokens();
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Save the edited token. The token value does not change, and the next request with it uses the new access.
     */
    public function updateToken(int $id)
    {
        try {
            $token = $this->findOwnToken($id);
            $this->authorize('update', $token);

            $teamId = currentTeam()->id;
            ['permissions' => $permissions, 'scopes' => $storedScopes, 'expiresInDays' => $expiresInDays] = $this->validateTokenForm($this->editForm, $teamId, editing: true);
            SaveApiToken::run(auth()->user(), $teamId, $token, $this->editForm->description, $permissions, $storedScopes, $expiresInDays);
            $this->editForm->reset();
            $this->getTokens();
            $this->dispatch('api-token-updated');
            $this->dispatch('success', 'API token updated.');
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    /**
     * Validate the form and check that the user may give the token this access.
     * Never trust the $this->canUse* booleans: check the current user's access in the team again.
     *
     * @return array{permissions: list<string>, scopes: list<array{scope: string, uuid: string}>|null, expiresInDays: int|string|null}
     */
    private function validateTokenForm(ApiTokenForm $form, int $teamId, bool $editing = false): array
    {
        $validated = $form->validate(ResolveApiTokenAccess::rules($editing), ResolveApiTokenAccess::messages());
        $form->selectedScopes = ListApiTokenScopes::withoutCoveredScopes($this->scopeOptions, $form->selectedScopes);
        $access = ResolveApiTokenAccess::run(auth()->user(), $teamId, $validated['permissions'], $form->scopeMode, $form->selectedScopes);

        return [...$access, 'expiresInDays' => $validated['expiresInDays'] ?? null];
    }

    private function findOwnToken(int $id): PersonalAccessToken
    {
        return auth()->user()->tokens()
            ->where('team_id', currentTeam()->id)
            ->where('id', $id)
            ->firstOrFail();
    }

    /**
     * Pause a token so it stops authenticating requests, or resume a paused token. The token value does not change.
     * The caller sends the wanted state, so a stale page cannot resume a token that another page paused.
     */
    public function setPaused(int $id, bool $paused)
    {
        try {
            $token = $this->findOwnToken($id);
            $this->authorize('update', $token);

            ChangeApiToken::run($token, $paused ? 'pause' : 'resume', currentTeam()->id);
            $this->getTokens();
            $this->dispatch('success', $paused ? 'API token paused.' : 'API token resumed.');
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    public function roll(int $id)
    {
        try {
            $token = $this->findOwnToken($id);
            $this->authorize('update', $token);
            $plainTextToken = ChangeApiToken::run($token, 'roll', currentTeam()->id);
            $this->getTokens();
            $this->dispatch('api-token-issued', token: $plainTextToken);
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }

    public function revoke(int $id)
    {
        try {
            $token = $this->findOwnToken($id);
            $this->authorize('delete', $token);
            ChangeApiToken::run($token, 'revoke', currentTeam()->id);
            $this->getTokens();
        } catch (\Exception $e) {
            return handleError($e, $this);
        }
    }
}

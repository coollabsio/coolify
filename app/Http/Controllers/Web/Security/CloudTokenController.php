<?php

namespace App\Http\Controllers\Web\Security;

use App\Actions\CloudProviderToken\CheckCloudProviderToken;
use App\Actions\CloudProviderToken\CreateCloudProviderToken;
use App\Actions\CloudProviderToken\DeleteCloudProviderToken;
use App\Actions\CloudProviderToken\UpdateCloudProviderToken;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Security\Concerns\AnswersWithSecurityPage;
use App\Models\CloudProviderToken;
use App\Support\SecurityLayout;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the cloud token list (Livewire\Security\CloudTokens with
 * Livewire\Security\CloudProviderTokens, its "New token" form Livewire\Security\CloudProviderTokenForm, and the edit
 * dialog of each token) and of the token page (Livewire\Security\CloudProviderToken\Show). The provider token itself
 * is never sent to the browser.
 */
class CloudTokenController extends Controller
{
    use AnswersWithSecurityPage;

    /**
     * @param  array<string, string>  $errors  the field errors of the form that was sent
     */
    public function index(array $errors = []): Response
    {
        $this->authorize('viewAny', CloudProviderToken::class);

        $canCreate = Gate::allows('create', CloudProviderToken::class);
        $props = [
            'title' => 'Cloud Tokens | Coolify',
            ...SecurityLayout::props(),
            'tokens' => CloudProviderToken::ownedByCurrentTeam()->get()
                ->map(fn (CloudProviderToken $token): array => $this->tokenData($token))
                ->values()
                ->all(),
            'create' => $canCreate ? [
                // CreatesInMountedTeam: the form creates the token only in the team that it was opened for.
                'teamId' => currentTeam()?->id,
                'url' => route('security.cloud-tokens.store', absolute: false),
            ] : null,
        ];
        if ($errors !== []) {
            $props['errors'] = $errors;
        }

        return Inertia::render('Security/CloudTokens', $props);
    }

    /**
     * @param  array<string, string>  $errors
     */
    public function show(string $cloud_token_uuid, array $errors = []): Response
    {
        $token = $this->token($cloud_token_uuid);
        $props = [
            'title' => $token->name.' | Cloud Tokens | Coolify',
            ...SecurityLayout::props(),
            'token' => $this->tokenData($token),
        ];
        if ($errors !== []) {
            $props['errors'] = $errors;
        }

        return Inertia::render('Security/CloudToken', $props);
    }

    /**
     * Livewire CloudProviderTokenForm::addToken(): field errors show below their fields, a token that the provider
     * rejects is an error toast, and an added token closes the dialog (`tokenAdded` flash).
     */
    public function store(Request $request): Response
    {
        $this->authorize('create', CloudProviderToken::class);
        $this->keepPageUrl($request, 'security.cloud-tokens');

        $input = $request->only(['provider', 'token', 'name', 'description']);
        $validator = Validator::make($input, CreateCloudProviderToken::rules(), CreateCloudProviderToken::messages());
        if ($validator->fails()) {
            return $this->index($this->firstErrors($validator->errors()->messages()));
        }

        try {
            $teamId = currentTeam()?->id;
            if ($teamId === null || (int) $request->input('teamId') !== $teamId) {
                throw new \RuntimeException('You switched to another team after this page was opened. Nothing was created. Reload the page and try again.');
            }

            $savedToken = CreateCloudProviderToken::run($input, $teamId);
            if ($savedToken === null) {
                $this->flashToast('error', 'Invalid API token. Please check your token and try again.');

                return $this->index();
            }
        } catch (\Throwable $e) {
            $this->flashToast('error', e($this->errorMessage($e)));

            return $this->index();
        }

        Inertia::flash('tokenAdded', $savedToken->id);
        $this->flashToast('success', 'Cloud provider token added successfully.');

        return $this->index();
    }

    /**
     * Livewire CloudProviderToken\Show::save(), from the edit dialog of the list (`from=list`) or from the token page.
     */
    public function update(Request $request, string $token_uuid): Response
    {
        $token = $this->token($token_uuid);
        $this->authorize('update', $token);
        $fromList = $request->input('from') === 'list';
        $fromList
            ? $this->keepPageUrl($request, 'security.cloud-tokens')
            : $this->keepPageUrl($request, 'security.cloud-tokens.show', ['cloud_token_uuid' => $token->uuid]);

        $input = $request->only(['name', 'description']);
        $validator = Validator::make($input, UpdateCloudProviderToken::rules(), UpdateCloudProviderToken::messages());
        if ($validator->fails()) {
            $errors = $this->firstErrors($validator->errors()->messages());

            return $fromList ? $this->index($errors) : $this->show($token->uuid, $errors);
        }

        UpdateCloudProviderToken::run($token, $input['name'], $input['description'] ?? null);
        $this->flashToast('success', 'Cloud provider token updated.');

        return $fromList ? $this->index() : $this->show($token->uuid);
    }

    /**
     * Livewire CloudProviderToken\Show::validateToken(): a toast with the answer of the provider.
     *
     * @return JsonResponse {toast: {type, title, description}}
     */
    public function check(string $token_uuid): JsonResponse
    {
        $token = $this->token($token_uuid);

        $isValid = CheckCloudProviderToken::run($token);
        [$type, $message] = CheckCloudProviderToken::resultToast($token->provider, $isValid);

        return response()->json(['toast' => ['type' => $type, 'title' => $type === 'success' ? 'Success' : 'Error', 'description' => e($message)]]);
    }

    /**
     * Livewire CloudProviderToken\Show::delete() (components/ui/ModalConfirmation.svelte contract): a token in use is an
     * error toast; after the delete the edit dialog of the list closes and the list reloads, the token page opens the list.
     */
    public function destroy(Request $request, string $token_uuid): JsonResponse
    {
        $token = $this->token($token_uuid);
        $this->authorize('delete', $token);

        $error = DeleteCloudProviderToken::run($token);
        if ($error !== null) {
            return response()->json(['deleted' => false, 'toast' => ['type' => 'error', 'title' => 'Error', 'description' => e($error)]]);
        }

        return response()->json($request->input('from') === 'list'
            ? ['deleted' => true]
            : ['deleted' => true, 'redirect' => route('security.cloud-tokens', absolute: false)]);
    }

    /**
     * Livewire Show::mount(): 404 for a token of another team, 403 without `view`.
     */
    private function token(string $uuid): CloudProviderToken
    {
        $token = CloudProviderToken::ownedByCurrentTeam()->whereUuid($uuid)->first();
        abort_if($token === null, 404);
        abort_unless(Gate::allows('view', $token), 403, 'You do not have permission to view this cloud token.');

        return $token;
    }

    /**
     * @return array<string, mixed>
     */
    private function tokenData(CloudProviderToken $token): array
    {
        return [
            'uuid' => $token->uuid,
            'name' => $token->name,
            'description' => $token->description,
            'provider' => $token->provider,
            // The list badge and the readonly field of the edit form name the provider differently.
            'providerLabel' => $token->provider === 'digitalocean' ? 'DigitalOcean' : ucfirst($token->provider),
            'providerName' => CheckCloudProviderToken::providerName($token->provider),
            'createdAt' => $token->created_at->format('Y-m-d H:i'),
            'canUpdate' => Gate::allows('update', $token),
            'canDelete' => Gate::allows('delete', $token),
            'urls' => [
                'show' => route('security.cloud-tokens.show', ['cloud_token_uuid' => $token->uuid], absolute: false),
                'update' => route('security.cloud-tokens.update', ['token_uuid' => $token->uuid], absolute: false),
                'validate' => route('security.cloud-tokens.validate', ['token_uuid' => $token->uuid], absolute: false),
                'delete' => route('security.cloud-tokens.destroy', ['token_uuid' => $token->uuid], absolute: false),
            ],
        ];
    }
}

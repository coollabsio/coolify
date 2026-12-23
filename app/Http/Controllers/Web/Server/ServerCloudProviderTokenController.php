<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\CloudProviderToken\CreateCloudProviderToken;
use App\Actions\Server\AssignServerCloudProviderToken;
use App\Http\Controllers\Controller;
use App\Models\CloudProviderToken;
use App\Models\Server;
use App\Support\ServerLayout;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the server "Cloud Token" page (Livewire\Server\CloudProviderToken\Show) and of its
 * "+ Add" form (Livewire\Security\CloudProviderTokenForm with a locked provider).
 *
 * Each action answers with the page itself and a toast, like the Livewire events (see StorageController::failed()).
 */
class ServerCloudProviderTokenController extends Controller
{
    public function show(Request $request, string $server_uuid): Response
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();

        return $this->render($request, $server);
    }

    /**
     * Livewire validateToken().
     */
    public function validateToken(Request $request, string $server_uuid): Response
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('update', $server);

        ['providerName' => $providerName] = AssignServerCloudProviderToken::providerOf($server);
        try {
            $result = AssignServerCloudProviderToken::validateCurrent($server, $providerName);
            $this->flash($result['type'], $result['message']);
        } catch (\Throwable $e) {
            $this->flash('error', e($e->getMessage()));
        }

        return $this->answer($request, $server);
    }

    /**
     * Livewire setCloudProviderToken(): the token must belong to the team of the server.
     */
    public function useToken(Request $request, string $server_uuid): Response
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();

        $tokenId = filter_var($request->input('tokenId'), FILTER_VALIDATE_INT, FILTER_NULL_ON_FAILURE);
        $ownedToken = $tokenId === null ? null : CloudProviderToken::where('team_id', $server->team_id)->find($tokenId);
        if (is_null($ownedToken)) {
            $this->flash('error', 'You are not allowed to use this token.');

            return $this->answer($request, $server);
        }

        $this->authorize('update', $server);
        ['providerName' => $providerName] = AssignServerCloudProviderToken::providerOf($server);
        try {
            $error = AssignServerCloudProviderToken::run($server, $ownedToken);
            $error === null
                ? $this->flash('success', "{$providerName} token updated successfully.")
                : $this->flash('error', e($error));
        } catch (\Exception $e) {
            $server->refresh();
            $this->flash('error', e($e->getMessage()));
        }

        return $this->answer($request, $server);
    }

    /**
     * Livewire\Security\CloudProviderTokenForm::addToken() with the provider of the server. The form stays on the
     * team that it was opened for (CreatesInMountedTeam).
     */
    public function storeToken(Request $request, string $server_uuid): Response
    {
        $server = Server::ownedByCurrentTeam()->whereUuid($server_uuid)->firstOrFail();
        $this->authorize('create', CloudProviderToken::class);
        ['provider' => $provider] = AssignServerCloudProviderToken::providerOf($server);

        $input = [
            'provider' => $provider,
            'token' => $request->input('token'),
            'name' => $request->input('name'),
            'description' => $request->input('description'),
        ];
        try {
            Validator::make($input, CreateCloudProviderToken::rules(), CreateCloudProviderToken::messages())->validate();
        } catch (ValidationException $e) {
            // Livewire validate(): the field errors only, without a toast.
            return $this->answer($request, $server, collect($e->errors())->map(fn (array $messages): string => $messages[0])->all());
        }

        try {
            $teamId = currentTeam()?->id;
            if ($teamId === null || (int) $request->input('teamId') !== $teamId) {
                throw new \RuntimeException('You switched to another team after this page was opened. Nothing was created. Reload the page and try again.');
            }

            $savedToken = CreateCloudProviderToken::run($input, $teamId);
            if ($savedToken === null) {
                $this->flash('error', 'Invalid API token. Please check your token and try again.');

                return $this->answer($request, $server);
            }

            Inertia::flash('tokenAdded', $savedToken->id);
            $this->flash('success', 'Cloud provider token added successfully.');
        } catch (\Throwable $e) {
            $this->flash('error', e($e->getMessage()));
        }

        return $this->answer($request, $server);
    }

    /**
     * @param  array<string, string>  $errors
     */
    private function render(Request $request, Server $server, array $errors = []): Response
    {
        ['provider' => $provider, 'providerName' => $providerName] = AssignServerCloudProviderToken::providerOf($server);
        $activeTokenId = $server->cloud_provider_token_id;
        $hasProvider = (bool) ($server->hetzner_server_id || $server->vultr_instance_id || $server->digitalocean_droplet_id || $server->hostinger_virtual_machine_id);
        $canCreate = Gate::allows('create', CloudProviderToken::class);
        $urlParameters = ['server_uuid' => $server->uuid];

        $props = [
            'title' => Str::limit($server->name, 10).' > Cloud Token | Coolify',
            ...ServerLayout::props($server, $request),
            'hasProvider' => $hasProvider,
            'provider' => $provider,
            'providerName' => $providerName,
            'tokens' => $hasProvider ? CloudProviderToken::where('team_id', $server->team_id)
                ->where('provider', $provider)
                ->get()
                ->map(fn (CloudProviderToken $token): array => [
                    'id' => $token->id,
                    'name' => $token->name,
                    'description' => $token->description ?: 'Created '.$token->created_at->diffForHumans(),
                    'active' => $activeTokenId !== null && (int) $activeTokenId === $token->id,
                ])
                ->values()
                ->all() : [],
            'canUpdate' => Gate::allows('update', $server),
            'create' => $canCreate ? ['teamId' => currentTeam()?->id] : null,
            'urls' => [
                'validate' => route('server.cloud-provider-token.validate', $urlParameters, absolute: false),
                'use' => route('server.cloud-provider-token.use', $urlParameters, absolute: false),
                'store' => route('server.cloud-provider-token.store', $urlParameters, absolute: false),
            ],
        ];
        if ($errors !== []) {
            $props['errors'] = $errors;
        }

        return Inertia::render('Server/CloudProviderToken', $props);
    }

    /**
     * The page itself under its own URL (with the query of the page that sent the request, for example ?ui=svelte).
     *
     * @param  array<string, string>  $errors
     */
    private function answer(Request $request, Server $server, array $errors = []): Response
    {
        $referer = (string) $request->headers->get('referer');
        $query = parse_url($referer, PHP_URL_HOST) === $request->getHost() ? parse_url($referer, PHP_URL_QUERY) : null;
        $url = route('server.cloud-provider-token', ['server_uuid' => $server->uuid], absolute: false).($query ? '?'.$query : '');
        Inertia::resolveUrlUsing(fn (): string => $url);

        return $this->render($this->pageRequest($request, $url), $server, $errors);
    }

    /**
     * A GET request of the page, for ServerLayout::props(): it reads the route name and parameters of the request
     * (the server switcher links to the same page of another server).
     */
    private function pageRequest(Request $request, string $url): Request
    {
        $pageRequest = Request::create($url);
        $pageRequest->setUserResolver(fn () => $request->user());
        $route = app('router')->getRoutes()->match($pageRequest);
        $pageRequest->setRouteResolver(fn () => $route);

        return $pageRequest;
    }

    /**
     * The toast of the Livewire `success` and `error` events (layouts/base.blade.php): the title is the type, the
     * message is the description (HTML, sanitized by the toaster).
     */
    private function flash(string $type, string $message): void
    {
        Inertia::flash('toast', ['type' => $type, 'title' => $type === 'success' ? 'Success' : 'Error', 'description' => $message]);
    }
}

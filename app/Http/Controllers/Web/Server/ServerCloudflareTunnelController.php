<?php

namespace App\Http\Controllers\Web\Server;

use App\Actions\IntegrationToken\CreateIntegrationToken;
use App\Actions\Server\ConfigureCloudflared;
use App\Actions\Server\DisableCloudflareTunnel;
use App\Actions\Server\UpdateCloudflared;
use App\Exceptions\DnsRecordConflictException;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Server\Concerns\AnswersWithServerPage;
use App\Http\Controllers\Web\Server\Concerns\AnswersWithToasts;
use App\Models\IntegrationToken;
use App\Models\Server;
use App\Rules\ValidHostname;
use App\Services\CloudflareTunnelService;
use App\Services\IntegrationTokenValidator;
use App\Support\ServerLayout;
use Illuminate\Contracts\Cache\LockTimeoutException;
use Illuminate\Database\Eloquent\Collection;
use Illuminate\Http\Client\ConnectionException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Illuminate\Support\Str;
use Illuminate\Validation\Rule;
use Inertia\Inertia;
use Inertia\Response;
use Spatie\Activitylog\Models\Activity;

/**
 * The Svelte (Inertia) version of the "Cloudflare Tunnel" page of a server (Livewire\Server\CloudflareTunnel).
 * The actions answer JSON with the toasts of the Livewire method; a started setup or update answers its activity
 * (the logs dialog polls it through the server layout activity endpoint). A DNS conflict waits in the session,
 * like the #[Locked] Livewire property, so the client cannot choose the record to replace. Like that property, it
 * survives re-renders of the open page (partial reloads, the token dialog) but not a new visit of the page.
 */
class ServerCloudflareTunnelController extends Controller
{
    use AnswersWithServerPage;
    use AnswersWithToasts;

    /**
     * @param  array<string, string>  $errors  errors of the "Add Cloudflare token" form
     * @param  bool  $rerender  true when an action of the open page answers with the page (the DNS conflict stays)
     */
    public function show(Request $request, string $server_uuid, array $errors = [], bool $rerender = false): Response|RedirectResponse
    {
        // Livewire mount(): firstOrFail() through handleError() answers 404; the Coolify host has no tunnel page.
        $server = $this->server($server_uuid);
        if ($server->isLocalhost()) {
            return redirect()->route('server.show', ['server_uuid' => $server_uuid]);
        }
        $parameters = ['server_uuid' => $server->uuid];
        // Livewire mounts the component again on a page visit, and the #[Locked] conflict is lost.
        $conflict = $rerender || $request->hasHeader('X-Inertia-Partial-Component')
            ? $request->session()->get($this->conflictKey($server))
            : $request->session()->pull($this->conflictKey($server));

        $props = [
            'title' => Str::limit($server->name, 10).' > Cloudflare Tunnel | Coolify',
            ...ServerLayout::props($server, $request),
            'isFunctional' => $server->isFunctional(),
            'canUpdate' => Gate::allows('update', $server),
            'canCreateToken' => Gate::allows('create', IntegrationToken::class),
            'tunnel' => [
                'enabled' => (bool) $server->settings->is_cloudflare_tunnel,
                'managedTunnelName' => filled($server->settings->cloudflare_tunnel_id) ? CloudflareTunnelService::tunnelName($server) : null,
                'hasPreviousIp' => filled($server->ip_previous),
                'port' => $server->port,
            ],
            'tunnelTokens' => $this->tunnelTokens($server)->map(fn (IntegrationToken $token): array => ['value' => $token->id, 'label' => $token->name])->values()->all(),
            'hasCloudflareTokens' => IntegrationToken::query()->where('team_id', $server->team_id)->where('provider', 'cloudflare')->exists(),
            'dnsConflict' => is_array($conflict) ? ['hostname' => $conflict['hostname'], 'current' => $conflict['current']] : null,
            'tokenCreate' => [
                'url' => route('server.cloudflare-tunnel.tokens', $parameters, absolute: false),
                'teamId' => currentTeam()?->id,
                'cloudflareTemplateUrls' => [
                    'dns' => IntegrationToken::cloudflareTokenTemplateUrl(['dns']),
                    'tunnel' => IntegrationToken::cloudflareTokenTemplateUrl(['dns', 'tunnel']),
                ],
            ],
            'urls' => [
                'manual' => route('server.cloudflare-tunnel.manual', $parameters, absolute: false),
                'disable' => route('server.cloudflare-tunnel.disable', $parameters, absolute: false),
                'update' => route('server.cloudflare-tunnel.update', $parameters, absolute: false),
                'automated' => route('server.cloudflare-tunnel.automated', $parameters, absolute: false),
                'api' => route('server.cloudflare-tunnel.api', $parameters, absolute: false),
                'replaceDns' => route('server.cloudflare-tunnel.replace-dns', $parameters, absolute: false),
                'integrationTokens' => route('security.integration-tokens', absolute: false),
            ],
        ];
        if ($errors !== []) {
            $props['errors'] = $errors;
        }

        return Inertia::render('Server/CloudflareTunnel', $props);
    }

    /**
     * Livewire CloudflareTunnel::toggleCloudflareTunnels() ("Disable Cloudflare Tunnel").
     */
    public function disable(Request $request, string $server_uuid, CloudflareTunnelService $tunnels): JsonResponse
    {
        $server = $this->server($server_uuid);
        try {
            $this->authorize('update', $server);
            $toasts = DisableCloudflareTunnel::make()->handle($server, $tunnels);
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return $this->toasts(array_map(fn (array $toast): array => [$toast[0], null, $toast[1]], $toasts));
    }

    /**
     * Livewire CloudflareTunnel::manualCloudflareConfig() ("I configured the tunnel manually").
     */
    public function manual(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($server_uuid);
        try {
            $this->authorize('update', $server);
            $server->assertNotTransferredAway();
            $server->settings->is_cloudflare_tunnel = true;
            $server->settings->save();
            auditLog('ui.server.cloudflare_tunnel.enabled', $this->auditContext($server));
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return $this->toasts([['success', null, 'Cloudflare Tunnel enabled.']]);
    }

    /**
     * Livewire CloudflareTunnel::automatedCloudflareConfig(): an existing tunnel with its tunnel token.
     */
    public function automated(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($server_uuid);
        try {
            $this->authorize('update', $server);
            $server->assertNotTransferredAway();
            // The #[Validate] rules of cloudflare_token and ssh_domain (Livewire validates them on update).
            $request->validate(['cloudflare_token' => ['required', 'string'], 'ssh_domain' => ['required', 'string']]);
            $sshDomain = $this->normalizeSshDomain((string) $request->input('ssh_domain'));
            $activity = ConfigureCloudflared::run($server, (string) $request->input('cloudflare_token'), $sshDomain);
            auditLog('ui.server.cloudflare_tunnel.configuration_started', $this->auditContext($server, ['ssh_domain' => $sshDomain]));
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return $this->toasts([], ['activityId' => $activity->id, 'ssh_domain' => $sshDomain]);
    }

    /**
     * Livewire CloudflareTunnel::updateCloudflareTunnel().
     */
    public function update(Request $request, string $server_uuid): JsonResponse
    {
        $server = $this->server($server_uuid);
        try {
            $this->authorize('update', $server);
            $activity = UpdateCloudflared::run($server);
            auditLog('ui.server.cloudflare_tunnel.update_started', $this->auditContext($server));
        } catch (\Throwable $e) {
            return $this->errorToast($e);
        }

        return $this->toasts([], ['activityId' => $activity->id]);
    }

    /**
     * Livewire CloudflareTunnel::apiCloudflareConfig(): Coolify creates the tunnel with a Cloudflare token. Field
     * errors answer 422 like the Livewire validation; a DNS record on the hostname waits for "Replace DNS record".
     */
    public function api(Request $request, string $server_uuid, CloudflareTunnelService $tunnels): JsonResponse
    {
        $server = $this->server($server_uuid);
        $this->authorize('update', $server);
        $hostname = $this->normalizeSshDomain(is_string($request->input('api_ssh_domain')) ? $request->input('api_ssh_domain') : '');
        $validator = Validator::make(
            ['cloudflare_integration_token_id' => $request->input('cloudflare_integration_token_id'), 'api_ssh_domain' => $hostname],
            ['cloudflare_integration_token_id' => ['required', 'integer'], 'api_ssh_domain' => ['required', 'string', new ValidHostname]],
            [],
            ['cloudflare_integration_token_id' => 'Cloudflare token', 'api_ssh_domain' => 'SSH hostname'],
        );
        if ($validator->fails()) {
            return $this->toasts([], ['api_ssh_domain' => $hostname, 'errors' => collect($validator->errors()->messages())->map(fn (array $messages): string => $messages[0])->all()]);
        }

        $token = $this->tunnelTokens($server)->firstWhere('id', (int) $request->input('cloudflare_integration_token_id'));
        if ($token === null) {
            return $this->toasts([], ['api_ssh_domain' => $hostname, 'errors' => ['cloudflare_integration_token_id' => 'Select a Cloudflare token of this server team with the Cloudflare Tunnel capability.']]);
        }

        $request->session()->forget($this->conflictKey($server));

        return $this->startApiSetup($request, $server, $tunnels, $token, $hostname, ['api_ssh_domain' => $hostname]);
    }

    /**
     * Livewire CloudflareTunnel::replaceDnsAndConfigure(): the conflict that the last setup found, from the session.
     */
    public function replaceDns(Request $request, string $server_uuid, CloudflareTunnelService $tunnels): JsonResponse
    {
        $server = $this->server($server_uuid);
        $this->authorize('update', $server);
        $conflict = $request->session()->pull($this->conflictKey($server));
        $token = is_array($conflict) ? $this->tunnelTokens($server)->firstWhere('id', $conflict['token_id']) : null;
        if (! is_array($conflict) || $token === null) {
            return $this->toasts([['error', null, 'The DNS conflict is no longer available. Set up the tunnel again.']], ['dnsConflict' => null]);
        }

        return $this->startApiSetup($request, $server, $tunnels, $token, $conflict['hostname'], [], $conflict);
    }

    /**
     * Livewire IntegrationTokenForm::addToken() in the "Add Cloudflare token" dialog (components/security/
     * IntegrationTokenCreateForm.svelte posts here). Answers with this page: field errors, or the
     * `integrationTokenAdded` flash that closes the dialog.
     */
    public function storeToken(Request $request, string $server_uuid, IntegrationTokenValidator $validator): Response|RedirectResponse
    {
        $this->authorize('create', IntegrationToken::class);
        $provider = $request->input('provider');
        $metadata = $request->input('metadata');
        $input = [
            'provider' => $provider,
            'name' => $request->input('name'),
            'token' => $request->input('token'),
            'capabilities' => $request->input('capabilities'),
            'metadata' => is_array($metadata) ? collect($metadata)->only(['base_url', 'client_id', 'namespace', 'timeout'])->filter(fn ($value) => is_scalar($value))->map(fn ($value) => (string) $value)->all() : [],
            'automaticDns' => $request->boolean('automaticDns'),
            'proxiedDns' => $request->boolean('proxiedDns'),
        ];
        $rules = CreateIntegrationToken::rules(is_string($provider) ? $provider : '') + [
            'automaticDns' => ['boolean'],
            'proxiedDns' => ['boolean'],
        ];
        // This dialog has no `Environment access` setting, so a secret manager token would get access to all environments.
        $rules['provider'][] = Rule::notIn(IntegrationToken::SECRET_MANAGER_PROVIDERS);
        $validation = Validator::make($input, $rules, CreateIntegrationToken::messages());
        $page = $this->pageRequest($request, 'server.cloudflare-tunnel');
        if ($validation->fails()) {
            return $this->show($page, $server_uuid, collect($validation->errors()->messages())->map(fn (array $messages): string => $messages[0])->all(), rerender: true);
        }
        $validated = $validation->validated();

        try {
            $teamId = currentTeam()?->id;
            if ($teamId === null || (int) $request->input('teamId') !== $teamId) {
                throw new \RuntimeException('You switched to another team after this page was opened. Nothing was created. Reload the page and try again.');
            }
            $integrationToken = CreateIntegrationToken::run(
                $teamId,
                $validated['provider'],
                $validated['name'],
                $validated['token'],
                $validated['capabilities'],
                data_get($validated, 'metadata', []),
                $validated['automaticDns'],
                $validated['proxiedDns'],
            );
            auditLog('ui.integration_token.created', [
                'team_id' => $teamId,
                'integration_token_uuid' => $integrationToken->uuid,
                'integration_token_name' => $integrationToken->name,
                'provider' => $integrationToken->provider,
            ]);
        } catch (ConnectionException) {
            $this->flashToast('error', e($validator->connectionErrorMessage($validated['provider'])));

            return $this->show($page, $server_uuid, rerender: true);
        } catch (\Throwable $e) {
            $this->flashToast('error', e($e->getMessage()));

            return $this->show($page, $server_uuid, rerender: true);
        }

        Inertia::flash('integrationTokenAdded', true);
        $this->flashToast('success', 'Integration token added successfully.');

        return $this->show($page, $server_uuid, rerender: true);
    }

    /**
     * @param  array<string, mixed>  $data
     * @param  array{record_id: string, current: string}|null  $confirmedConflict
     */
    private function startApiSetup(Request $request, Server $server, CloudflareTunnelService $tunnels, IntegrationToken $token, string $hostname, array $data, ?array $confirmedConflict = null): JsonResponse
    {
        try {
            /** @var Activity $activity */
            $activity = $tunnels->setUp($server, $token, $hostname, $confirmedConflict);
            auditLog('ui.server.cloudflare_tunnel.api_configuration_started', $this->auditContext($server, [
                'ssh_domain' => $hostname,
                'integration_token_uuid' => $token->uuid,
            ]));
        } catch (DnsRecordConflictException $e) {
            $conflict = [
                'record_id' => $e->providerRecordId,
                'current' => $e->currentValue,
                'hostname' => $hostname,
                'token_id' => $token->id,
            ];
            $request->session()->put($this->conflictKey($server), $conflict);

            return $this->toasts([], [...$data, 'dnsConflict' => ['hostname' => $hostname, 'current' => $e->currentValue]]);
        } catch (LockTimeoutException) {
            return $this->toasts([['error', null, e("Another DNS change for {$hostname} is in progress. Try again in a few seconds.")]], [...$data, 'dnsConflict' => null]);
        } catch (\Throwable $e) {
            return $this->errorToast($e, [...$data, 'dnsConflict' => null]);
        }

        return $this->toasts([], [...$data, 'dnsConflict' => null, 'activityId' => $activity->id]);
    }

    private function server(string $uuid): Server
    {
        return Server::ownedByCurrentTeam()->whereUuid($uuid)->firstOrFail();
    }

    private function conflictKey(Server $server): string
    {
        return "cloudflare-tunnel-dns-conflict.{$server->uuid}";
    }

    /**
     * Cloudflare tokens of the server's team (not the session team) that can manage tunnels.
     *
     * @return Collection<int, IntegrationToken>
     */
    private function tunnelTokens(Server $server): Collection
    {
        return IntegrationToken::query()
            ->where('team_id', $server->team_id)
            ->where('provider', 'cloudflare')
            ->orderBy('name')
            ->get()
            ->filter(fn (IntegrationToken $token): bool => $token->hasCapability('tunnel'))
            ->values();
    }

    private function normalizeSshDomain(string $domain): string
    {
        return str($domain)->replace(['https://', 'http://'], '')->replace('/', '')->trim()->lower()->value();
    }

    /**
     * @param  array<string, mixed>  $context
     * @return array<string, mixed>
     */
    private function auditContext(Server $server, array $context = []): array
    {
        return array_merge([
            'team_id' => $server->team_id,
            'server_uuid' => $server->uuid,
            'server_name' => $server->name,
        ], $context);
    }
}

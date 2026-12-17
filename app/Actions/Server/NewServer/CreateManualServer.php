<?php

namespace App\Actions\Server\NewServer;

use App\Enums\ProxyTypes;
use App\Enums\ServerRole;
use App\Models\Server;
use App\Models\Team;
use App\Rules\ValidServerIp;
use App\Support\ValidationPatterns;
use Illuminate\Validation\Rule;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * "Connect a server" with its IP address or domain (Livewire\Server\New\ByIp and the Svelte page
 * Web\Server\ServerCreateController). The caller validates the input with rules() and authorizes `create` on Server.
 */
class CreateManualServer
{
    use AsAction;
    use PreparesNewServer;

    /**
     * @return array<string, mixed>
     */
    public static function rules(int $teamId): array
    {
        return [
            'private_key_id' => ['nullable', 'integer', Rule::exists('private_keys', 'id')->where('team_id', $teamId)],
            'new_private_key_name' => 'nullable|string',
            'new_private_key_description' => 'nullable|string',
            'new_private_key_value' => 'nullable|string',
            'name' => ValidationPatterns::nameRules(),
            'description' => ValidationPatterns::descriptionRules(),
            'ip' => ['required', 'string', new ValidServerIp],
            'user' => ValidationPatterns::serverUsernameRules(),
            'port' => 'required|integer|between:1,65535',
            'server_role' => ['required', 'in:deployment,build,both'],
        ];
    }

    /**
     * @return array<string, string>
     */
    public static function messages(): array
    {
        return array_merge(ValidationPatterns::combinedMessages(), [
            'private_key_id.integer' => 'The Private Key field must be an integer.',
            'private_key_id.nullable' => 'The Private Key field is optional.',
            'private_key_id.exists' => 'The selected Private Key is invalid.',
            'new_private_key_name.string' => 'The Private Key Name must be a string.',
            'new_private_key_description.string' => 'The Private Key Description must be a string.',
            'new_private_key_value.string' => 'The Private Key Value must be a string.',
            'ip.required' => 'The IP Address/Domain is required.',
            'ip.string' => 'The IP Address/Domain must be a string.',
            'user.required' => 'The User field is required.',
            'user.string' => 'The User field must be a string.',
            ...ValidationPatterns::serverUsernameMessages(),
            'port.required' => 'The Port field is required.',
            'port.integer' => 'The Port field must be an integer.',
            'port.between' => 'The Port field must be between 1 and 65535.',
            'server_role.required' => 'The Server Role field is required.',
            'server_role.in' => 'The selected Server Role is invalid.',
        ]);
    }

    /**
     * @param  array{name: string, description: ?string, ip: string, user: string, port: int, private_key_id: ?int, server_role: string}  $input  validated with rules()
     *
     * @throws NewServerRejected when the SSH endpoint is in use, no private key is selected, or the team has no free server
     */
    public function handle(array $input, int $teamId, bool $scanImages): Server
    {
        $ip = Server::normalizeIp($input['ip']);
        if (Server::sshEndpointInUse($ip, $input['port'])) {
            throw new NewServerRejected('A server with this IP/Domain and SSH port already exists.');
        }

        if (is_null($input['private_key_id'])) {
            throw new NewServerRejected('You must select a private key');
        }
        if (Team::serverLimitReached()) {
            throw new NewServerRejected('You have reached the server limit for your subscription.');
        }
        $payload = [
            'name' => $input['name'],
            'description' => $input['description'],
            'ip' => $ip,
            'user' => $input['user'],
            'port' => $input['port'],
            'team_id' => $teamId,
            'private_key_id' => $input['private_key_id'],
        ];
        if ($input['server_role'] === ServerRole::BUILD->value) {
            data_forget($payload, 'proxy');
        }
        $server = Team::createServerWithinLimit($teamId, $payload);
        $server->proxy->set('status', 'exited');
        $server->proxy->set('type', ProxyTypes::TRAEFIK->value);
        $server->save();
        $server->settings->server_role = ServerRole::from($input['server_role']);
        $server->settings->is_build_server = $input['server_role'] === ServerRole::BUILD->value;
        $server->settings->save();
        $this->applyImageScanning($server, $scanImages);

        return $server;
    }
}

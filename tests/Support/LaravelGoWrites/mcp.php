<?php

use App\Mcp\Tools\CoolifyHelp;
use App\Models\GithubApp;
use App\Models\InstanceSettings;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Mcp;

/*
 * The protocol of the MCP server: transport, access, discovery, prompts, resources and errors.
 */
return [
    'fixtures' => Mcp::fixtures(...),
    'run' => function (object $f, Calls $call): void {
        $mcp = new Mcp($call);
        $post = fn (string $body, int $status = 200, string $role = 'root', array $headers = []) => $call('POST', '/mcp', $body, $status, $role, $headers + Mcp::HEADERS);

        // The tools of each kind of token, with their schemas.
        foreach (['root', 'read', 'reader', 'write', 'writer', 'deploy', 'memberReader', 'granted', 'foreign', 'instance', 'scoped', 'scopedResource', 'server'] as $role) {
            $mcp->rpc('tools/list', role: $role, status: 200);
            $mcp->ok('coolify_help', [], $role === 'write' || $role === 'deploy' ? 'read' : $role);
        }
        GithubApp::forceCreate(['uuid' => 'store-github', 'name' => 'Store', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'team_id' => $f->team->id]);
        $mcp->rpc('tools/list', role: 'read');

        // Handshake, discovery and lists.
        foreach (['2025-11-25', '2025-06-18', '2025-03-26', '2024-11-05', null] as $version) {
            $mcp->rpc('initialize', ['protocolVersion' => $version, 'capabilities' => (object) [], 'clientInfo' => ['name' => 'Parity', 'version' => '1']]);
        }
        $post('{"jsonrpc":"2.0","method":"notifications/initialized"}', 202);
        $mcp->rpc('ping');
        $mcp->rpc('server/discover');
        $mcp->rpc('prompts/list');
        $mcp->rpc('resources/list');
        $mcp->rpc('resources/templates/list');
        $mcp->rpc('subscriptions/listen');
        $mcp->rpc('completion/complete', ['ref' => ['type' => 'ref/prompt', 'name' => 'x'], 'argument' => ['name' => 'uuid', 'value' => 's']], 404);

        // Pages.
        $page = $mcp->rpc('tools/list', ['per_page' => 40]);
        $next = $mcp->rpc('tools/list', ['per_page' => 40, 'cursor' => $page['result']['nextCursor']]);
        $mcp->rpc('tools/list', ['per_page' => 40, 'cursor' => $next['result']['nextCursor']]);
        $mcp->rpc('tools/list', ['per_page' => 1000, 'cursor' => 'nonsense']);
        $mcp->rpc('tools/list', ['cursor' => base64_encode('{"offset":-4}'), 'per_page' => 1]);
        $mcp->rpc('tools/list', ['cursor' => base64_encode('{"offset":4000}')]);
        foreach ([['cursor' => 1], ['per_page' => 0], ['per_page' => '5'], ['per_page' => '0', 'cursor' => []], ['per_page' => 1.5], ['per_page' => []], ['per_page' => 'many'], ['per_page' => false]] as $params) {
            $mcp->rpc('tools/list', $params, 400);
        }

        // Prompts.
        $mcp->rpc('prompts/get', ['name' => 'troubleshoot_application', 'arguments' => ['uuid' => $f->application->uuid]]);
        $mcp->rpc('prompts/get', ['name' => 'troubleshoot_application']);
        $mcp->rpc('prompts/get', ['name' => 'explain_failed_deploy', 'arguments' => ['deployment_uuid' => 'abc', 'application_uuid' => 'def']]);
        $mcp->rpc('prompts/get', ['name' => 'explain_failed_deploy', 'arguments' => ['application_uuid' => 'def']]);
        $mcp->rpc('prompts/get', ['name' => 'explain_failed_deploy', 'arguments' => ['application_uuid' => 5]]);
        $mcp->rpc('prompts/get', ['name' => 'other'], 400);
        $mcp->rpc('prompts/get', [], 400);
        $mcp->rpc('prompts/get', ['name' => 5], 400);

        // Resources that do not exist. The case mcp_reads reads the others.
        $mcp->rpc('resources/read', ['uri' => 'coolify://nothing/x'], 400);
        $mcp->rpc('resources/read', [], 400);
        $mcp->rpc('resources/read', ['uri' => ['x']], 400);

        // Tools: unknown, hidden and without a name.
        $mcp->rpc('tools/call', ['name' => 'drop_everything'], 400);
        $mcp->rpc('tools/call', ['name' => 'control', 'arguments' => (object) []], 400, 'read');
        $mcp->rpc('tools/call', ['name' => 'list_servers', 'arguments' => (object) []], 400, 'scoped');
        $mcp->rpc('tools/call', [], 400);
        $mcp->rpc('tools/call', ['name' => ''], 400);
        $mcp->rpc('tools/call', ['name' => 5], 400);
        $mcp->rpc('tools/call', ['name' => 'coolify_help', 'arguments' => [1, 2]], 400);
        $mcp->rpc('tools/call', ['name' => 'coolify_help', 'arguments' => null], 400);
        $mcp->error('coolify_help', [], 'Missing required permissions: read', 'deploy');

        // Help.
        foreach (array_keys(CoolifyHelp::RECIPES) as $topic) {
            $mcp->ok('coolify_help', ['topic' => $topic]);
        }
        $mcp->ok('coolify_help', ['topic' => 'deploy_app_from_git'], 'read');
        $mcp->ok('coolify_help', ['search' => ' Env ']);
        $mcp->ok('coolify_help', ['search' => 'nothing matches this']);
        $mcp->error('coolify_help', ['topic' => 'nope'], 'Unknown topic');
        $mcp->error('coolify_help', ['topic' => ['x']], 'Unknown topic');
        $mcp->error('coolify_help', ['search' => ' '], 'search must be');
        $mcp->error('coolify_help', ['search' => 5], 'search must be');

        // Messages that are no request.
        foreach (['', '{', 'null', '5', '[]', '[1]', '{}', '{"id":1}', '{"jsonrpc":"2.0","id":null,"method":"ping"}', '{"jsonrpc":"1.0","id":"a","method":"ping"}',
            '{"jsonrpc":"2.0","id":"a","method":5}', '{"jsonrpc":"2.0","id":"a/ü"}', '{"jsonrpc":"2.0","id":1,"method":"ping","params":[1]}', '{"jsonrpc":"2.0","id":1,"method":"ping","params":null}',
            '{"jsonrpc":"2.0"}', '{"jsonrpc":"2.0","method":"ping","params":[1]}'] as $body) {
            $post($body, 400);
        }
        $post('{"jsonrpc":"2.0","id":1,"method":"ping","params":[]}');
        $post('{"jsonrpc":"2.0","id":"ü/1","method":"nope/method"}', 404);

        // Clients of the newest protocol repeat the message in headers and _meta.
        $meta = ['io.modelcontextprotocol/protocolVersion' => '2026-07-28', 'io.modelcontextprotocol/clientCapabilities' => (object) []];
        $headers = ['MCP-Protocol-Version' => '2026-07-28'];
        foreach (['tools/list', 'server/discover', 'prompts/list', 'resources/list', 'resources/templates/list', 'subscriptions/listen'] as $method) {
            $mcp->rpc($method, ['_meta' => $meta], headers: $headers + ['Mcp-Method' => $method]);
        }
        $mcp->rpc('tools/list', ['_meta' => $meta, 'requestState' => 'x'], headers: $headers + ['Mcp-Method' => 'tools/list']);
        $mcp->rpc('ping', ['_meta' => $meta], 404, headers: $headers + ['Mcp-Method' => 'ping']);
        $help = ['_meta' => $meta, 'name' => 'coolify_help', 'arguments' => ['topic' => 'configure_dns']];
        $call_headers = $headers + ['Mcp-Method' => 'tools/call'];
        $mcp->rpc('tools/call', $help, headers: $call_headers + ['Mcp-Name' => 'coolify_help']);
        $mcp->rpc('tools/call', $help, headers: $call_headers + ['Mcp-Name' => '=?base64?'.base64_encode('coolify_help').'?=']);
        $mcp->rpc('tools/call', $help, 400, headers: $call_headers + ['Mcp-Name' => '=?base64?***?=']);
        $mcp->rpc('tools/call', $help, 400, headers: $call_headers + ['Mcp-Name' => 'deploy']);
        $mcp->rpc('tools/call', $help, 400, headers: $call_headers);
        $mcp->rpc('tools/call', $help, 400, headers: $headers);
        $mcp->rpc('tools/call', $help, 400, headers: $headers + ['Mcp-Method' => 'tools/list']);
        $mcp->rpc('tools/call', $help, 400);
        $mcp->rpc('tools/list', ['_meta' => ['io.modelcontextprotocol/protocolVersion' => '2030-01-01'] + $meta], 400, headers: ['MCP-Protocol-Version' => '2030-01-01', 'Mcp-Method' => 'tools/list']);
        $mcp->rpc('tools/list', ['_meta' => ['io.modelcontextprotocol/protocolVersion' => '2026-07-28']], 400, headers: $headers + ['Mcp-Method' => 'tools/list']);
        $mcp->rpc('tools/list', ['_meta' => ['io.modelcontextprotocol/clientCapabilities' => (object) []]], 400, headers: $headers + ['Mcp-Method' => 'tools/list']);
        $mcp->rpc('tools/list', headers: ['MCP-Protocol-Version' => '2025-06-18']);
        $mcp->rpc('tools/list', status: 400, headers: ['MCP-Protocol-Version' => '2026-07-28']);
        $mcp->rpc('tools/list', status: 400, headers: ['MCP-Protocol-Version' => '1999-01-01']);

        // Browsers of other sites.
        foreach (['http://localhost:9999', 'HTTPS://127.0.0.1', 'http://[::1]:5', rtrim(config('app.url'), '/')] as $origin) {
            $mcp->rpc('ping', headers: ['Origin' => $origin]);
        }
        foreach (['https://evil.example', 'null', 'ftp://localhost', 'https://localhost.evil.example'] as $origin) {
            $mcp->rpc('ping', status: 403, headers: ['Origin' => $origin]);
        }
        $call('GET', '/mcp', null, 405);
        $call('DELETE', '/mcp', null, 405, 'anonymous');
        $call('GET', '/mcp', null, 403, headers: ['Origin' => 'https://evil.example']);

        // Access.
        $mcp->rpc('tools/list', status: 401, role: 'anonymous');
        $mcp->rpc('tools/list', role: 'member'); // A token with more access than its owner.
        $mcp->rpc('tools/list', status: 401, role: 'anonymous', headers: ['Authorization' => 'Bearer 1|wrong']);
        $f->team->members()->updateExistingPivot($f->granted->id, ['access' => null]);
        $mcp->rpc('tools/list', role: 'granted'); // The owner lost the access of the token.
        $f->team->members()->detach($f->member->id);
        $mcp->rpc('tools/list', status: 401, role: 'member');
        InstanceSettings::query()->whereKey(0)->update(['allowed_ips' => '10.9.9.9']);
        $mcp->rpc('tools/list', status: 403);
        $mcp->rpc('tools/list', status: 403, role: 'anonymous');
        InstanceSettings::query()->whereKey(0)->update(['allowed_ips' => '127.0.0.1']);
        $mcp->rpc('ping');
        $f->team->forceFill(['is_mcp_server_enabled' => false])->save();
        $mcp->rpc('ping', status: 403);
        $mcp->rpc('ping', role: 'foreign');
        InstanceSettings::query()->whereKey(0)->update(['is_mcp_server_enabled' => false]);
        $mcp->rpc('ping', status: 404, role: 'foreign');
        $mcp->rpc('ping', status: 404, role: 'anonymous');
        $post('{', 404);
    },
];

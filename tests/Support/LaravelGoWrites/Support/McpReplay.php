<?php

namespace Tests\Support\LaravelGoWrites\Support;

use App\Mcp\Servers\CoolifyServer;
use App\Mcp\Tools\RestActionTool;
use App\Models\InstanceSettings;
use App\Models\Team;
use Illuminate\Support\Str;

/**
 * With LARAVEL_GO_MCP=<file>, a request of a case file to an API route goes to the MCP tool that has an action for this
 * route. So each API case also compares its tools. The file gets one line for each used action.
 */
final class McpReplay
{
    /** @var array{tool: string, action: string, resource: string|null}|null */
    private static ?array $sent = null;

    public static function on(): bool
    {
        return (bool) getenv('LARAVEL_GO_MCP');
    }

    public static function enable(): void
    {
        InstanceSettings::query()->whereKey(0)->update(['is_mcp_server_enabled' => true]);
        Team::query()->update(['is_mcp_server_enabled' => true]);
    }

    /**
     * The body of the tools/call request, or null when no tool has an action for the route.
     */
    public static function request(string $method, string $path, ?string $body): ?string
    {
        self::$sent = null;
        $query = [];
        parse_str((string) parse_url($path, PHP_URL_QUERY), $query);
        $data = in_array($method, ['GET', 'DELETE'], true) || (string) $body === '' ? $query : json_decode($body);
        if (! self::on() || ! is_array($data) && ! is_object($data) || is_array($data) && $data !== [] && array_is_list($data)) {
            return null;
        }
        foreach (self::actions() as $action) {
            if ($action['method'] === $method && preg_match($action['pattern'], (string) parse_url($path, PHP_URL_PATH), $match)) {
                self::$sent = $action;
                $arguments = ['action' => $action['action'], 'resource' => $action['resource'], ...array_map(rawurldecode(...), array_filter($match, is_string(...), ARRAY_FILTER_USE_KEY)), 'data' => $data ?: (object) [], 'confirm' => true];

                return json_encode(['jsonrpc' => '2.0', 'id' => 7, 'method' => 'tools/call', 'params' => ['name' => $action['tool'], 'arguments' => $arguments]], JSON_THROW_ON_ERROR);
            }
        }

        return null;
    }

    /**
     * The payload of the reply, in the form of the API response.
     */
    public static function payload(string $raw): mixed
    {
        $result = json_decode($raw, true)['result'] ?? [];
        $outcome = ($result['isError'] ?? null) === false ? 'success' : 'refused';
        file_put_contents((string) getenv('LARAVEL_GO_MCP'), implode(' ', [self::$sent['tool'], self::$sent['action'], self::$sent['resource'] ?? '-', $outcome])."\n", FILE_APPEND);

        return $outcome === 'success' ? json_decode($result['content'][0]['text'], true)['data'] ?? null : null;
    }

    /**
     * @return list<array{tool: string, action: string, resource: string|null, method: string, pattern: string}>
     */
    private static function actions(): array
    {
        static $actions = null;
        if ($actions !== null) {
            return $actions;
        }
        $actions = [];
        foreach (CoolifyServer::TOOLS as $class) {
            $tool = is_subclass_of($class, RestActionTool::class) ? app($class) : null;
            foreach ($tool === null ? [] : (fn (): array => $this->actions())->call($tool) as $action => $spec) {
                foreach ($spec['paths'] ?? ['' => $spec['path']] as $resource => $path) {
                    $pattern = '#^/api/v1/'.preg_replace('/\\\\\{(\w+)\\\\\}/', '(?<$1>[^/]+)', preg_quote(Str::ltrim($path, '/'), '#')).'$#';
                    $actions[] = ['tool' => $tool->name(), 'action' => $action, 'resource' => $resource ?: null, 'method' => $spec['method'], 'pattern' => $pattern];
                }
            }
        }

        return $actions;
    }
}

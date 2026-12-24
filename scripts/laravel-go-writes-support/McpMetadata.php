<?php

namespace Scripts\LaravelGoWrites;

use App\Mcp\Servers\CoolifyServer;
use App\Mcp\Tools\CoolifyHelp;
use App\Mcp\Tools\RestActionTool;
use Laravel\Mcp\Server;
use Laravel\Mcp\Server\Contracts\HasUriTemplate;
use Laravel\Mcp\Server\Primitive;
use Laravel\Mcp\Server\Tool;
use Laravel\Mcp\Server\Transport\FakeTransporter;
use ReflectionClass;

/**
 * Describes the MCP server for backend/internal/mcp/server.json: every tool with its schema, prompts, resources, and the
 * lists that decide which tools a token sees. It reads non-public members, so it is a generator and not a test.
 */
final class McpMetadata
{
    private const FLAGS = JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR;

    public static function json(): string
    {
        $server = new CoolifyServer(new FakeTransporter);
        $defaults = (new ReflectionClass(CoolifyServer::class))->getDefaultProperties();
        $describe = fn (string $class): array => app($class)->toArray();
        $primitives = collect($defaults['resources'])->groupBy(fn (string $class): string => is_subclass_of($class, HasUriTemplate::class) ? 'templates' : 'resources');
        // One tool on each line keeps the diff of a changed tool small.
        $tools = collect(CoolifyServer::TOOLS)->map(fn (string $class): string => json_encode(self::tool(app($class), $class), self::FLAGS))->implode(",\n");
        $rest = json_encode([
            'server' => ['name' => $defaults['name'], 'version' => $defaults['version']],
            'instructions' => $defaults['instructions'],
            'capabilities' => $defaults['capabilities'],
            'cacheable' => Server::CACHEABLE_METHODS,
            'default_page' => $server->defaultPaginationLength,
            'max_page' => $server->maxPaginationLength,
            'prompts' => array_map($describe, $defaults['prompts']),
            'resources' => $primitives->get('resources')->map($describe)->all(),
            'templates' => $primitives->get('templates')->map($describe)->all(),
            'sensitive_keys' => (new ReflectionClass(CoolifyHelp::class))->getDefaultProperties()['sensitiveKeys'],
            'recipes' => CoolifyHelp::RECIPES,
            'start_here' => (new ReflectionClass(CoolifyHelp::class))->getConstant('START_HERE'),
        ], self::FLAGS | JSON_PRETTY_PRINT);

        return substr($rest, 0, -2).",\n    \"tools\": [\n$tools\n    ]\n}\n";
    }

    /**
     * A tool of REST actions has a schema that depends on the abilities of the token, so Go builds it.
     *
     * @return array<string, mixed>
     */
    private static function tool(Tool $tool, string $class): array
    {
        $out = ['team_level' => in_array($class, CoolifyServer::TEAM_LEVEL_TOOLS, true), 'server_scope' => in_array($class, CoolifyServer::SERVER_SCOPE_TOOLS, true)];
        $definition = $tool->toArray();
        if ($tool instanceof RestActionTool) {
            unset($definition['inputSchema']);
            $out['rest'] = [
                'actions' => array_map(null, array_keys($actions = self::call($tool, 'actions')), array_values($actions)),
                'params' => array_map(null, array_keys($params = self::call($tool, 'pathParams')), array_values($params)),
                'data' => self::call($tool, 'dataDescription'),
            ];
        }

        return ['definition' => $definition] + $out;
    }

    private static function call(Primitive $primitive, string $method): mixed
    {
        return (new ReflectionClass($primitive))->getMethod($method)->invoke($primitive);
    }
}

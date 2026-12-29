<?php

namespace Tests\Support\LaravelGoWrites\Support;

use App\Mcp\Servers\CoolifyServer;
use App\Mcp\Tools\RestActionTool;
use App\Models\InstanceSettings;
use Illuminate\Support\Facades\DB;
use RuntimeException;

/**
 * Calls the MCP server in a case file.
 */
final class Mcp
{
    public const HEADERS = ['Accept' => 'application/json, text/event-stream'];

    /** The tools of the workers, which only an instance admin sees. PHP does not have them. */
    private const ONLY_GO = ['list_workers', 'manage_workers', 'manage_failed_jobs'];

    /** Tools whose Go port reads the record from its API route. */
    private const ROUTE_PAYLOADS = ['list_backup_executions', 'get_application', 'get_database', 'get_service', 'get_server', 'deploy', 'get_traffic_analytics'];

    public function __construct(private readonly Calls $call) {}

    /**
     * The tools that are not a list of REST actions. Their text is compared byte for byte.
     *
     * @return list<string>
     */
    public static function ownPayloads(): array
    {
        static $names;

        return $names ??= collect(CoolifyServer::TOOLS)->reject(fn (string $class): bool => is_subclass_of($class, RestActionTool::class))
            ->map(fn (string $class): string => app($class)->name())->values()->all();
    }

    /** Only Go does this when it detaches a destination, so only its text of the action says it. */
    public const string ONLY_GO_TEXT = '; cancels its deployments and stops its containers';

    /**
     * Leaves the tools and the text that only Go has out of tools/list and coolify_help.
     */
    public static function withoutGoTools(mixed $body): void
    {
        if (is_array($body->result->tools ?? null)) {
            $body->result->tools = array_values(array_filter($body->result->tools, fn (object $tool): bool => ! in_array($tool->name, self::ONLY_GO, true)));
            foreach ($body->result->tools as $tool) {
                if (is_string($tool->inputSchema->properties->action->description ?? null)) {
                    $tool->inputSchema->properties->action->description = str_replace(self::ONLY_GO_TEXT, '', $tool->inputSchema->properties->action->description);
                }
            }
        }
        if (is_string($body->result->content[0]->text ?? null)) {
            $tool = '"(?:'.implode('|', self::ONLY_GO).')":"(?:[^"\\\\]|\\\\.)*"';
            $body->result->content[0]->text = preg_replace("~,$tool|$tool,?~", '', $body->result->content[0]->text);
        }
    }

    /**
     * Turns the MCP server on, and the REST API off: MCP does not need it. Adds the tokens that only MCP cases use.
     */
    public static function fixtures(object $f): void
    {
        InstanceSettings::query()->whereKey(0)->update(['is_api_enabled' => false, 'is_mcp_server_enabled' => true]);
        foreach ([$f->team, $f->other->team, $f->root] as $team) {
            $team->forceFill(['is_mcp_server_enabled' => true])->save();
        }
        $levels = ['read', 'write', 'deploy', 'delete'];
        foreach ([
            'memberReader' => [['read'], null],
            'reader' => [['read', 'read:sensitive'], null],
            'writer' => [['read', 'write'], null],
            'server' => [$levels, [['scope' => 'server', 'uuid' => $f->server->uuid], ['scope' => 'project', 'uuid' => $f->project->uuid]]],
        ] as $role => [$abilities, $scopes]) {
            $token = ($role === 'memberReader' ? $f->member : $f->user)->createToken($role, $abilities, teamId: $f->team->id);
            if ($scopes !== null) {
                $token->accessToken->update(['scopes' => $scopes]);
            }
            $f->tokens[$role] = $token->plainTextToken;
        }
    }

    /**
     * Stores the rows in the order of their ids. PHP reads some lists without an order, and Go orders them by id.
     */
    public static function orderRows(): void
    {
        foreach (DB::select("SELECT tablename, indexname FROM pg_indexes WHERE schemaname = 'public' AND indexname = tablename || '_pkey'") as $table) {
            DB::statement("CLUSTER \"$table->tablename\" USING \"$table->indexname\"");
        }
    }

    /**
     * One JSON-RPC request of a client that did the initialize handshake.
     */
    public function rpc(string $method, ?array $params = null, int $status = 200, string $role = 'root', array $headers = []): mixed
    {
        return ($this->call)('POST', '/mcp', ['jsonrpc' => '2.0', 'id' => 7, 'method' => $method] + ($params === null ? [] : ['params' => $params ?: (object) []]), $status, $role, $headers + self::HEADERS);
    }

    /**
     * Calls a tool that must succeed, and returns its payload.
     */
    public function ok(string $tool, array $arguments = [], string $role = 'root'): mixed
    {
        return $this->tool($tool, $arguments, $role, false);
    }

    /**
     * Calls a tool that must refuse. The text must contain $message.
     */
    public function error(string $tool, array $arguments, string $message, string $role = 'root'): void
    {
        $text = $this->tool($tool, $arguments, $role, true);
        if (! str_contains($text, $message) && $this->call->failures === []) {
            throw new RuntimeException("$tool replied \"$text\", the case expects \"$message\".");
        }
    }

    private function tool(string $tool, array $arguments, string $role, bool $error): mixed
    {
        $this->call->openToolText = ! in_array($tool, self::ownPayloads(), true) || in_array($tool, self::ROUTE_PAYLOADS, true);
        try {
            $reply = $this->rpc('tools/call', ['name' => $tool, 'arguments' => $arguments ?: (object) []], role: $role);
        } finally {
            $this->call->openToolText = false;
        }
        $result = $reply['result'] ?? null;
        $text = $result['content'][0]['text'] ?? '';
        if (($result['isError'] ?? null) !== $error) {
            if ($this->call->failures !== []) {
                throw new StopCase; // The difference of Go is in the failures.
            }
            $first = $text;
            config(['app.debug' => true]); // Now the reply has the text of an exception.
            $reply = $this->rpc('tools/call', ['name' => $tool, 'arguments' => $arguments ?: (object) []], role: $role);
            throw new RuntimeException("$tool of the role $role replied with another outcome than the case expects: ".json_encode($arguments)." $first ".json_encode($reply));
        }

        return $error ? $text : json_decode($text, true);
    }
}

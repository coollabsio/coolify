<?php

use Scripts\LaravelGoWrites\McpMetadata;
use Tests\Support\LaravelGoWrites\Support\Mcp;

/*
 * Go owns backend/internal/mcp/server.json. This test keeps the PHP MCP server equal to it while both exist, except for
 * the tools that only Go has, the text of an action that only Go does completely, and the text about cluster resources,
 * which Go does not list yet. Delete it with the PHP MCP server.
 */
it('has the same MCP tools, prompts, and resources in PHP as in Go', function () {
    require_once base_path('scripts/laravel-go-writes-support/McpMetadata.php');
    // Objects keep {} apart from [], and the order of the keys. The layout of the file does not count.
    $lines = fn (string $json): array => explode("\n", json_encode(json_decode($json, flags: JSON_THROW_ON_ERROR), JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR));
    $server = json_decode(file_get_contents(base_path('backend/internal/mcp/server.json')), flags: JSON_THROW_ON_ERROR);
    $onlyGo = ['list_workers', 'manage_workers', 'manage_failed_jobs', 'list_clusters', 'manage_cluster', 'list_nodes', 'manage_node', 'manage_cluster_application', 'manage_cluster_database', 'manage_cluster_stack', 'manage_registry_credential'];
    $server->tools = array_values(array_filter($server->tools, fn (object $tool): bool => ! in_array($tool->definition->name, $onlyGo, true)));
    $go = $lines(str_replace(Mcp::ONLY_GO_TEXT, '', json_encode($server, JSON_THROW_ON_ERROR)));
    $php = $lines(str_replace([
        ', and the cluster applications, databases, and stacks)',
        ' Cluster applications and databases match application and database, cluster stacks match service.',
    ], [')', ''], McpMetadata::json()));
    $line = collect($go)->search(fn (string $text, int $index): bool => $text !== ($php[$index] ?? null));

    expect($php === $go)->toBeTrue('PHP and backend/internal/mcp/server.json differ. First difference: Go has "'.trim($go[$line] ?? '').'", PHP has "'.trim($php[$line] ?? '').'". Make the same change in both.');
});

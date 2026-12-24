<?php

use Scripts\LaravelGoWrites\McpMetadata;

/*
 * The Go MCP server embeds the tools, prompts, and resources of PHP. TestEveryToolIsPorted in backend/internal/mcp then
 * fails for a tool without a Go port.
 */
it('gives the Go MCP server the current tools of PHP', function () {
    require_once base_path('scripts/laravel-go-writes-support/McpMetadata.php');
    $file = base_path('backend/internal/mcp/server.json');
    $content = McpMetadata::json();
    if (getenv('LARAVEL_GO_UPDATE_METADATA')) {
        file_put_contents($file, $content);
    }

    expect($content === file_get_contents($file))->toBeTrue('server.json is old. Run LARAVEL_GO_UPDATE_METADATA=1 php artisan test --compact tests/Feature/LaravelGoMcpMetadataTest.php.');
});

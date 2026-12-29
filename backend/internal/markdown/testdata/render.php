<?php

use Illuminate\Mail\Markdown;
use Spatie\LaravelMarkdown\MarkdownRenderer;

// Reads a JSON list of Markdown texts from stdin and prints the HTML of Illuminate\Mail\Markdown for each one, or the HTML
// of the page renderer with the argument "page".
require dirname(__DIR__, 4).'/vendor/autoload.php';

// The Coolify image has no Shiki, so no code is highlighted. Without Node this script does not wait for it.
putenv('PATH=/nonexistent');
$page = new MarkdownRenderer(highlightTheme: 'github-light', cacheStoreName: false);
$render = ($argv[1] ?? '') === 'page'
    ? fn (string $text): string => $page->toHtml($text)
    : fn (string $text): string => (string) Markdown::parse($text);
echo json_encode(array_map($render, json_decode(stream_get_contents(STDIN), true)), JSON_THROW_ON_ERROR);

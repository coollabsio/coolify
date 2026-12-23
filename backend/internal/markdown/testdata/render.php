<?php

use Illuminate\Mail\Markdown;

// Reads a JSON list of Markdown texts from stdin and prints the HTML of Illuminate\Mail\Markdown for each one.
require dirname(__DIR__, 4).'/vendor/autoload.php';

$render = fn (string $text): string => (string) Markdown::parse($text);
echo json_encode(array_map($render, json_decode(stream_get_contents(STDIN), true)), JSON_THROW_ON_ERROR);

<?php

/**
 * The router of the fixture HTTP server (php -S). It appends each request to http.jsonl and answers with
 * the first matching rule in http-rules.json. Clients name the original URL in X-Fixture-Url.
 */
$directory = getenv('OUTSIDE_WORLD_DIRECTORY');
$headers = array_change_key_case(getallheaders());
if ($_SERVER['REQUEST_URI'] === '/__ready') {
    echo 'ready';

    return;
}
// A client that uses this server as its HTTP proxy sends the complete URL in the request line.
$url = $headers['x-fixture-url'] ?? (str_starts_with($_SERVER['REQUEST_URI'], 'http') ? $_SERVER['REQUEST_URI'] : 'http://'.($headers['host'] ?? '').$_SERVER['REQUEST_URI']);
// The Stripe SDK sends http:// so that its request reaches this proxy.
$url = preg_replace('~^http://(?=api\.stripe\.com/)~', 'https://', $url);
$method = $_SERVER['REQUEST_METHOD'];
$body = (string) file_get_contents('php://input');

$rules = json_decode((string) file_get_contents("$directory/http-rules.json"), true);
$state = json_decode((string) @file_get_contents("$directory/http-state.json"), true) ?: [];
$reply = ['status' => 404, 'body' => ['message' => 'No fixture rule matches this request.']];
$matched = false;
foreach ($rules as $index => $rule) {
    if (! str_contains("$method $url\n$body", $rule['match'])) {
        continue;
    }
    $matched = true;
    $reply = $rule;
    if (isset($rule['sequence'])) {
        $reply = $rule['sequence'][min($state[$index] ?? 0, count($rule['sequence']) - 1)];
    }
    $state[$index] = ($state[$index] ?? 0) + 1;
    break;
}
file_put_contents("$directory/http-state.json", json_encode($state));

// These depend on the client library and not on the caller.
$headers = array_diff_key($headers, array_flip(['x-fixture-url', 'host', 'content-length', 'connection', 'accept-encoding', 'expect', 'traceparent', 'proxy-connection']));
ksort($headers);
$sort = static function (mixed $value) use (&$sort): mixed {
    if (is_array($value)) {
        $value = array_map($sort, $value);
        array_is_list($value) || ksort($value);
    }

    return $value;
};
$decoded = str_contains($headers['content-type'] ?? '', 'json') ? json_decode($body, true) : null;
[$address, $query] = explode('?', $url, 2) + [1 => ''];
$pairs = $query === '' ? [] : explode('&', $query);
sort($pairs);
file_put_contents("$directory/http.jsonl", json_encode([
    'method' => $method,
    'url' => $address.($pairs === [] ? '' : '?'.implode('&', $pairs)),
    'headers' => $headers,
    'body' => $decoded === null ? $body : $sort($decoded),
] + ($matched ? [] : ['unmatched' => true]), JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_INVALID_UTF8_SUBSTITUTE | JSON_THROW_ON_ERROR)."\n", FILE_APPEND);

usleep(($reply['delay_ms'] ?? 0) * 1000);
if (isset($reply['error'])) {
    header('X-Fixture-Error: '.$reply['error']);

    return;
}
http_response_code($reply['status'] ?? 200);
$content = $reply['body'] ?? '';
header('Content-Type: '.(is_string($content) ? 'text/plain' : 'application/json'));
foreach ($reply['headers'] ?? [] as $name => $value) {
    header("$name: $value");
}
echo is_string($content) ? $content : json_encode($content, JSON_UNESCAPED_SLASHES);

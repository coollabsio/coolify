<?php

use Symfony\Component\Yaml\Yaml;

/**
 * A SERVICE_URL_* or SERVICE_FQDN_* reference can give its service a public domain,
 * so in a template with an auth-proxy service only that service may have one.
 */
it('gives a public address only to the auth-proxy service', function (string $template) {
    $services = Yaml::parseFile(dirname(__DIR__, 2)."/templates/compose/{$template}")['services'];
    $domain = '/SERVICE_(?:URL|FQDN)_[A-Z0-9]+(?:_(\d+))?/';

    expect(preg_match($domain, json_encode($services['auth-proxy']), $match))->toBe(1);
    $port = $match[1] ?? '80';
    unset($services['auth-proxy']);

    foreach ($services as $service) {
        expect(json_encode($service))->not->toMatch($domain);

        foreach ($service['ports'] ?? [] as $published) {
            expect(preg_replace('#/(tcp|udp)$#', '', (string) $published))->not->toEndWith(":{$port}");
        }
    }
})->with(function () {
    foreach (glob(dirname(__DIR__, 2).'/templates/compose/*.{yaml,yml}', GLOB_BRACE) as $path) {
        if (str_contains(file_get_contents($path), "\n  auth-proxy:")) {
            yield basename($path) => [basename($path)];
        }
    }
});

<?php

it('keeps the section anchor and the query of service documentation links', function () {
    $templates = json_decode(file_get_contents(base_path('templates/service-templates-latest.json')), true);

    foreach ($templates as $name => $template) {
        $url = parse_url($template['documentation']);

        expect(substr_count($template['documentation'], '?'))->toBeLessThanOrEqual(1, "{$name} has two query strings")
            ->and(str_contains($url['fragment'] ?? '', 'utm_source'))->toBeFalse("{$name} has the query in the anchor");
    }
});

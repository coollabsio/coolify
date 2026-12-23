<?php

use App\Http\Controllers\Webhook\Concerns\DetectsSkipDeployCommits;
use App\Models\Application;

require __DIR__.'/../../../../vendor/autoload.php';

$markers = new class
{
    use DetectsSkipDeployCommits;
};

$output = [];
foreach (json_decode(file_get_contents(__DIR__.'/watch.json'), true, flags: JSON_THROW_ON_ERROR) as [$patterns, $files, $title, $message]) {
    $output[] = [
        Application::matchPaths(collect($files), collect($patterns))->isNotEmpty(),
        $markers::shouldSkipDeployAny([$title, $message]),
    ];
}
echo json_encode($output, JSON_THROW_ON_ERROR);

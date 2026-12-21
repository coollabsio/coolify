<?php

// Use the exact version without "v". Add a title and a body, a list of items, or both.
// Omit the version to skip the popup for that release.
return [
    '4.7.13' => [
        'title' => 'Safer database imports',
        'body' => 'Coolify now checks free disk space before importing a database. For a 5 GiB backup, you need 11 GiB free in both /tmp and the Docker data directory.',
        'items' => [
            'A dot next to Deployment Logs shows when a deployment is queued or running.',
            'You can now filter logs by time in the API and MCP to see what happened before a crash.',
        ],
    ],
];

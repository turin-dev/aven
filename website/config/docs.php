<?php

// The docs pages in reading order. Each slug is docs/en/<slug>.md and docs/ko/<slug>.md; group names are in lang/*/docs.php.
return [
    'groups' => [
        'start' => ['overview', 'install', 'first-service'],
        'build' => ['deployments', 'variables', 'databases', 'domains', 'templates', 'cli'],
        'operate' => ['logs', 'scaling', 'servers', 'backups', 'upgrade'],
    ],
];

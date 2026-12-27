<?php

// The docs pages in reading order. Each slug is docs/en/<slug>.md and docs/ko/<slug>.md; group names are in lang/*/docs.php.
return [
    'groups' => [
        'start' => ['overview', 'install', 'first-service'],
        'build' => ['deployments', 'github', 'environments', 'healthchecks', 'variables', 'databases', 'volumes', 'domains', 'networking', 'cron', 'templates', 'cli'],
        'operate' => ['logs', 'traces', 'alerts', 'debugging', 'scaling', 'servers', 'backups', 'upgrade'],
        'team' => ['members', 'api-tokens', 'agent'],
    ],
];

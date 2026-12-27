<?php

namespace App\Http\Middleware;

use Closure;
use Illuminate\Http\Request;
use Symfony\Component\HttpFoundation\Response;

class AdminSessionConfiguration
{
    public function handle(Request $request, Closure $next): Response
    {
        if (config('site.admin_auth') === 'turin' && $request->getHost() === config('site.admin_host')) {
            // Cookies and the array driver are not server-side persistent stores.
            $persistent = in_array(config('session.driver'), ['file', 'database', 'redis', 'memcached', 'dynamodb'], true);
            if (! $persistent || config('session.encrypt') !== true) {
                return response('Turin Auth requires a persistent server-side session driver and SESSION_ENCRYPT=true.', 503, [
                    'Cache-Control' => 'no-store, private',
                    'X-Robots-Tag' => 'noindex, nofollow',
                    'X-Frame-Options' => 'DENY',
                    'Referrer-Policy' => 'no-referrer',
                ]);
            }
        }

        return $next($request);
    }
}

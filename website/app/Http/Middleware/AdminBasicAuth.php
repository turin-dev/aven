<?php

namespace App\Http\Middleware;

use Closure;
use Illuminate\Http\Request;
use Symfony\Component\HttpFoundation\Response;

/**
 * HTTP Basic sign-in for admin.aven.turin.my. The site has no database or sessions, so the
 * user name and a password hash come from the environment. Without a hash the admin site is off.
 */
class AdminBasicAuth
{
    public function handle(Request $request, Closure $next): Response
    {
        $hash = (string) config('site.admin_password_hash');
        if ($hash === '') {
            abort(404);
        }

        // check the password even for a wrong user name, so both take the same time
        $passwordOk = password_verify((string) $request->getPassword(), $hash);
        $userOk = hash_equals((string) config('site.admin_user'), (string) $request->getUser());

        if (! $passwordOk || ! $userOk) {
            $response = response('Sign-in required', 401, [
                'WWW-Authenticate' => 'Basic realm="Aven admin", charset="UTF-8"',
                'Content-Type' => 'text/plain; charset=utf-8',
            ]);
        } else {
            $response = $next($request);
        }

        $response->headers->set('Cache-Control', 'no-store');
        $response->headers->set('X-Robots-Tag', 'noindex, nofollow');
        $response->headers->set('X-Frame-Options', 'DENY');
        $response->headers->set('Referrer-Policy', 'no-referrer');

        return $response;
    }
}

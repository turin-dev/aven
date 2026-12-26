<?php

namespace App\Http\Middleware;

use App\Support\TurinAdminAuth;
use Closure;
use Illuminate\Http\Request;
use Symfony\Component\HttpFoundation\Response;

class AdminAccess
{
    public function __construct(private TurinAdminAuth $auth) {}

    public function handle(Request $request, Closure $next): Response
    {
        $mode = config('site.admin_auth');
        if ($mode === 'basic') {
            return app(AdminBasicAuth::class)->handle($request, $next);
        }

        abort_unless($mode === 'turin', 404);

        $token = $request->session()->get('admin.access_token');
        $claims = is_string($token) && $token !== '' ? $this->auth->claims($token) : null;
        if ($claims === null) {
            $request->session()->forget('admin.access_token');

            return redirect()->route('admin.login');
        }

        if (! $this->auth->allowed($claims)) {
            $request->session()->forget('admin.access_token');

            return response('Administrator permission required.', 403);
        }

        return $next($request);
    }
}

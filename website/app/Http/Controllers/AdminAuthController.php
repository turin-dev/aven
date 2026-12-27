<?php

namespace App\Http\Controllers;

use App\Support\TurinAdminAuth;
use Illuminate\Http\Request;
use Symfony\Component\HttpFoundation\Response;

class AdminAuthController extends Controller
{
    public function login(Request $request, TurinAdminAuth $auth): Response
    {
        abort_unless(config('site.admin_auth') === 'turin', 404);

        $request->session()->forget('admin.access_token');
        $state = bin2hex(random_bytes(32));
        $verifier = bin2hex(random_bytes(32));
        $request->session()->put('admin.oidc', [
            'state' => $state,
            'verifier' => $verifier,
            'expires' => time() + 300,
        ]);

        return redirect()->away($auth->authorizeUrl($state, $verifier));
    }

    public function callback(Request $request, TurinAdminAuth $auth): Response
    {
        abort_unless(config('site.admin_auth') === 'turin', 404);

        $pending = $request->session()->pull('admin.oidc');
        $state = $request->query('state');
        $code = $request->query('code');

        if (! is_array($pending) || ($pending['expires'] ?? 0) <= time()
            || ! is_string($state) || ! hash_equals($pending['state'], $state)
            || $request->query('iss') !== $auth->issuer()
            || $request->query('error') !== null || ! is_string($code) || $code === '') {
            return response('Invalid or expired sign-in request.', 400);
        }

        $token = $auth->exchange($code, $pending['verifier']);
        $claims = $token === null ? null : $auth->claims($token);

        if ($claims === null) {
            return response('Sign-in failed.', 401);
        }

        if (! $auth->allowed($claims)) {
            return response('Administrator permission required.', 403);
        }

        // Replace the pre-authentication session to prevent session fixation.
        $request->session()->invalidate();
        $request->session()->regenerateToken();
        $request->session()->put('admin.access_token', $token);

        return redirect()->route('admin.index');
    }

    public function logout(Request $request, TurinAdminAuth $auth): Response
    {
        abort_unless(config('site.admin_auth') === 'turin', 404);

        $request->session()->invalidate();
        $request->session()->regenerateToken();

        return redirect()->away($auth->logoutUrl());
    }
}

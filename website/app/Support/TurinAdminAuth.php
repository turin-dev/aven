<?php

namespace App\Support;

use Illuminate\Http\Client\ConnectionException;
use Illuminate\Support\Facades\Http;

/**
 * Domain-bound authorization via Turin's authenticated introspection endpoint.
 * No ID token is used for identity or authorization, and no refresh token is retained.
 */
class TurinAdminAuth
{
    public function issuer(): string
    {
        return config('site.admin_turin_issuer');
    }

    public function clientId(): string
    {
        return config('site.admin_host');
    }

    public function callbackUrl(): string
    {
        return 'https://'.$this->clientId().'/auth/callback';
    }

    public function authorizeUrl(string $state, string $verifier): string
    {
        return $this->issuer().'/authorize?'.http_build_query([
            'response_type' => 'code',
            'client_id' => $this->clientId(),
            'redirect_uri' => $this->callbackUrl(),
            'scope' => 'openid',
            'state' => $state,
            'code_challenge' => rtrim(strtr(base64_encode(hash('sha256', $verifier, true)), '+/', '-_'), '='),
            'code_challenge_method' => 'S256',
        ], '', '&', PHP_QUERY_RFC3986);
    }

    public function exchange(string $code, string $verifier): ?string
    {
        $result = $this->post('/token', [
            'grant_type' => 'authorization_code',
            'client_id' => $this->clientId(),
            'redirect_uri' => $this->callbackUrl(),
            'code' => $code,
            'code_verifier' => $verifier,
        ]);

        $token = $result['access_token'] ?? null;
        if (($result['token_type'] ?? null) !== 'Bearer' || ! is_string($token) || $token === '') {
            return null;
        }

        return $token;
    }

    public function claims(string $token): ?array
    {
        $claims = $this->post('/introspect', ['token' => $token, 'client_id' => $this->clientId()]);
        if (($claims['active'] ?? null) !== true
            || ($claims['token_type'] ?? null) !== 'Bearer'
            || ($claims['iss'] ?? null) !== $this->issuer()
            || ($claims['aud'] ?? null) !== $this->clientId()
            || ($claims['client_id'] ?? null) !== $this->clientId()
            || ! is_int($claims['exp'] ?? null)
            || $claims['exp'] <= time()
            || ! is_string($claims['sub'] ?? null)
            || $claims['sub'] === '') {
            return null;
        }

        return $claims;
    }

    public function allowed(array $claims): bool
    {
        return is_array($claims['perms'] ?? null)
            && in_array(config('site.admin_turin_permission'), $claims['perms'], true);
    }

    public function logoutUrl(): string
    {
        return $this->issuer().'/logout?'.http_build_query([
            'client_id' => $this->clientId(),
            'post_logout_redirect_uri' => 'https://'.$this->clientId().'/auth/login',
        ], '', '&', PHP_QUERY_RFC3986);
    }

    private function post(string $path, array $data): ?array
    {
        try {
            $response = Http::asForm()->acceptJson()->connectTimeout(3)->timeout(8)
                ->withoutRedirecting()->post($this->issuer().$path, $data);
        } catch (ConnectionException) {
            abort(503, 'Authentication service unavailable.');
        }

        if ($response->serverError() || $response->status() === 429) {
            abort(503, 'Authentication service unavailable.');
        }

        if (! $response->successful()) {
            return null;
        }

        $body = $response->json();

        return is_array($body) ? $body : null;
    }
}

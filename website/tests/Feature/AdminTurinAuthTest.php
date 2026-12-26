<?php

namespace Tests\Feature;

use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Storage;
use Tests\TestCase;

class AdminTurinAuthTest extends TestCase
{
    private const URL = 'https://admin.aven.turin.my';
    private const ISSUER = 'https://auth.turin.my';
    private const REPORT = '01kcj6t7a0000000000000000a';

    protected function setUp(): void
    {
        parent::setUp();
        config([
            'site.admin_auth' => 'turin',
            'app.key' => 'base64:'.base64_encode(str_repeat('t', 32)),
        ]);
        Storage::fake('local');
        Storage::disk('local')->put('install-reports/'.self::REPORT.'.txt',
            "aven install report\nversion: v0.4.0\nrole: main\nstep: files\narch: amd64\ndocker: 27.5.1\n");
        Http::preventStrayRequests();
    }

    private function claims(array $overrides = []): array
    {
        return array_replace([
            'active' => true,
            'token_type' => 'Bearer',
            'iss' => self::ISSUER,
            'aud' => 'admin.aven.turin.my',
            'client_id' => 'admin.aven.turin.my',
            'sub' => 'test-user',
            'exp' => time() + 600,
            'perms' => ['reports:read'],
        ], $overrides);
    }

    public function test_anonymous_requests_redirect_and_basic_is_not_a_fallback(): void
    {
        $this->get(self::URL.'/')->assertRedirect(route('admin.login'));
        $this->get(self::URL.'/reports/'.self::REPORT.'.txt', [
            'Authorization' => 'Basic '.base64_encode('admin:password'),
        ])->assertRedirect(route('admin.login'));
        Http::assertNothingSent();
    }

    public function test_login_creates_bound_pkce_challenge(): void
    {
        $response = $this->get(self::URL.'/auth/login')->assertRedirect();
        $response->assertHeader('X-Robots-Tag', 'noindex, nofollow');
        $location = $response->headers->get('Location');
        $this->assertStringStartsWith(self::ISSUER.'/authorize?', $location);
        parse_str(parse_url($location, PHP_URL_QUERY), $query);
        $pending = session('admin.oidc');
        $this->assertSame($pending['state'], $query['state']);
        $this->assertSame('S256', $query['code_challenge_method']);
        $this->assertSame(rtrim(strtr(base64_encode(hash('sha256', $pending['verifier'], true)), '+/', '-_'), '='), $query['code_challenge']);
        $this->assertSame(self::URL.'/auth/callback', $query['redirect_uri']);
        $this->assertSame('admin.aven.turin.my', $query['client_id']);
    }

    private function pending(): array
    {
        return ['state' => 'valid-state', 'verifier' => str_repeat('a', 64), 'expires' => time() + 300];
    }

    private function callbackUrl(string $state = 'valid-state', string $issuer = self::ISSUER): string
    {
        return self::URL.'/auth/callback?'.http_build_query(['state' => $state, 'iss' => $issuer, 'code' => 'auth-code']);
    }

    public function test_callback_rejects_state_and_issuer_mismatch_without_exchange(): void
    {
        $this->withSession(['admin.oidc' => $this->pending()])->get($this->callbackUrl('wrong'))->assertStatus(400);
        $this->withSession(['admin.oidc' => $this->pending()])->get($this->callbackUrl('valid-state', 'https://wrong.example'))->assertStatus(400);
        Http::assertNothingSent();
    }

    public function test_successful_callback_exchanges_code_and_checks_permission(): void
    {
        Http::fake([
            self::ISSUER.'/token' => Http::response(['access_token' => 'access', 'token_type' => 'Bearer']),
            self::ISSUER.'/introspect' => Http::response($this->claims()),
        ]);
        $this->withSession(['admin.oidc' => $this->pending()])->get($this->callbackUrl())
            ->assertRedirect(route('admin.index'))->assertSessionHas('admin.access_token', 'access')
            ->assertSessionMissing('admin.oidc');
        Http::assertSent(fn ($request) => $request->url() === self::ISSUER.'/token'
            && $request['code_verifier'] === str_repeat('a', 64)
            && $request['redirect_uri'] === self::URL.'/auth/callback');
    }

    public function test_callback_denies_user_without_report_permission(): void
    {
        Http::fake([
            self::ISSUER.'/token' => Http::response(['access_token' => 'access', 'token_type' => 'Bearer']),
            self::ISSUER.'/introspect' => Http::response($this->claims(['perms' => []])),
        ]);
        $this->withSession(['admin.oidc' => $this->pending()])->get($this->callbackUrl())
            ->assertForbidden()->assertSessionMissing('admin.access_token');
    }

    public function test_each_report_route_requires_active_domain_bound_token(): void
    {
        Http::fake([self::ISSUER.'/introspect' => Http::response($this->claims())]);
        $this->withSession(['admin.access_token' => 'access'])->get(self::URL.'/')->assertOk();
        $this->withSession(['admin.access_token' => 'access'])->get(self::URL.'/reports/'.self::REPORT)->assertOk();
        $this->withSession(['admin.access_token' => 'access'])->get(self::URL.'/reports/'.self::REPORT.'.txt')->assertOk();
        Http::assertSentCount(3);
    }

    public function test_inactive_or_wrong_audience_token_is_denied(): void
    {
        Http::fake([self::ISSUER.'/introspect' => Http::sequence()
            ->push($this->claims(['active' => false]))
            ->push($this->claims(['aud' => 'another.turin.my']))
            ->push($this->claims(['exp' => time() - 1]))]);
        for ($i = 0; $i < 3; $i++) {
            $this->withSession(['admin.access_token' => 'access'])->get(self::URL.'/reports/'.self::REPORT.'.txt')
                ->assertRedirect(route('admin.login'))->assertSessionMissing('admin.access_token');
        }
    }

    public function test_report_permissions_are_required_on_every_request(): void
    {
        Http::fake([self::ISSUER.'/introspect' => Http::response($this->claims(['perms' => ['unrelated:read']]))]);
        $this->withSession(['admin.access_token' => 'access'])->get(self::URL.'/reports/'.self::REPORT.'.txt')
            ->assertForbidden()->assertSessionMissing('admin.access_token');
    }

    public function test_auth_unavailable_fails_closed(): void
    {
        Http::fake([self::ISSUER.'/introspect' => Http::response([], 503)]);
        $this->withSession(['admin.access_token' => 'access'])->get(self::URL.'/')->assertStatus(503);
    }

    public function test_logout_clears_session(): void
    {
        $this->withSession(['admin.access_token' => 'access'])->post(self::URL.'/auth/logout')
            ->assertRedirect()->assertSessionMissing('admin.access_token');
    }

    public function test_public_home_does_not_start_session(): void
    {
        Http::fake(['https://api.github.com/*' => Http::response(['tag_name' => 'v0.5.0'])]);
        $this->get('https://aven.turin.my/')->assertOk()->assertHeaderMissing('Set-Cookie');
    }
}

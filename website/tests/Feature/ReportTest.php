<?php

namespace Tests\Feature;

use App\Http\Controllers\ReportController;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Storage;
use Tests\TestCase;

class ReportTest extends TestCase
{
    private const URL = 'https://report.aven.turin.my/';

    private function postReport(string $body)
    {
        return $this->call('POST', self::URL, [], [], [], ['CONTENT_TYPE' => 'text/plain; charset=utf-8'], $body);
    }

    private function report(): string
    {
        return "aven install report\ntime:      2026-12-04T00:00:00Z\nrole:      main  mode: first-install\n".
            "version:   v0.2.0\nstep:      starting aven-server\nerror:     aven-server did not come up\n\n--- checks\n";
    }

    public function test_stores_a_report_and_answers_with_its_id(): void
    {
        Storage::fake('local');

        $res = $this->postReport($this->report());

        $res->assertStatus(201);
        $id = trim($res->getContent());
        $this->assertMatchesRegularExpression('/^[0-9a-z]{26}$/', $id);
        Storage::disk('local')->assertExists("install-reports/{$id}.txt");
        $this->assertSame($this->report(), Storage::disk('local')->get("install-reports/{$id}.txt"));
    }

    public function test_rejects_bodies_that_are_not_reports(): void
    {
        Storage::fake('local');

        $this->postReport('hello')->assertStatus(422);
        $this->postReport("aven install report\n\xff\xfe")->assertStatus(422);
        $this->postReport("aven install report\n".str_repeat('x', ReportController::MAX_BYTES))->assertStatus(413);

        $this->assertSame([], Storage::disk('local')->allFiles());
    }

    public function test_posts_a_notice_to_the_webhook_when_configured(): void
    {
        Storage::fake('local');
        Http::fake();
        config(['site.report_webhook' => 'https://hooks.example.test/x']);

        $this->postReport($this->report())->assertStatus(201);

        Http::assertSent(fn ($req) => $req->url() === 'https://hooks.example.test/x'
            && str_contains($req['content'], 'starting aven-server')
            && $req['allowed_mentions'] === ['parse' => []]);
    }

    public function test_meta_reads_the_header_lines(): void
    {
        $meta = ReportController::meta($this->report());

        $this->assertSame('v0.2.0', $meta['version']);
        $this->assertSame('starting aven-server', $meta['step']);
        $this->assertSame('aven-server did not come up', $meta['error']);
    }

    public function test_get_explains_the_address(): void
    {
        $this->get(self::URL)->assertOk()->assertSee('install-server.sh');
    }
}

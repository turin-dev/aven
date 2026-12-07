<?php

namespace Tests\Feature;

use App\Http\Controllers\ReportController;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Log;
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
        return "aven install report\nversion: v0.2.0\nrole: main\nstep: server-start\narch: amd64\ndocker: 27.5.1\n";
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
        $this->postReport($this->report()."extra: unsupported detail\n")->assertStatus(422);
        $this->postReport(str_replace('server-start', 'arbitrary log text', $this->report()))->assertStatus(422);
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
            && str_contains($req['content'], 'server-start')
            && $req['allowed_mentions'] === ['parse' => []]);
    }

    public function test_failed_storage_write_does_not_return_an_id_or_notify(): void
    {
        $disk = \Mockery::mock(\Illuminate\Filesystem\FilesystemAdapter::class);
        $disk->shouldReceive('put')->once()->withArgs(
            fn ($path, $body) => str_starts_with($path, 'install-reports/') && $body === $this->report()
        )->andReturnFalse();
        Storage::shouldReceive('disk')->with('local')->andReturn($disk);
        Http::fake();
        Log::spy();
        config(['site.report_webhook' => 'https://hooks.example.test/x']);

        $this->postReport($this->report())->assertStatus(503)->assertSee('could not save');

        Log::shouldNotHaveReceived('info');
        Http::assertNothingSent();
    }

    public function test_keeps_the_release_candidate_version(): void
    {
        Storage::fake('local');
        $rc = str_replace('version: v0.2.0', 'version: v0.5.0-rc.1', $this->report());

        $this->postReport($rc)->assertStatus(201);
        $this->assertSame('v0.5.0-rc.1', ReportController::meta($rc)['version']);
        $this->assertSame('v0.5.0-rc.2', ReportController::meta(str_replace('rc.1', 'rc.2', $rc))['version']);

        // Bounded: uppercase, build metadata, long or many identifiers are rejected, and Docker keeps the numeric rule.
        foreach (['v0.5.0-RC.1', 'v0.5.0-rc.1+build', 'v0.5.0-abcdefghijk', 'v0.5.0-a.b.c.d.e', 'v0.5.0-'] as $bad) {
            $this->assertSame([], ReportController::meta(str_replace('v0.5.0-rc.1', $bad, $rc)), $bad);
        }
        $this->assertSame([], ReportController::meta(str_replace('docker: 27.5.1', 'docker: 27.5.1-rc.1', $rc)));
    }

    public function test_meta_reads_the_header_lines(): void
    {
        $meta = ReportController::meta($this->report());

        $this->assertSame('v0.2.0', $meta['version']);
        $this->assertSame('server-start', $meta['step']);
        $this->assertSame('amd64', $meta['arch']);
        $this->assertSame('27.5.1', $meta['docker']);
    }

    public function test_get_explains_the_address(): void
    {
        $this->get(self::URL)->assertOk()->assertSee('install-server.sh');
    }
}

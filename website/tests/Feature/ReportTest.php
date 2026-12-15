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
        return "aven install report\nversion: v0.2.0\nrole: main\nstep: server-start\narch: amd64\ndocker: 27.5.1\n".
            "install: first\nos: ubuntu 24.04\nchecks: port-80-tcp=ok port-443-tcp=fail port-443-udp=ok memory=ok disk=warn docker=ok\n".
            "cause: port-in-use disk-full\n";
    }

    private function reportWithLog(): string
    {
        return $this->report()."error: a command failed (exit status 1) while: starting aven-server\nlog:\n".
            "## journalctl -u aven-server\naven-server: start the proxy: ports must be free\n";
    }

    /** The five-line report sent by installers before the install, os, checks and cause lines. */
    private function oldReport(): string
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
        $entry = json_decode((string) Storage::disk('local')->get('install-reports/index.jsonl'), true);
        $this->assertSame($id, $entry['id']);
        $this->assertSame('server-start', $entry['meta']['step']);
    }

    public function test_stores_the_log_but_keeps_it_out_of_meta_and_the_webhook(): void
    {
        Storage::fake('local');
        Http::fake();
        config(['site.report_webhook' => 'https://hooks.example.test/x']);

        $res = $this->postReport($this->reportWithLog()."bad \x1b[31mcolor\xe2\x82\n");

        $res->assertStatus(201);
        $stored = Storage::disk('local')->get('install-reports/'.trim($res->getContent()).'.txt');
        $this->assertStringContainsString('ports must be free', $stored);
        $this->assertStringContainsString("bad [31mcolor", $stored);
        $this->assertTrue(mb_check_encoding($stored, 'UTF-8'));
        $this->assertSame('port-in-use disk-full', ReportController::meta($this->reportWithLog())['cause']);
        $this->assertArrayNotHasKey('log', ReportController::meta($this->reportWithLog()));
        $this->assertStringNotContainsString('ports must be free', (string) Storage::disk('local')->get('install-reports/index.jsonl'));
        Http::assertSent(fn ($req) => ! str_contains($req['content'], 'ports must be free'));
    }

    public function test_rejects_bodies_that_are_not_reports(): void
    {
        Storage::fake('local');

        $this->postReport('hello')->assertStatus(422);
        $this->postReport($this->report()."extra: unsupported detail\n")->assertStatus(422);
        $this->postReport($this->oldReport()."error: x\nlog:\nlines\n")->assertStatus(422);
        $this->postReport(str_replace("log:\n", '', $this->reportWithLog()))->assertStatus(422);
        $this->postReport(str_replace('server-start', 'arbitrary log text', $this->report()))->assertStatus(422);
        $this->postReport(str_replace('disk-full', 'arbitrary log text', $this->report()))->assertStatus(422);
        $this->postReport(str_replace('ubuntu 24.04', 'myhost.example.com', $this->report()))->assertStatus(422);
        $this->postReport(str_replace("cause: port-in-use disk-full\n", '', $this->report()))->assertStatus(422);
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
            && str_contains($req['content'], 'port-in-use disk-full')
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
        $this->assertSame('first', $meta['install']);
        $this->assertSame('ubuntu 24.04', $meta['os']);
        $this->assertSame('port-in-use disk-full', $meta['cause']);
    }

    public function test_accepts_reports_from_older_installers(): void
    {
        Storage::fake('local');

        $this->postReport($this->oldReport())->assertStatus(201);

        $meta = ReportController::meta($this->oldReport());
        $this->assertSame('server-start', $meta['step']);
        $this->assertArrayNotHasKey('cause', $meta);
    }

    public function test_meta_reads_reports_without_checks_or_causes(): void
    {
        $body = "aven install report\nversion: unknown\nrole: region\nstep: agent-install\narch: arm64\ndocker: unknown\n".
            "install: upgrade\nos: other\nchecks: not-run\ncause: none\n";

        $meta = ReportController::meta($body);

        $this->assertSame('upgrade', $meta['install']);
        $this->assertSame('other', $meta['os']);
        $this->assertSame('not-run', $meta['checks']);
        $this->assertSame('none', $meta['cause']);
    }

    public function test_get_explains_the_address(): void
    {
        $this->get(self::URL)->assertOk()->assertSee('install-server.sh');
    }
}

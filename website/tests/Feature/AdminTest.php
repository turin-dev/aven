<?php

namespace Tests\Feature;

use Illuminate\Support\Facades\Storage;
use Tests\TestCase;

class AdminTest extends TestCase
{
    private const URL = 'https://admin.aven.turin.my';

    // ULIDs from 2025-12-15; the second is newer
    private const OLD_ID = '01kcj6t7a0000000000000000a';

    private const NEW_ID = '01kcj6t7b0000000000000000b';

    protected function setUp(): void
    {
        parent::setUp();
        Storage::fake('local');
        config(['app.key' => 'base64:'.base64_encode(str_repeat('b', 32)), 'site.admin_auth' => 'basic', 'site.admin_user' => 'admin', 'site.admin_password_hash' => password_hash('correct horse', PASSWORD_DEFAULT)]);

        Storage::disk('local')->put('install-reports/'.self::OLD_ID.'.txt',
            "aven install report\nversion: v0.4.0\nrole: main\nstep: files\narch: amd64\ndocker: 27.5.1\n");
        Storage::disk('local')->put('install-reports/'.self::NEW_ID.'.txt',
            "aven install report\nversion: v0.5.0\nrole: region\nstep: server-start\narch: arm64\ndocker: 28.0.1\n".
            "install: first\nos: ubuntu 24.04\nchecks: port-443-tcp=fail\ncause: port-in-use disk-full\n".
            "error: a command failed (exit status 1) while: starting aven-server\nlog:\n## step output\n<b>bind: address already in use</b>\n");
    }

    private function signedIn(string $password = 'correct horse'): array
    {
        return ['Authorization' => 'Basic '.base64_encode('admin:'.$password)];
    }

    public function test_is_off_without_a_password_hash(): void
    {
        config(['site.admin_password_hash' => null]);

        $this->get(self::URL.'/', $this->signedIn())->assertNotFound();
    }

    public function test_asks_for_sign_in(): void
    {
        $this->get(self::URL.'/')->assertStatus(401)->assertHeader('WWW-Authenticate');
        $this->get(self::URL.'/', $this->signedIn('wrong'))->assertStatus(401);
        $this->get(self::URL.'/reports/'.self::NEW_ID.'.txt')->assertStatus(401);
    }

    public function test_lists_reports_newest_first_with_counts(): void
    {
        $res = $this->get(self::URL.'/', $this->signedIn());

        $res->assertOk()->assertHeader('X-Robots-Tag', 'noindex, nofollow');
        $res->assertSeeInOrder(['v0.5.0', 'v0.4.0']);
        $res->assertSee('port-in-use');
        $res->assertSee('disk-full');
        $res->assertSee('설치 실패 보고서 2건');
    }

    public function test_summarises_recent_reports(): void
    {
        $this->travelTo('2025-12-20 12:00:00');

        $this->get(self::URL.'/', $this->signedIn())
            ->assertOk()
            ->assertViewHas('recent', ['day' => 0, 'week' => 2, 'previousWeek' => 0])
            ->assertViewHas('daily', fn (array $daily) => count($daily) === 30 && array_sum($daily) === 2)
            ->assertViewHas('topCause', 'port-in-use');
    }

    public function test_counts_a_repeated_cause_once_per_report(): void
    {
        $disk = Storage::disk('local');
        $disk->put('install-reports/'.self::NEW_ID.'.txt',
            str_replace('cause: port-in-use disk-full', 'cause: disk-full disk-full', $disk->get('install-reports/'.self::NEW_ID.'.txt')));

        $this->get(self::URL.'/', $this->signedIn())
            ->assertOk()->assertViewHas('counts', fn (array $counts) => $counts['cause']['disk-full'] === 1);
    }

    public function test_filters_by_cause_and_step(): void
    {
        $this->get(self::URL.'/?cause=disk-full', $this->signedIn())
            ->assertOk()->assertSee('설치 실패 보고서 1건')->assertSee('v0.5.0')->assertDontSee('v0.4.0');
        $this->get(self::URL.'/?os=ubuntu+24.04', $this->signedIn())
            ->assertOk()->assertSee('v0.5.0')->assertDontSee('v0.4.0');
        $this->get(self::URL.'/?step=files', $this->signedIn())
            ->assertOk()->assertSee('v0.4.0')->assertDontSee('v0.5.0');
    }

    public function test_lists_from_the_index_and_adds_missing_reports_once(): void
    {
        $disk = Storage::disk('local');
        $this->get(self::URL.'/', $this->signedIn())->assertOk();
        $this->assertSame(2, substr_count((string) $disk->get('install-reports/index.jsonl'), "\n"));

        // the list reads the index, not the report bodies
        $disk->put('install-reports/'.self::OLD_ID.'.txt', 'changed');
        $this->get(self::URL.'/', $this->signedIn())->assertOk()->assertSee('v0.4.0');
        $this->assertSame(2, substr_count((string) $disk->get('install-reports/index.jsonl'), "\n"));

        // an indexed report whose file is gone is not listed
        $disk->delete('install-reports/'.self::OLD_ID.'.txt');
        $this->get(self::URL.'/', $this->signedIn())->assertOk()->assertSee('설치 실패 보고서 1건')->assertDontSee('v0.4.0');
    }

    public function test_shows_a_report_with_its_error_and_escaped_log(): void
    {
        $this->get(self::URL.'/reports/'.self::NEW_ID, $this->signedIn())
            ->assertOk()
            ->assertSee('starting aven-server')
            ->assertSee('&lt;b&gt;bind: address already in use&lt;/b&gt;', false)
            ->assertSee('port-443-tcp=fail');

        $this->get(self::URL.'/reports/'.self::OLD_ID, $this->signedIn())
            ->assertOk()->assertSee('로그가 없습니다');
    }

    public function test_downloads_the_raw_report(): void
    {
        $res = $this->get(self::URL.'/reports/'.self::NEW_ID.'.txt', $this->signedIn());

        $res->assertOk()->assertHeader('Content-Disposition', 'attachment; filename="aven-install-report-'.self::NEW_ID.'.txt"');
        $this->assertSame(Storage::disk('local')->get('install-reports/'.self::NEW_ID.'.txt'), $res->getContent());
    }

    public function test_unknown_or_malformed_ids_are_not_found(): void
    {
        $this->get(self::URL.'/reports/01kcj6t7c0000000000000000c', $this->signedIn())->assertNotFound();
        $this->get(self::URL.'/reports/..%2F..%2F.env', $this->signedIn())->assertNotFound();
    }

    public function test_the_public_site_is_unchanged(): void
    {
        $this->get('https://aven.turin.my/')->assertOk();
    }
}

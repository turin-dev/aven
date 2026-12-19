<?php

namespace App\Http\Controllers;

use Illuminate\Http\Request;
use Illuminate\Http\Response;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Log;
use Illuminate\Support\Facades\Storage;
use Illuminate\Support\Str;

/**
 * Failed-install reports from install-server.sh (only sent if the user says yes).
 * Saved to install-reports/<id>.txt; the response body is the ID. The redacted error and log lines
 * are kept only in that file, never in the application log or the webhook notice. The header fields
 * are also appended to install-reports/index.jsonl, which the admin site lists from.
 */
class ReportController extends Controller
{
    public const MAX_BYTES = 65536;

    public const INDEX = 'install-reports/index.jsonl';

    public function store(Request $request): Response
    {
        $body = $request->getContent();

        if (strlen($body) > self::MAX_BYTES) {
            return $this->text('report too large (64 KiB at most)', 413);
        }
        // the installer cuts log lines by bytes, which can split a UTF-8 character
        $body = preg_replace('/[\x00-\x08\x0B-\x1F\x7F]/', '', mb_scrub($body, 'UTF-8'));
        $meta = self::meta($body);
        if ($meta === []) {
            return $this->text('not an aven install report', 422);
        }

        $id = strtolower((string) Str::ulid());
        if (! Storage::disk('local')->put("install-reports/{$id}.txt", $body)) {
            return $this->text('could not save the install report', 503);
        }
        self::addToIndex($id, $meta);

        Log::info('install report received', ['id' => $id] + $meta);
        $this->notify($id, $meta);

        return $this->text($id, 201);
    }

    public function info(): Response
    {
        return $this->text(
            "This address receives error reports from Aven's install-server.sh.\n".
            "The installer asks before it sends one. See https://github.com/turin-dev/aven/blob/main/install-server.sh"
        );
    }

    /**
     * Append one report's header fields to the index. A failed write is only logged: the report is
     * saved, and the admin site adds reports missing from the index when it next lists them.
     */
    public static function addToIndex(string $id, array $meta): void
    {
        $line = json_encode(['id' => $id, 'meta' => $meta], JSON_UNESCAPED_SLASHES)."\n";
        try {
            file_put_contents(Storage::disk('local')->path(self::INDEX), $line, FILE_APPEND | LOCK_EX);
        } catch (\Throwable $e) {
            Log::warning('install report not indexed', ['id' => $id, 'error' => $e->getMessage()]);
        }
    }

    /**
     * Accept only the installer's fixed summary schema, not arbitrary log or header text.
     * Installers before the install/os/checks/cause lines send only the first five fields; installers
     * before the error and log lines stop after cause. The error and log text is not returned.
     */
    public static function meta(string $body): array
    {
        $version = '(?:unknown|v?[0-9]{1,6}(?:\.[0-9]{1,6}){1,3})';
        // The Aven release may carry a bounded SemVer pre-release suffix (v0.5.0-rc.1); Docker's version may not.
        $aven = '(?:unknown|v?[0-9]{1,6}(?:\.[0-9]{1,6}){1,3}(?:-[0-9a-z]{1,10}(?:\.[0-9a-z]{1,10}){0,3})?)';
        $distro = '(?:ubuntu|debian|raspbian|fedora|centos|rhel|rocky|almalinux|ol|amzn|opensuse-leap|opensuse-tumbleweed|sles|arch|alpine)';
        $check = '(?:port-80-tcp|port-443-tcp|port-443-udp|ports|memory|disk|docker)=(?:ok|warn|fail|info)';
        $cause = '(?:port-in-use|admin-password|docker-socket|docker-down|disk-full|db-locked|pull-limit|image-pull|tls|dns|exec-format|checksum|join-token|master-key|acme)';
        $pattern = '/\Aaven install report\n'.
            'version: (?P<version>'.$aven.')\n'.
            'role: (?P<role>main|region|unknown)\n'.
            'step: (?P<step>uninstall|docker-install|agent-download|agent-install|release-download|backup|files|railpack-install|config|server-start|unknown)\n'.
            'arch: (?P<arch>amd64|arm64|unknown)\n'.
            'docker: (?P<docker>'.$version.')\n'.
            '(?:install: (?P<install>first|upgrade)\n'.
            'os: (?P<os>unknown|other|'.$distro.'(?: [0-9]{1,4}(?:\.[0-9]{1,4}){0,2})?)\n'.
            'checks: (?P<checks>not-run|'.$check.'(?: '.$check.'){0,15})\n'.
            'cause: (?P<cause>none|'.$cause.'(?: '.$cause.'){0,15})\n'.
            '(?:error: [^\n]{0,600}\nlog:\n[\s\S]*)?)?\z/';

        if (! preg_match($pattern, $body, $fields)) {
            return [];
        }

        $keys = ['version', 'role', 'step', 'arch', 'docker', 'install', 'os', 'checks', 'cause'];

        return array_filter(array_intersect_key($fields, array_flip($keys)), fn ($value) => $value !== '');
    }

    /** Discord/Slack webhook ping, if AVEN_REPORT_WEBHOOK is set. */
    private function notify(string $id, array $meta): void
    {
        $hook = config('site.report_webhook');
        if (! $hook) {
            return;
        }

        $text = "Install report `{$id}`";
        foreach (['version', 'role', 'step', 'install', 'os', 'cause'] as $k) {
            if (isset($meta[$k])) {
                $text .= "\n**{$k}**: ".str_replace(['`', '@'], ["'", '(at)'], $meta[$k]);
            }
        }

        try {
            Http::timeout(5)->post($hook, [
                'content' => Str::limit($text, 1900),
                'text' => Str::limit($text, 1900),
                'allowed_mentions' => ['parse' => []],
            ]);
        } catch (\Throwable $e) {
            Log::warning('install report webhook failed', ['id' => $id, 'error' => $e->getMessage()]);
        }
    }

    private function text(string $message, int $status = 200): Response
    {
        return response($message."\n", $status)
            ->header('Content-Type', 'text/plain; charset=utf-8')
            ->header('Cache-Control', 'no-store');
    }
}

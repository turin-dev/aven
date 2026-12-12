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
 * Saved to install-reports/<id>.txt; the response body is the ID.
 */
class ReportController extends Controller
{
    public const MAX_BYTES = 65536;

    public function store(Request $request): Response
    {
        $body = $request->getContent();

        if (strlen($body) > self::MAX_BYTES) {
            return $this->text('report too large (64 KiB at most)', 413);
        }
        $meta = self::meta($body);
        if ($meta === []) {
            return $this->text('not an aven install report', 422);
        }

        $id = strtolower((string) Str::ulid());
        if (! Storage::disk('local')->put("install-reports/{$id}.txt", $body)) {
            return $this->text('could not save the install report', 503);
        }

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

    /** Accept only the installer's fixed summary schema, not arbitrary log or header text. */
    public static function meta(string $body): array
    {
        $version = '(?:unknown|v?[0-9]{1,6}(?:\.[0-9]{1,6}){1,3})';
        // The Aven release may carry a bounded SemVer pre-release suffix (v0.5.0-rc.1); Docker's version may not.
        $aven = '(?:unknown|v?[0-9]{1,6}(?:\.[0-9]{1,6}){1,3}(?:-[0-9a-z]{1,10}(?:\.[0-9a-z]{1,10}){0,3})?)';
        $pattern = '/\Aaven install report\n'.
            'version: (?P<version>'.$aven.')\n'.
            'role: (?P<role>main|region|unknown)\n'.
            'step: (?P<step>uninstall|docker-install|agent-download|agent-install|release-download|backup|files|railpack-install|config|server-start|unknown)\n'.
            'arch: (?P<arch>amd64|arm64|unknown)\n'.
            'docker: (?P<docker>'.$version.')\n\z/';

        if (! preg_match($pattern, $body, $fields)) {
            return [];
        }

        return array_intersect_key($fields, array_flip(['version', 'role', 'step', 'arch', 'docker']));
    }

    /** Discord/Slack webhook ping, if AVEN_REPORT_WEBHOOK is set. */
    private function notify(string $id, array $meta): void
    {
        $hook = config('site.report_webhook');
        if (! $hook) {
            return;
        }

        $text = "Install report `{$id}`";
        foreach (['version', 'role', 'step'] as $k) {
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

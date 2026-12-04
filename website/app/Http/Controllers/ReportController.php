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

    private const MAGIC = "aven install report\n";

    public function store(Request $request): Response
    {
        $body = $request->getContent();

        if (strlen($body) > self::MAX_BYTES) {
            return $this->text('report too large (64 KiB at most)', 413);
        }
        if (! str_starts_with($body, self::MAGIC) || ! mb_check_encoding($body, 'UTF-8')) {
            return $this->text('not an aven install report', 422);
        }

        $id = strtolower((string) Str::ulid());
        Storage::disk('local')->put("install-reports/{$id}.txt", $body);

        $meta = self::meta($body);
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

    /** Header fields from the first lines of a report. */
    public static function meta(string $body): array
    {
        $meta = [];
        foreach (array_slice(explode("\n", $body), 1, 15) as $line) {
            if (preg_match('/^(version|role|step|error|os|docker):\s*(.*)$/', $line, $m)) {
                $meta[$m[1]] = Str::limit(trim($m[2]), 200);
            }
        }

        return $meta;
    }

    /** Discord/Slack webhook ping, if AVEN_REPORT_WEBHOOK is set. */
    private function notify(string $id, array $meta): void
    {
        $hook = config('site.report_webhook');
        if (! $hook) {
            return;
        }

        $text = "Install report `{$id}`";
        foreach (['version', 'role', 'step', 'error'] as $k) {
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

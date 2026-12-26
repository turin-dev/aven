<?php

namespace App\Http\Controllers;

use Illuminate\Http\Request;
use Illuminate\Http\Response;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Storage;
use Illuminate\View\View;
use Symfony\Component\Uid\Ulid;

/**
 * admin.aven.turin.my: the failed-install reports that ReportController saved, with counts
 * by cause, step, version and distribution.
 */
class AdminController extends Controller
{
    public const PER_PAGE = 50;

    /** Query parameters that filter the list; cause matches one code among several. */
    public const FILTERS = ['step', 'cause', 'version', 'role', 'os', 'install'];

    public function index(Request $request): View
    {
        $filters = array_filter($request->only(self::FILTERS), fn ($value) => is_string($value) && $value !== '');

        $reports = array_values(array_filter(self::reports(), fn (array $report) => self::matches($report, $filters)));

        $counts = [];
        foreach (['cause', 'step', 'version', 'os'] as $field) {
            $counts[$field] = [];
            foreach ($reports as $report) {
                foreach (self::values($report, $field) as $value) {
                    $counts[$field][$value] = ($counts[$field][$value] ?? 0) + 1;
                }
            }
            arsort($counts[$field]);
        }

        $page = max(1, (int) $request->query('page', 1));

        return view('admin.index', [
            'reports' => array_slice($reports, ($page - 1) * self::PER_PAGE, self::PER_PAGE),
            'total' => count($reports),
            'page' => $page,
            'pages' => max(1, (int) ceil(count($reports) / self::PER_PAGE)),
            'filters' => $filters,
            'counts' => $counts,
            'topCause' => array_key_first(array_diff_key($counts['cause'], ['none' => true, 'unknown' => true])),
            'recent' => self::recent($reports),
            'daily' => self::daily($reports),
        ]);
    }

    public function show(string $id): View
    {
        $body = self::body($id);
        [$head, $log] = array_pad(explode("\nlog:\n", $body, 2), 2, null);
        preg_match('/^error: (.*)$/m', $head, $error);

        return view('admin.show', [
            'id' => $id,
            'received' => self::received($id),
            'meta' => ReportController::meta($body),
            'error' => $error[1] ?? null,
            'log' => $log,
        ]);
    }

    public function raw(string $id): Response
    {
        return response(self::body($id))
            ->header('Content-Type', 'text/plain; charset=utf-8')
            ->header('Content-Disposition', 'attachment; filename="aven-install-report-'.$id.'.txt"');
    }

    /**
     * All saved reports, newest first (IDs are ULIDs, so they sort by time). The header fields come
     * from the index, so listing reads one small file. A report missing from the index (saved before
     * the index existed, or its index write failed) is read once and added to it.
     */
    private static function reports(): array
    {
        $disk = Storage::disk('local');

        $indexed = [];
        $index = $disk->exists(ReportController::INDEX) ? (string) $disk->get(ReportController::INDEX) : '';
        foreach (explode("\n", $index) as $line) {
            $entry = json_decode($line, true);
            if (is_array($entry) && is_string($entry['id'] ?? null) && is_array($entry['meta'] ?? null)) {
                $indexed[$entry['id']] = $entry['meta'];
            }
        }

        $reports = [];
        foreach ($disk->files('install-reports') as $path) {
            $id = basename($path, '.txt');
            if (! str_ends_with($path, '.txt') || ! preg_match('/^[0-9a-z]{26}$/', $id)) {
                continue;
            }
            if (! isset($indexed[$id])) {
                $indexed[$id] = ReportController::meta((string) $disk->get($path));
                ReportController::addToIndex($id, $indexed[$id]);
            }
            $reports[] = [
                'id' => $id,
                'received' => self::received($id),
                'meta' => $indexed[$id],
            ];
        }
        usort($reports, fn (array $a, array $b) => strcmp($b['id'], $a['id']));

        return $reports;
    }

    /** How many reports arrived in the last day, the last 7 days and the 7 days before those. */
    private static function recent(array $reports): array
    {
        $now = now();
        $since = fn (int $days) => count(array_filter($reports, fn (array $report) => $report['received']->gt($now->copy()->subDays($days))));
        $week = $since(7);

        return ['day' => $since(1), 'week' => $week, 'previousWeek' => $since(14) - $week];
    }

    /** Reports per calendar day in the admin time zone for the last 30 days, oldest first. */
    private static function daily(array $reports): array
    {
        $today = now()->setTimezone(config('site.admin_timezone'))->startOfDay();
        $daily = [];
        for ($ago = 29; $ago >= 0; $ago--) {
            $daily[$today->copy()->subDays($ago)->format('Y-m-d')] = 0;
        }
        foreach ($reports as $report) {
            $date = $report['received']->format('Y-m-d');
            if (isset($daily[$date])) {
                $daily[$date]++;
            }
        }

        return $daily;
    }

    private static function matches(array $report, array $filters): bool
    {
        foreach ($filters as $field => $value) {
            if (! in_array($value, self::values($report, $field), true)) {
                return false;
            }
        }

        return true;
    }

    /** A report's values for one field: cause can hold several codes, other fields one value. */
    private static function values(array $report, string $field): array
    {
        $value = $report['meta'][$field] ?? 'unknown';

        // the public report endpoint accepts a repeated code; a report still counts once
        return $field === 'cause' ? array_values(array_unique(explode(' ', $value))) : [$value];
    }

    private static function body(string $id): string
    {
        $body = Storage::disk('local')->get("install-reports/{$id}.txt");
        abort_if($body === null, 404);

        return $body;
    }

    private static function received(string $id): Carbon
    {
        return Carbon::instance(Ulid::fromString(strtoupper($id))->getDateTime())->setTimezone(config('site.admin_timezone'));
    }
}
